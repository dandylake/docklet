package hosts

import (
	"io"
	"net/http"
	"sync"
)

// InProcess returns a RoundTripper that serves requests with h directly, streaming the
// response body as h writes it. This is how the panel talks to its built-in agent.
func InProcess(h http.Handler) http.RoundTripper { return inProcess{h} }

type inProcess struct{ h http.Handler }

func (t inProcess) RoundTrip(req *http.Request) (*http.Response, error) {
	pr, pw := io.Pipe()
	rw := &pipeWriter{header: http.Header{}, pw: pw, ready: make(chan struct{})}
	r2 := req.Clone(req.Context())
	r2.RequestURI = req.URL.RequestURI()
	if r2.Body == nil {
		r2.Body = http.NoBody
	}
	if r2.RemoteAddr == "" {
		r2.RemoteAddr = "127.0.0.1:0" // in-process
	}
	go func() {
		defer func() {
			if v := recover(); v != nil {
				// The reader sees the response cut short, as over a network.
				pw.CloseWithError(io.ErrUnexpectedEOF)
				rw.markReady()
				if v != http.ErrAbortHandler {
					panic(v)
				}
			}
		}()
		t.h.ServeHTTP(rw, r2)
		rw.WriteHeader(http.StatusOK) // no-op if already written
		rw.markReady()
		pw.Close()
	}()
	select {
	case <-rw.ready:
	case <-req.Context().Done():
		pw.CloseWithError(req.Context().Err())
		return nil, req.Context().Err()
	}
	res := &http.Response{
		Status:     http.StatusText(rw.status),
		StatusCode: rw.status,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     rw.snapshot,
		Body:       closeReader{pr},
		Request:    req,
	}
	res.ContentLength = -1
	return res, nil
}

// closeReader closes the read side so a handler blocked on Write gets an error.
type closeReader struct{ *io.PipeReader }

func (c closeReader) Close() error { return c.PipeReader.CloseWithError(io.ErrClosedPipe) }

// pipeWriter is an http.ResponseWriter writing into a pipe. Headers are released to the
// caller at WriteHeader so streaming handlers can start sending.
type pipeWriter struct {
	header   http.Header
	snapshot http.Header
	pw       *io.PipeWriter
	status   int
	once     sync.Once
	ready    chan struct{}
}

func (w *pipeWriter) Header() http.Header { return w.header }

func (w *pipeWriter) markReady() { w.once.Do(func() { close(w.ready) }) }

func (w *pipeWriter) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	w.status = code
	w.snapshot = w.header.Clone()
	w.markReady()
}

func (w *pipeWriter) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.pw.Write(b)
}

// Flush is a no-op: pipe writes reach the reader immediately.
func (w *pipeWriter) Flush() {}
