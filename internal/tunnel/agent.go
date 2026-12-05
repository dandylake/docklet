package tunnel

import (
	"context"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"time"
)

// Serve runs HTTP/2 as the server over ws, handing each request to h, until the link
// closes or ctx ends. It returns why the link closed: nil for an orderly close.
func Serve(ctx context.Context, ws *Conn, h http.Handler) error {
	srv := &http.Server{
		Handler: h,
		HTTP2:   http2Settings(),
		BaseContext: func(net.Listener) context.Context {
			return ctx
		},
	}
	srv.Protocols = new(http.Protocols)
	srv.Protocols.SetUnencryptedHTTP2(true)
	l := &oneConn{c: ws, done: make(chan struct{})}
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	go srv.Serve(l)
	<-ws.Done()
	l.Close()
	srv.Close()
	return ws.Err()
}

// oneConn is a listener that hands out one connection, then waits to be closed.
type oneConn struct {
	mu   sync.Mutex
	c    net.Conn
	once sync.Once
	done chan struct{}
}

func (l *oneConn) Accept() (net.Conn, error) {
	l.mu.Lock()
	c := l.c
	l.c = nil
	l.mu.Unlock()
	if c != nil {
		return c, nil
	}
	<-l.done
	return nil, net.ErrClosed
}

func (l *oneConn) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *oneConn) Addr() net.Addr { return stubAddr{} }

type stubAddr struct{}

func (stubAddr) Network() string { return "tunnel" }
func (stubAddr) String() string  { return "tunnel" }

// Backoff is the wait before each redial: 1 s, doubling to 60 s, with up to a fifth
// added or taken at random so many agents don't redial in step.
type Backoff struct {
	Min, Max time.Duration
	n        int
}

// Next is the next wait.
func (b *Backoff) Next() time.Duration {
	lo, hi := b.Min, b.Max
	if lo == 0 {
		lo = time.Second
	}
	if hi == 0 {
		hi = time.Minute
	}
	d := lo << min(b.n, 30)
	if d > hi || d <= 0 {
		d = hi
	} else {
		b.n++
	}
	j := time.Duration(rand.Int64N(int64(d)/5+1)) - d/10
	return d + j
}

// Reset starts the waits over, after a link that worked.
func (b *Backoff) Reset() { b.n = 0 }
