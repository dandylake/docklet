package tunnel

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

// Link is the panel's end of one agent connection: an http.RoundTripper whose
// requests are served by the agent's handler, many at once.
type Link struct {
	ws *Conn
	cc *http.ClientConn
}

// http2Settings are the HTTP/2 settings both ends use. Each stream may buffer 4 MB
// unread, and the connection 64 MB, so one slow reader can't stall the rest.
func http2Settings() *http.HTTP2Config {
	return &http.HTTP2Config{
		MaxConcurrentStreams:          1000,
		MaxReceiveBufferPerStream:     4 << 20,
		MaxReceiveBufferPerConnection: 64 << 20,
		// HTTP/2's own pings notice a link that died without a close, even when
		// something between the ends keeps answering at the TCP level.
		SendPingTimeout: PingInterval,
		PingTimeout:     15 * time.Second,
	}
}

// NewLink starts HTTP/2 as the client over ws.
func NewLink(ws *Conn) (*Link, error) {
	var once sync.Once
	t := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			var c net.Conn
			once.Do(func() { c = ws })
			if c == nil {
				return nil, errors.New("tunnel: the link carries one connection")
			}
			return c, nil
		},
		HTTP2: http2Settings(),
	}
	t.Protocols = new(http.Protocols)
	t.Protocols.SetUnencryptedHTTP2(true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cc, err := t.NewClientConn(ctx, "http", "agent:80")
	if err != nil {
		ws.Close()
		return nil, err
	}
	l := &Link{ws: ws, cc: cc}
	// When HTTP/2 gives up on the connection (a failed ping, a protocol error), the
	// WebSocket goes too, so Done fires.
	cc.SetStateHook(func(cc *http.ClientConn) {
		if cc.Err() != nil {
			ws.Close()
		}
	})
	return l, nil
}

// RoundTrip sends req to the agent. Its URL's path is the agent path; the host part
// is ignored. A request made after the link closed fails at once.
func (l *Link) RoundTrip(req *http.Request) (*http.Response, error) {
	select {
	case <-l.ws.Done():
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, ErrClosed
	default:
	}
	if req.URL.Host == "" {
		r2 := req.Clone(req.Context())
		r2.URL.Host = "agent"
		req = r2
	}
	res, err := l.cc.RoundTrip(req)
	if err != nil {
		select {
		case <-l.ws.Done():
			return nil, ErrClosed
		default:
		}
	}
	return res, err
}

// Done is closed when the link closes.
func (l *Link) Done() <-chan struct{} { return l.ws.Done() }

// Err is why the link closed, once it has: nil for an orderly close.
func (l *Link) Err() error { return l.ws.Err() }

// Close ends the link; requests in flight fail.
func (l *Link) Close() error {
	l.cc.Close()
	return l.ws.Close()
}

// CloseWith ends the link with an application close code and reason the agent sees.
func (l *Link) CloseWith(code uint16, reason string) {
	l.ws.CloseWith(code, reason)
	l.cc.Close()
}

// RemoteAddr is the agent's address as the panel sees it.
func (l *Link) RemoteAddr() net.Addr { return l.ws.RemoteAddr() }
