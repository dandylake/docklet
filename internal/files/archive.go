package files

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"
)

// Format is an archive format.
type Format string

const (
	Zip    Format = "zip"
	Tar    Format = "tar"
	TarGz  Format = "tar.gz"
	TarBz2 Format = "tar.bz2"
	Gz     Format = "gz"  // one compressed file
	Bz2    Format = "bz2" // one compressed file
)

// ErrNotArchive is returned for names that aren't a supported archive.
var ErrNotArchive = errors.New("not an archive Docklet can open")

var suffixes = []struct {
	ext string
	f   Format
}{
	{".tar.gz", TarGz}, {".tgz", TarGz}, {".tar.bz2", TarBz2}, {".tbz2", TarBz2}, {".tbz", TarBz2},
	{".zip", Zip}, {".jar", Zip}, {".tar", Tar}, {".gz", Gz}, {".bz2", Bz2},
}

// FormatOf finds an archive's format from its name.
func FormatOf(name string) (Format, bool) {
	l := strings.ToLower(name)
	for _, s := range suffixes {
		if strings.HasSuffix(l, s.ext) && len(l) > len(s.ext) {
			return s.f, true
		}
	}
	return "", false
}

// StripExt removes the archive extension: "site.tar.gz" becomes "site".
func StripExt(name string) string {
	l := strings.ToLower(name)
	for _, s := range suffixes {
		if strings.HasSuffix(l, s.ext) && len(l) > len(s.ext) {
			return name[:len(name)-len(s.ext)]
		}
	}
	return name
}

// Writable says whether Docklet can make archives in the format.
func Writable(f Format) bool { return f == Zip || f == TarGz || f == Tar }

// ToTar turns an archive into a tar stream, which TarIn then writes out (and
// filters). name is the archive's file name, for single-file formats.
func ToTar(ctx context.Context, src io.Reader, name string, f Format) (io.ReadCloser, error) {
	switch f {
	case Tar:
		return io.NopCloser(src), nil
	case TarGz:
		zr, err := gzip.NewReader(src)
		if err != nil {
			return nil, badArchive(err)
		}
		return zr, nil
	case TarBz2:
		return io.NopCloser(bzip2.NewReader(src)), nil
	case Gz, Bz2:
		return single(ctx, src, name, f)
	case Zip:
		zr, closer, err := openZip(ctx, src)
		if err != nil {
			return nil, err
		}
		pr, pw := io.Pipe()
		go func() {
			err := zipToTar(ctx, zr, tar.NewWriter(pw))
			closer()
			pw.CloseWithError(err)
		}()
		return pr, nil
	}
	return nil, ErrNotArchive
}

func badArchive(err error) error {
	return fmt.Errorf("%w: %v", ErrInvalid, err)
}

// single makes a one-entry tar out of a .gz or .bz2 file. The size goes in the tar
// header first, so the content is unpacked to a temporary file.
func single(ctx context.Context, src io.Reader, name string, f Format) (io.ReadCloser, error) {
	var r io.Reader
	out := StripExt(path.Base(name))
	mtime := time.Now()
	if f == Gz {
		zr, err := gzip.NewReader(src)
		if err != nil {
			return nil, badArchive(err)
		}
		if n, ok := SafeName(zr.Name); ok && !strings.Contains(n, "/") {
			out = n
		}
		if !zr.ModTime.IsZero() {
			mtime = zr.ModTime
		}
		r = zr
	} else {
		r = bzip2.NewReader(src)
	}
	tmp, size, err := spool(ctx, r)
	if err != nil {
		return nil, badArchive(err)
	}
	pr, pw := io.Pipe()
	go func() {
		defer tmp.Close()
		tw := tar.NewWriter(pw)
		err := tw.WriteHeader(&tar.Header{Name: out, Typeflag: tar.TypeReg, Mode: 0o644, Size: size, ModTime: mtime})
		if err == nil {
			_, err = io.Copy(tw, ctxReader{ctx, tmp})
		}
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
	}()
	return pr, nil
}

// openZip reads a zip's directory, which is at its end: a source that can't seek is
// copied to a temporary file first.
func openZip(ctx context.Context, src io.Reader) (*zip.Reader, func(), error) {
	type readerAtSeeker interface {
		io.ReaderAt
		io.Seeker
	}
	ra, ok := src.(readerAtSeeker)
	closer := func() {}
	if !ok {
		tmp, _, err := spool(ctx, src)
		if err != nil {
			return nil, nil, err
		}
		ra, closer = tmp, func() { tmp.Close() }
	}
	size, err := ra.Seek(0, io.SeekEnd)
	if err != nil {
		closer()
		return nil, nil, err
	}
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		closer()
		return nil, nil, badArchive(err)
	}
	return zr, closer, nil
}

const maxLinkTarget = 4096

func zipToTar(ctx context.Context, zr *zip.Reader, tw *tar.Writer) error {
	for _, f := range zr.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		mode := f.Mode()
		hdr := &tar.Header{
			Name:    f.Name,
			Mode:    int64(unixMode(mode) & 0o7777),
			ModTime: f.Modified,
		}
		switch {
		case mode.IsDir() || strings.HasSuffix(f.Name, "/"):
			hdr.Typeflag = tar.TypeDir
		case mode&fs.ModeSymlink != 0:
			rc, err := f.Open()
			if err != nil {
				return badArchive(err)
			}
			b, err := io.ReadAll(io.LimitReader(rc, maxLinkTarget))
			rc.Close()
			if err != nil {
				return badArchive(err)
			}
			hdr.Typeflag, hdr.Linkname = tar.TypeSymlink, string(b)
		case mode.IsRegular():
			hdr.Typeflag, hdr.Size = tar.TypeReg, int64(f.UncompressedSize64)
		default:
			continue
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeReg {
			rc, err := f.Open()
			if err != nil {
				return badArchive(err)
			}
			// archive/zip fails if the data doesn't match the size it declared.
			_, err = io.CopyN(tw, ctxReader{ctx, rc}, hdr.Size)
			rc.Close()
			if err != nil {
				return badArchive(err)
			}
		}
	}
	return tw.Close()
}

// FromTar writes a tar stream to w as an archive in format f (zip, tar.gz or tar).
func FromTar(ctx context.Context, w io.Writer, src io.Reader, f Format) error {
	switch f {
	case Tar:
		_, err := io.Copy(w, ctxReader{ctx, src})
		return err
	case TarGz:
		zw := gzip.NewWriter(w)
		if _, err := io.Copy(zw, ctxReader{ctx, src}); err != nil {
			return err
		}
		return zw.Close()
	case Zip:
		return tarToZip(ctx, w, src)
	}
	return fmt.Errorf("%w: can't write %s archives", ErrInvalid, f)
}

func tarToZip(ctx context.Context, w io.Writer, src io.Reader) error {
	tr, zw := tar.NewReader(src), zip.NewWriter(w)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return zw.Close()
		}
		if err != nil {
			return err
		}
		fh := &zip.FileHeader{Name: hdr.Name, Modified: hdr.ModTime, Method: zip.Deflate}
		perm := goMode(uint32(hdr.Mode) & 0o7777)
		switch hdr.Typeflag {
		case tar.TypeDir:
			fh.Name = strings.TrimSuffix(fh.Name, "/") + "/"
			fh.Method = zip.Store
			fh.SetMode(perm | fs.ModeDir)
		case tar.TypeSymlink:
			fh.Method = zip.Store
			fh.SetMode(perm | fs.ModeSymlink)
		case tar.TypeReg, tar.TypeRegA:
			fh.SetMode(perm)
			fh.UncompressedSize64 = uint64(hdr.Size)
		default:
			continue
		}
		fw, err := zw.CreateHeader(fh)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			_, err = io.WriteString(fw, hdr.Linkname)
		case tar.TypeReg, tar.TypeRegA:
			_, err = io.Copy(fw, ctxReader{ctx, tr})
		}
		if err != nil {
			return err
		}
	}
}

// Summary describes an archive's contents, for the Extract dialog and the free-space check.
type Summary struct {
	Files int   `json:"files"`
	Dirs  int   `json:"dirs"`
	Size  int64 `json:"size"` // unpacked
	// Top is the distinct first parts of the entry names ("site" for site/index.html),
	// for checking what extracting would replace.
	Top []string `json:"-"`
}

func (s *Summary) see(name string) {
	n, ok := SafeName(name)
	if !ok {
		return
	}
	top, _, _ := strings.Cut(n, "/")
	for _, t := range s.Top {
		if t == top {
			return
		}
	}
	if len(s.Top) < 10_000 {
		s.Top = append(s.Top, top)
	}
}

// Summarize counts an archive's entries. Zip archives are read from their directory;
// the others are read to the end.
func Summarize(ctx context.Context, src io.Reader, name string, f Format) (Summary, error) {
	var s Summary
	if f == Zip {
		zr, closer, err := openZip(ctx, src)
		if err != nil {
			return s, err
		}
		defer closer()
		for _, zf := range zr.File {
			s.see(zf.Name)
			if zf.Mode().IsDir() || strings.HasSuffix(zf.Name, "/") {
				s.Dirs++
			} else {
				s.Files++
				s.Size += int64(zf.UncompressedSize64)
			}
		}
		return s, nil
	}
	rc, err := ToTar(ctx, src, name, f)
	if err != nil {
		return s, err
	}
	defer rc.Close()
	tr := tar.NewReader(rc)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return s, nil
		}
		if err != nil {
			return s, badArchive(err)
		}
		s.see(hdr.Name)
		if hdr.Typeflag == tar.TypeDir {
			s.Dirs++
		} else {
			s.Files++
			s.Size += hdr.Size
		}
	}
}
