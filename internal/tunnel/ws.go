// Package tunnel is the link between the panel and a remote agent: one WebSocket the
// agent dials out on, with HTTP/2 running inside it. The panel is the HTTP/2 client
// and the agent the server, so the agent serves its ordinary handler over the link
// and HTTP/2 brings the many concurrent requests and streams, each with its own
// flow control, that the panel needs.
//
// The WebSocket here is the small part of RFC 6455 the link uses: the handshake,
// binary frames, ping, pong and close. A Conn is a net.Conn whose bytes are the
// payloads of the frames, so anything that runs over a socket runs over it.
package tunnel

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Frame opcodes (RFC 6455 section 5.2).
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA
)

// PingInterval is how often each end pings the other, so proxies see traffic on an
// idle link and keep it open.
const PingInterval = 20 * time.Second

// IdleTimeout is how long a Conn waits for any frame before it decides the other end
// is gone: three missed pings.
const IdleTimeout = 3 * PingInterval

// writeTimeout bounds one frame write; a peer that takes this long to accept 16 KB is
// as good as gone.
const writeTimeout = time.Minute

// acceptGUID is the key suffix from RFC 6455 section 1.3.
const acceptGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// AcceptKey is the Sec-WebSocket-Accept value for a Sec-WebSocket-Key.
func AcceptKey(key string) string {
	h := sha1.Sum([]byte(key + acceptGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

// CloseError is a close from the other end with a code other than a normal close.
type CloseError struct {
	Code   uint16
	Reason string
}

func (e *CloseError) Error() string {
	if e.Reason == "" {
		return fmt.Sprintf("tunnel: closed by the other end (%d)", e.Code)
	}
	return fmt.Sprintf("tunnel: closed by the other end: %s", e.Reason)
}

// ErrClosed is returned by reads and writes after the link closed.
var ErrClosed = errors.New("tunnel: link closed")

// Conn is one end of a WebSocket, carrying a byte stream in binary frames. Its
// deadlines are managed inside: SetDeadline and friends do nothing, and a Conn that
// hears nothing for IdleTimeout closes itself.
type Conn struct {
	c      net.Conn
	br     *bufio.Reader
	client bool // the client masks what it sends; the server's frames come unmasked
	idle   time.Duration

	rmu       sync.Mutex
	remaining int64 // payload bytes left in the current data frame
	masked    bool
	mask      [4]byte
	maskPos   int

	wmu  sync.Mutex
	wbuf []byte

	closeOnce sync.Once
	closed    chan struct{}
	closeErr  error
}

func newConn(c net.Conn, br *bufio.Reader, client bool) *Conn {
	if br == nil {
		br = bufio.NewReaderSize(c, 32<<10)
	}
	ws := &Conn{c: c, br: br, client: client, idle: IdleTimeout, closed: make(chan struct{})}
	go ws.keepAlive()
	return ws
}

// Done is closed when the link closes, from either end.
func (ws *Conn) Done() <-chan struct{} { return ws.closed }

func (ws *Conn) keepAlive() {
	t := time.NewTicker(PingInterval)
	defer t.Stop()
	for {
		select {
		case <-ws.closed:
			return
		case <-t.C:
			if err := ws.writeFrame(opPing, nil); err != nil {
				ws.Close()
				return
			}
		}
	}
}

// Read reads payload bytes, answering pings and the close handshake on the way.
func (ws *Conn) Read(p []byte) (int, error) {
	ws.rmu.Lock()
	defer ws.rmu.Unlock()
	for ws.remaining == 0 {
		if err := ws.nextFrame(); err != nil {
			return 0, ws.fail(err)
		}
	}
	if int64(len(p)) > ws.remaining {
		p = p[:ws.remaining]
	}
	ws.c.SetReadDeadline(time.Now().Add(ws.idle))
	n, err := ws.br.Read(p)
	if ws.masked {
		ws.maskPos = maskBytes(ws.mask, ws.maskPos, p[:n])
	}
	ws.remaining -= int64(n)
	if err != nil {
		return n, ws.fail(err)
	}
	return n, nil
}

// fail closes the link after a read error and says why.
func (ws *Conn) fail(err error) error {
	select {
	case <-ws.closed:
		return io.EOF
	default:
	}
	if errors.Is(err, io.EOF) {
		ws.closeWith(nil)
		return io.EOF
	}
	ws.closeWith(err)
	return err
}

// nextFrame reads frame headers until a data frame with a payload starts. Control
// frames are handled here.
func (ws *Conn) nextFrame() error {
	var hdr [2]byte
	ws.c.SetReadDeadline(time.Now().Add(ws.idle))
	if _, err := io.ReadFull(ws.br, hdr[:]); err != nil {
		return err
	}
	fin := hdr[0]&0x80 != 0
	if hdr[0]&0x70 != 0 {
		return errors.New("tunnel: frame uses an extension the link didn't agree to")
	}
	op := hdr[0] & 0x0F
	masked := hdr[1]&0x80 != 0
	if masked == ws.client {
		if ws.client {
			return errors.New("tunnel: masked frame from the server")
		}
		return errors.New("tunnel: unmasked frame from the client")
	}
	n := int64(hdr[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(ws.br, b[:]); err != nil {
			return err
		}
		n = int64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(ws.br, b[:]); err != nil {
			return err
		}
		u := binary.BigEndian.Uint64(b[:])
		if u > 1<<62 {
			return errors.New("tunnel: frame too long")
		}
		n = int64(u)
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(ws.br, mask[:]); err != nil {
			return err
		}
	}
	switch op {
	case opBinary, opContinuation:
		ws.remaining, ws.masked, ws.mask, ws.maskPos = n, masked, mask, 0
		return nil
	case opText:
		return errors.New("tunnel: text frame on a binary link")
	case opClose, opPing, opPong:
		if !fin || n > 125 {
			return errors.New("tunnel: malformed control frame")
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(ws.br, payload); err != nil {
			return err
		}
		if masked {
			maskBytes(mask, 0, payload)
		}
		switch op {
		case opPing:
			if err := ws.writeFrame(opPong, payload); err != nil {
				return err
			}
		case opClose:
			// Echo the close and end the link (section 5.5.1).
			code := uint16(1005)
			if len(payload) >= 2 {
				code = binary.BigEndian.Uint16(payload)
			}
			_ = ws.writeFrame(opClose, payload[:min(len(payload), 2)])
			if code == 1000 || code == 1001 || code == 1005 {
				return io.EOF
			}
			return &CloseError{Code: code, Reason: string(payload[min(len(payload), 2):])}
		}
		return nil
	default:
		return fmt.Errorf("tunnel: unknown opcode %d", op)
	}
}

// Write sends p as one binary frame.
func (ws *Conn) Write(p []byte) (int, error) {
	if err := ws.writeFrame(opBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (ws *Conn) writeFrame(op byte, p []byte) error {
	ws.wmu.Lock()
	defer ws.wmu.Unlock()
	select {
	case <-ws.closed:
		return ErrClosed
	default:
	}
	ws.c.SetWriteDeadline(time.Now().Add(writeTimeout))
	err := ws.writeLocked(op, p)
	if err != nil {
		go ws.closeWith(err)
	}
	return err
}

// writeLocked writes one frame; the caller holds wmu.
func (ws *Conn) writeLocked(op byte, p []byte) error {
	var hdr [14]byte
	hdr[0] = 0x80 | op
	n := 2
	switch l := len(p); {
	case l < 126:
		hdr[1] = byte(l)
	case l <= 0xFFFF:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:], uint16(l))
		n += 2
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:], uint64(l))
		n += 8
	}
	if !ws.client {
		bufs := net.Buffers{hdr[:n], p}
		_, err := bufs.WriteTo(ws.c)
		return err
	}
	hdr[1] |= 0x80
	var mask [4]byte
	binary.LittleEndian.PutUint32(mask[:], mrand.Uint32())
	copy(hdr[n:], mask[:])
	n += 4
	need := n + len(p)
	if cap(ws.wbuf) < need {
		ws.wbuf = make([]byte, need)
	}
	buf := ws.wbuf[:need]
	copy(buf, hdr[:n])
	copy(buf[n:], p)
	maskBytes(mask, 0, buf[n:])
	_, err := ws.c.Write(buf)
	if cap(ws.wbuf) > 1<<20 {
		ws.wbuf = nil // don't keep a big buffer from one large write
	}
	return err
}

// maskBytes XORs b with the mask starting at position pos, eight bytes at a time
// where it can, and returns the position after b.
func maskBytes(mask [4]byte, pos int, b []byte) int {
	i := 0
	if len(b) >= 16 {
		var key [8]byte
		for j := range key {
			key[j] = mask[(pos+j)&3]
		}
		k := binary.LittleEndian.Uint64(key[:])
		for ; i+8 <= len(b); i += 8 {
			v := binary.LittleEndian.Uint64(b[i:])
			binary.LittleEndian.PutUint64(b[i:], v^k)
		}
	}
	for ; i < len(b); i++ {
		b[i] ^= mask[(pos+i)&3]
	}
	return (pos + len(b)) & 3
}

// Close sends a normal close and closes the connection.
func (ws *Conn) Close() error {
	ws.shutdown(nil, []byte{0x03, 0xE8}) // 1000, normal
	return nil
}

// CloseWith closes the link, telling the other end why with a close code (4000 to
// 4999 are the application's) and a short reason.
func (ws *Conn) CloseWith(code uint16, reason string) {
	payload := make([]byte, 2, 2+len(reason))
	binary.BigEndian.PutUint16(payload, code)
	payload = append(payload, reason...)
	ws.shutdown(nil, payload[:min(len(payload), 125)])
}

func (ws *Conn) closeWith(err error) { ws.shutdown(err, nil) }

// shutdown closes the link once. A close frame goes out first if one is given and no
// other write holds the line (a stuck write mustn't hold up closing).
func (ws *Conn) shutdown(err error, closePayload []byte) {
	ws.closeOnce.Do(func() {
		if closePayload != nil && ws.wmu.TryLock() {
			ws.c.SetWriteDeadline(time.Now().Add(time.Second))
			ws.writeLocked(opClose, closePayload)
			ws.wmu.Unlock()
		}
		ws.closeErr = err
		close(ws.closed)
		ws.c.Close()
	})
}

// Err is why the link closed: nil for an orderly close or while it's open.
func (ws *Conn) Err() error {
	select {
	case <-ws.closed:
		return ws.closeErr
	default:
		return nil
	}
}

// LocalAddr is the underlying connection's local address.
func (ws *Conn) LocalAddr() net.Addr { return ws.c.LocalAddr() }

// RemoteAddr is the underlying connection's remote address.
func (ws *Conn) RemoteAddr() net.Addr { return ws.c.RemoteAddr() }

// SetDeadline does nothing: the Conn keeps its own timeouts.
func (ws *Conn) SetDeadline(time.Time) error { return nil }

// SetReadDeadline does nothing: the Conn keeps its own timeouts.
func (ws *Conn) SetReadDeadline(time.Time) error { return nil }

// SetWriteDeadline does nothing: the Conn keeps its own timeouts.
func (ws *Conn) SetWriteDeadline(time.Time) error { return nil }

// HandshakeError is a refused WebSocket handshake: the server answered with an
// ordinary HTTP response instead of switching protocols.
type HandshakeError struct {
	Status int
	Header http.Header
	Body   []byte
}

func (e *HandshakeError) Error() string {
	return fmt.Sprintf("tunnel: the server answered %d %s instead of opening the link", e.Status, http.StatusText(e.Status))
}

// IsUpgrade reports whether r asks to open a WebSocket.
func IsUpgrade(r *http.Request) bool {
	return headerHas(r.Header, "Connection", "upgrade") && strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// Accept completes the server side of the handshake on r, adding header to the 101
// response, and returns the link. On a bad handshake it answers 400 itself.
func Accept(w http.ResponseWriter, r *http.Request, header http.Header) (*Conn, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if r.Method != http.MethodGet || !IsUpgrade(r) || key == "" {
		http.Error(w, "This endpoint takes a WebSocket.", http.StatusBadRequest)
		return nil, errors.New("tunnel: not a WebSocket handshake")
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		http.Error(w, "Unsupported WebSocket version.", http.StatusUpgradeRequired)
		return nil, errors.New("tunnel: unsupported WebSocket version")
	}
	c, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "Can't open a WebSocket here.", http.StatusInternalServerError)
		return nil, fmt.Errorf("tunnel: hijack: %w", err)
	}
	c.SetDeadline(time.Time{})
	var b strings.Builder
	b.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ")
	b.WriteString(AcceptKey(key))
	b.WriteString("\r\n")
	for k, vs := range header {
		for _, v := range vs {
			b.WriteString(k + ": " + v + "\r\n")
		}
	}
	b.WriteString("\r\n")
	c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := brw.WriteString(b.String()); err != nil {
		c.Close()
		return nil, err
	}
	if err := brw.Flush(); err != nil {
		c.Close()
		return nil, err
	}
	return newConn(c, brw.Reader, false), nil
}

// DialOptions adjust Dial.
type DialOptions struct {
	Header http.Header
	TLS    *tls.Config // for wss:// URLs; nil means the system's trusted roots
}

// Dial opens a WebSocket to a ws://, wss://, http:// or https:// URL. When the server
// refuses, the error is a *HandshakeError holding its answer and the response is
// returned too; on success the 101 response comes back for its headers.
func Dial(ctx context.Context, rawURL string, o DialOptions) (*Conn, *http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	secure := false
	switch u.Scheme {
	case "ws", "http":
	case "wss", "https":
		secure = true
	default:
		return nil, nil, fmt.Errorf("tunnel: %q is not a ws://, wss://, http:// or https:// address", rawURL)
	}
	addr := u.Host
	if u.Port() == "" {
		if secure {
			addr = net.JoinHostPort(u.Hostname(), "443")
		} else {
			addr = net.JoinHostPort(u.Hostname(), "80")
		}
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	} else {
		c.SetDeadline(time.Now().Add(30 * time.Second))
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if secure {
		conf := &tls.Config{}
		if o.TLS != nil {
			conf = o.TLS.Clone()
		}
		if conf.ServerName == "" {
			conf.ServerName = u.Hostname()
		}
		conf.NextProtos = []string{"http/1.1"} // a WebSocket upgrade is HTTP/1.1
		tc := tls.Client(c, conf)
		if err := tc.HandshakeContext(ctx); err != nil {
			c.Close()
			return nil, nil, err
		}
		c = tc
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	hu := *u
	hu.Scheme = map[bool]string{false: "http", true: "https"}[secure]
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hu.String(), nil)
	if err != nil {
		c.Close()
		return nil, nil, err
	}
	for k, vs := range o.Header {
		req.Header[k] = vs
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	if err := req.Write(c); err != nil {
		c.Close()
		return nil, nil, err
	}
	br := bufio.NewReaderSize(c, 32<<10)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		c.Close()
		return nil, nil, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		res.Body.Close()
		c.Close()
		return nil, res, &HandshakeError{Status: res.StatusCode, Header: res.Header, Body: body}
	}
	if !strings.EqualFold(res.Header.Get("Upgrade"), "websocket") || !headerHas(res.Header, "Connection", "upgrade") ||
		res.Header.Get("Sec-WebSocket-Accept") != AcceptKey(key) {
		c.Close()
		return nil, res, errors.New("tunnel: the server's handshake answer is wrong; is something between here and the panel rewriting it?")
	}
	c.SetDeadline(time.Time{})
	return newConn(c, br, true), res, nil
}

// headerHas reports whether a comma-separated header lists token, ignoring case.
func headerHas(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, f := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(f), token) {
				return true
			}
		}
	}
	return false
}
