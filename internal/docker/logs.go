package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Stream ids in Docker's multiplexed stream format.
const (
	Stdin  = 0
	Stdout = 1
	Stderr = 2
	SysErr = 3 // exec errors from the engine
)

// Frame is one chunk of a demultiplexed stream.
type Frame struct {
	Stream int
	Data   []byte
}

// Demux reads Docker's multiplexed stream format (8-byte headers) and calls fn for each
// frame. When tty is true the stream is raw and everything is stdout.
func Demux(r io.Reader, tty bool, fn func(Frame) error) error {
	if tty {
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				if ferr := fn(Frame{Stream: Stdout, Data: append([]byte(nil), buf[:n]...)}); ferr != nil {
					return ferr
				}
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
		}
	}
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		size := binary.BigEndian.Uint32(hdr[4:])
		if size > 16<<20 {
			return errors.New("docker stream frame too large")
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(r, data); err != nil {
			return err
		}
		if err := fn(Frame{Stream: int(hdr[0]), Data: data}); err != nil {
			return err
		}
	}
}

// LogOptions select which log lines to read.
type LogOptions struct {
	Tail       string // "500", "all"
	Follow     bool
	Timestamps bool
	Stdout     bool
	Stderr     bool
	Since      string // RFC 3339 (as in Line.Time) or Unix seconds[.nanoseconds]
	// Opened, if set, is called once Docker has accepted the request, before the first
	// line. Until then Logs can still fail, with Docker's error.
	Opened func()
}

// Line is one log line.
type Line struct {
	Stream string `json:"s"`           // "out" or "err"
	Time   string `json:"t,omitempty"` // RFC 3339 with nanoseconds, when requested
	Text   string `json:"x"`
}

// Logs streams a container's log lines to fn until the logs end, fn errors, or ctx ends.
func (c *Client) Logs(ctx context.Context, id string, o LogOptions, fn func(Line) error) error {
	ins, err := c.Inspect(ctx, id)
	if err != nil {
		return err
	}
	q := url.Values{}
	q.Set("stdout", strconv.FormatBool(o.Stdout))
	q.Set("stderr", strconv.FormatBool(o.Stderr))
	q.Set("follow", strconv.FormatBool(o.Follow))
	q.Set("timestamps", strconv.FormatBool(o.Timestamps))
	if o.Tail != "" {
		q.Set("tail", o.Tail)
	}
	if o.Since != "" {
		q.Set("since", dockerTime(o.Since))
	}
	res, err := c.Do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs", q, nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	go func() { <-ctx.Done(); res.Body.Close() }()
	if o.Opened != nil {
		o.Opened()
	}

	partial := map[int]*strings.Builder{Stdout: {}, Stderr: {}}
	emit := func(stream int, text string) error {
		l := Line{Stream: "out", Text: text}
		if stream == Stderr {
			l.Stream = "err"
		}
		if o.Timestamps {
			if ts, rest, ok := strings.Cut(text, " "); ok && len(ts) >= 20 && ts[4] == '-' {
				l.Time, l.Text = ts, rest
			}
		}
		l.Text = strings.TrimRight(l.Text, "\r")
		return fn(l)
	}
	err = Demux(res.Body, ins.Config.Tty, func(f Frame) error {
		b := partial[f.Stream]
		if b == nil {
			b = &strings.Builder{}
			partial[f.Stream] = b
		}
		b.Write(f.Data)
		s := b.String()
		for {
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				break
			}
			if err := emit(f.Stream, s[:i]); err != nil {
				return err
			}
			s = s[i+1:]
		}
		b.Reset()
		b.WriteString(s)
		return nil
	})
	for stream, b := range partial {
		if b.Len() > 0 && err == nil {
			err = emit(stream, b.String())
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// dockerTime turns an RFC 3339 time into the Unix "seconds.nanoseconds" form the
// Engine API takes for since and until; it rejects RFC 3339 with a 400. Anything else
// is passed through as it is.
func dockerTime(v string) string {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return v
	}
	return fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond())
}

// ReadLines is a helper for tests: it splits text on newlines.
func ReadLines(r io.Reader) []string {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}
