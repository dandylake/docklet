// Package docker is a minimal Docker Engine API client over the Unix socket (or plain
// TCP). It covers only what Docklet needs; everything else goes through the raw
// passthrough. No Docker SDK.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client talks to one Docker Engine.
type Client struct {
	host string // DOCKER_HOST as given
	base string // URL prefix for requests
	hc   *http.Client
	tr   *http.Transport
}

// New returns a client for DOCKER_HOST (unix:///path or tcp://host:port).
func New(dockerHost string) (*Client, error) {
	tr := &http.Transport{
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 0, // logs, stats and events stream for a long time
		DisableCompression:    true,
	}
	c := &Client{host: dockerHost, tr: tr}
	switch {
	case strings.HasPrefix(dockerHost, "unix://"):
		path := strings.TrimPrefix(dockerHost, "unix://")
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}
		c.base = "http://docker"
	case strings.HasPrefix(dockerHost, "tcp://"):
		c.base = "http://" + strings.TrimPrefix(dockerHost, "tcp://")
	default:
		return nil, fmt.Errorf("unsupported DOCKER_HOST %q", dockerHost)
	}
	c.hc = &http.Client{Transport: tr}
	return c, nil
}

// Host is the DOCKER_HOST the client uses.
func (c *Client) Host() string { return c.host }

// Transport returns a RoundTripper that sends requests to the engine. Request URLs
// should be relative to the engine root, e.g. "/containers/json".
func (c *Client) Transport() http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		u, err := url.Parse(c.base)
		if err != nil {
			return nil, err
		}
		r2 := r.Clone(r.Context())
		r2.URL.Scheme, r2.URL.Host = u.Scheme, u.Host
		r2.Host = u.Host
		r2.RequestURI = ""
		return c.tr.RoundTrip(r2)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Error is an error response from the engine.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// IsNotFound reports whether err is a 404 from the engine.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// IsConflict reports whether err is a 409 from the engine: the thing is in use.
func IsConflict(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusConflict
}

// Unreachable is returned when the socket can't be reached at all.
type Unreachable struct{ Err error }

func (e *Unreachable) Error() string { return e.Err.Error() }
func (e *Unreachable) Unwrap() error { return e.Err }

// Do sends a request and returns the response. Responses with status >= 400 are turned
// into *Error and the body is closed.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body io.Reader, contentType string) (*http.Response, error) {
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Unreachable{Err: cleanDialError(err)}
	}
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		return nil, readError(res)
	}
	return res, nil
}

func cleanDialError(err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		msg := op.Err.Error()
		if op.Addr != nil {
			return fmt.Errorf("%s: %s", strings.TrimPrefix(msg, "connect: "), op.Addr.String())
		}
		return errors.New(msg)
	}
	return err
}

func readError(res *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var e struct {
		Message string `json:"message"`
	}
	msg := strings.TrimSpace(string(b))
	if json.Unmarshal(b, &e) == nil && e.Message != "" {
		msg = e.Message
	}
	if msg == "" {
		msg = res.Status
	}
	return &Error{Status: res.StatusCode, Message: msg}
}

// JSON sends in (if not nil) as JSON and decodes the response into out (if not nil).
func (c *Client) JSON(ctx context.Context, method, path string, query url.Values, in, out any) error {
	var body io.Reader
	ct := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ct = bytes.NewReader(b), "application/json"
	}
	res, err := c.Do(ctx, method, path, query, body, ct)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, res.Body)
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// Ping checks the engine is reachable.
func (c *Client) Ping(ctx context.Context) error {
	res, err := c.Do(ctx, http.MethodGet, "/_ping", nil, nil, "")
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// Version is the engine's /version.
type Version struct {
	Version       string `json:"Version"`
	APIVersion    string `json:"ApiVersion"`
	MinAPIVersion string `json:"MinAPIVersion"`
	Os            string `json:"Os"`
	Arch          string `json:"Arch"`
}

// Version returns the engine version.
func (c *Client) Version(ctx context.Context) (Version, error) {
	var v Version
	err := c.JSON(ctx, http.MethodGet, "/version", nil, nil, &v)
	return v, err
}

// Info is the part of /info Docklet uses.
type Info struct {
	ID            string `json:"ID"` // the engine's ID, the same across restarts
	Name          string `json:"Name"`
	NCPU          int    `json:"NCPU"`
	MemTotal      int64  `json:"MemTotal"`
	DockerRootDir string `json:"DockerRootDir"`
	ServerVersion string `json:"ServerVersion"`
	// Containers counts every container; ContainersRunning the running ones.
	Containers        int `json:"Containers"`
	ContainersRunning int `json:"ContainersRunning"`
}

// Info returns engine information.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var v Info
	err := c.JSON(ctx, http.MethodGet, "/info", nil, nil, &v)
	return v, err
}
