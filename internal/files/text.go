package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Text is a file as the editor gets it.
type Text struct {
	Text     string `json:"text"`
	Version  string `json:"version"`  // sent back with a save to catch changes made meanwhile
	Encoding string `json:"encoding"` // UTF-8, UTF-8 BOM or Latin-1
	EOL      string `json:"eol"`      // LF, CRLF, or "" with no line breaks
	Entry    Entry  `json:"entry"`
	// Tail is set when only the last lines were read (files too large to edit).
	Tail bool `json:"tail,omitempty"`
}

// sniffLen is how much is checked for binary content, as git does.
const sniffLen = 8000

// IsBinary says whether b looks like binary data: it has a NUL byte early on.
func IsBinary(b []byte) bool {
	if len(b) > sniffLen {
		b = b[:sniffLen]
	}
	return bytes.IndexByte(b, 0) >= 0
}

// Version tags a file's content. Size and nanosecond mtime alone miss two saves in
// the same second where a location reports whole seconds, so the content's hash is
// part of it.
func Version(e Entry, content []byte) string {
	sum := sha256.Sum256(content)
	return fmt.Sprintf("%x-%x-%x", e.Size, e.MTimeNS, sum[:8])
}

// ReadText reads a file for the editor. Over limit bytes it returns ErrTooLarge;
// binary content returns ErrBinary unless force is set. Either way the entry is
// returned so the page can say what it is.
func ReadText(ctx context.Context, loc Location, p string, limit int64, force bool) (Text, error) {
	rc, e, err := loc.Open(ctx, p)
	if err != nil {
		return Text{}, err
	}
	defer rc.Close()
	if e.Size > limit {
		return Text{Entry: e}, ErrTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(ctxReader{ctx, rc}, limit+1))
	if err != nil {
		return Text{Entry: e}, err
	}
	if int64(len(b)) > limit {
		return Text{Entry: e}, ErrTooLarge
	}
	if !force && IsBinary(b) {
		return Text{Entry: e}, ErrBinary
	}
	t := decode(b)
	t.Entry, t.Version = e, Version(e, b)
	return t, nil
}

// decode turns bytes into editor text. Text that isn't valid UTF-8 is read as Latin-1,
// which maps every byte to one character, so saving it back changes nothing else.
func decode(b []byte) Text {
	t := Text{Encoding: "UTF-8"}
	switch {
	case bytes.HasPrefix(b, []byte("\xEF\xBB\xBF")) && utf8.Valid(b[3:]):
		t.Encoding, b = "UTF-8 BOM", b[3:]
		t.Text = string(b)
	case utf8.Valid(b):
		t.Text = string(b)
	default:
		t.Encoding = "Latin-1"
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		t.Text = string(r)
	}
	crlf := strings.Count(t.Text, "\r\n")
	lf := strings.Count(t.Text, "\n")
	switch {
	case lf == 0:
	case crlf*2 > lf:
		t.EOL = "CRLF"
	default:
		t.EOL = "LF"
	}
	return t
}

// Encode turns editor text back into bytes in the file's encoding.
func Encode(text, encoding string) ([]byte, error) {
	switch encoding {
	case "", "UTF-8":
		return []byte(text), nil
	case "UTF-8 BOM":
		return append([]byte("\xEF\xBB\xBF"), text...), nil
	case "Latin-1":
		out := make([]byte, 0, len(text))
		for _, r := range text {
			if r > 0xFF {
				return nil, fmt.Errorf("%q can't be saved as Latin-1", r)
			}
			out = append(out, byte(r))
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown encoding %q", encoding)
}

// tailMax caps how much a tail reads back, whatever the line lengths.
const tailMax = 4 << 20

// TailText reads the last n lines of a file, for files too large to edit.
func TailText(ctx context.Context, loc Location, p string, n int) (Text, error) {
	rc, e, err := loc.Open(ctx, p)
	if err != nil {
		return Text{}, err
	}
	defer rc.Close()
	var b []byte
	if rs, ok := rc.(io.ReadSeeker); ok {
		b, err = tailSeek(rs, e.Size, n)
	} else {
		b, err = tailStream(ctxReader{ctx, rc}, n)
	}
	if err != nil {
		return Text{Entry: e}, err
	}
	if IsBinary(b) {
		return Text{Entry: e}, ErrBinary
	}
	t := decode(b)
	t.Entry, t.Tail = e, true
	return t, nil
}

// lastLines keeps the last n lines of b (a trailing newline doesn't start a line).
func lastLines(b []byte, n int) []byte {
	end := len(b)
	if end > 0 && b[end-1] == '\n' {
		end--
	}
	for i := end - 1; i >= 0; i-- {
		if b[i] == '\n' {
			n--
			if n == 0 {
				return b[i+1:]
			}
		}
	}
	return b
}

func tailSeek(rs io.ReadSeeker, size int64, n int) ([]byte, error) {
	var buf []byte
	pos := size
	for pos > 0 && int64(len(buf)) < tailMax {
		step := min(int64(64<<10), pos)
		pos -= step
		if _, err := rs.Seek(pos, io.SeekStart); err != nil {
			return nil, err
		}
		chunk := make([]byte, step)
		if _, err := io.ReadFull(rs, chunk); err != nil {
			return nil, err
		}
		buf = append(chunk, buf...)
		if bytes.Count(buf, []byte("\n")) > n {
			break
		}
	}
	return lastLines(buf, n), nil
}

// tailStream reads everything, keeping only the end. Containers can't seek.
func tailStream(r io.Reader, n int) ([]byte, error) {
	var keep []byte
	chunk := make([]byte, 64<<10)
	for {
		k, err := r.Read(chunk)
		keep = append(keep, chunk[:k]...)
		if len(keep) > 2*tailMax {
			keep = append([]byte(nil), keep[len(keep)-tailMax:]...)
		}
		if err == io.EOF {
			return lastLines(keep, n), nil
		}
		if err != nil {
			return nil, err
		}
	}
}
