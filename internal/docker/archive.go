package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"
)

// PathStat is what Docker reports about a path in a container, from the
// X-Docker-Container-Path-Stat header of the archive endpoint.
type PathStat struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	Mode       uint32    `json:"mode"` // Go's os.FileMode bits
	MTime      time.Time `json:"mtime"`
	LinkTarget string    `json:"linkTarget"`
}

func archivePath(id string) string { return "/containers/" + url.PathEscape(id) + "/archive" }

func pathStat(res *http.Response) PathStat {
	var st PathStat
	if b, err := base64.StdEncoding.DecodeString(res.Header.Get("X-Docker-Container-Path-Stat")); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

// ArchiveStat reports on one path in a container. It works on stopped containers.
func (c *Client) ArchiveStat(ctx context.Context, id, p string) (PathStat, error) {
	res, err := c.Do(ctx, http.MethodHead, archivePath(id), url.Values{"path": {p}}, nil, "")
	if err != nil {
		return PathStat{}, err
	}
	res.Body.Close()
	return pathStat(res), nil
}

// ArchiveGet streams p (a file, or a folder and everything in it) as a tar archive.
// A symlink comes back as the link itself.
func (c *Client) ArchiveGet(ctx context.Context, id, p string) (io.ReadCloser, PathStat, error) {
	res, err := c.Do(ctx, http.MethodGet, archivePath(id), url.Values{"path": {p}}, nil, "")
	if err != nil {
		return nil, PathStat{}, err
	}
	return res.Body, pathStat(res), nil
}

// ArchivePut extracts a tar archive into the folder dir. Entries keep the owner and
// mode in their headers. noOverwriteDirNonDir refuses to replace a folder with a file
// or the other way round.
func (c *Client) ArchivePut(ctx context.Context, id, dir string, tar io.Reader) error {
	res, err := c.Do(ctx, http.MethodPut, archivePath(id), url.Values{"path": {dir}, "noOverwriteDirNonDir": {"true"}}, tar, "application/x-tar")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, res.Body)
	return res.Body.Close()
}
