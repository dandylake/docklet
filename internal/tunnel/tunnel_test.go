package tunnel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAcceptKeyMatchesTheRFC(t *testing.T) {
	// RFC 6455 section 1.3.
	if got := AcceptKey("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("AcceptKey = %q", got)
	}
}

func TestMaskingMatchesByteByByte(t *testing.T) {
	mask := [4]byte{0x37, 0xfa, 0x21, 0x3d}
	for _, n := range []int{0, 1, 3, 7, 8, 15, 16, 17, 63, 1000} {
		for pos := 0; pos < 4; pos++ {
			b := make([]byte, n)
			for i := range b {
				b[i] = byte(i * 7)
			}
			want := make([]byte, n)
			for i := range want {
				want[i] = b[i] ^ mask[(pos+i)&3]
			}
			end := maskBytes(mask, pos, b)
			if !bytes.Equal(b, want) || end != (pos+n)&3 {
				t.Fatalf("n=%d pos=%d: wrong mask", n, pos)
			}
		}
	}
	// The RFC's example: "Hello" masked with 37 fa 21 3d.
	b := []byte("Hello")
	maskBytes(mask, 0, b)
	if !bytes.Equal(b, []byte{0x7f, 0x9f, 0x4d, 0x51, 0x58}) {
		t.Fatalf("masked Hello = % x", b)
	}
}

// pair returns a client and server Conn over a TCP connection.
func pair(t *testing.T) (client, server *Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ch := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		ch <- c
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	s := <-ch
	client, server = newConn(c, nil, true), newConn(s, nil, false)
	t.Cleanup(func() { client.Close(); server.Close() })
	return client, server
}

func TestFramesOfEverySizeArriveWhole(t *testing.T) {
	client, server := pair(t)
	sizes := []int{1, 125, 126, 127, 65535, 65536, 200000}
	go func() {
		for _, n := range sizes {
			client.Write(bytes.Repeat([]byte{byte(n)}, n))
		}
	}()
	for _, n := range sizes {
		got := make([]byte, n)
		if _, err := io.ReadFull(server, got); err != nil {
			t.Fatalf("size %d: %v", n, err)
		}
		if !bytes.Equal(got, bytes.Repeat([]byte{byte(n)}, n)) {
			t.Fatalf("size %d: payload changed", n)
		}
	}
	// And the other way, unmasked.
	go server.Write([]byte("from the server"))
	got := make([]byte, 15)
	if _, err := io.ReadFull(client, got); err != nil || string(got) != "from the server" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// raw returns a server Conn and the client's raw socket, for writing frames by hand.
func raw(t *testing.T) (net.Conn, *Conn) {
	t.Helper()
	a, b := net.Pipe()
	s := newConn(a, nil, false)
	t.Cleanup(func() { s.Close(); b.Close() })
	return b, s
}

func frame(op byte, masked bool, payload []byte) []byte {
	b := []byte{0x80 | op, byte(len(payload))}
	if !masked {
		return append(b, payload...)
	}
	b[1] |= 0x80
	mask := [4]byte{1, 2, 3, 4}
	p := append([]byte(nil), payload...)
	maskBytes(mask, 0, p)
	return append(append(b, mask[:]...), p...)
}

func TestServerRefusesUnmaskedFrames(t *testing.T) {
	c, s := raw(t)
	go c.Write(frame(opBinary, false, []byte("hi")))
	_, err := s.Read(make([]byte, 10))
	if err == nil || !strings.Contains(err.Error(), "unmasked") {
		t.Fatalf("err = %v", err)
	}
	<-s.Done()
}

func TestPingIsAnsweredWithPong(t *testing.T) {
	c, s := raw(t)
	go s.Read(make([]byte, 10))
	go c.Write(frame(opPing, true, []byte("abc")))
	got := make([]byte, 5)
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte{0x80 | opPong, 3, 'a', 'b', 'c'}) {
		t.Fatalf("answer = % x", got)
	}
}

func TestCloseIsEchoedAndCarriesTheReason(t *testing.T) {
	c, s := raw(t)
	errc := make(chan error, 1)
	go func() {
		_, err := s.Read(make([]byte, 10))
		errc <- err
	}()
	payload := binary.BigEndian.AppendUint16(nil, 4001)
	payload = append(payload, "revoked"...)
	go c.Write(frame(opClose, true, payload))
	echo := make([]byte, 4)
	if _, err := io.ReadFull(c, echo); err != nil {
		t.Fatal(err)
	}
	if echo[0] != 0x80|opClose || binary.BigEndian.Uint16(echo[2:]) != 4001 {
		t.Fatalf("echo = % x", echo)
	}
	err := <-errc
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != 4001 || ce.Reason != "revoked" {
		t.Fatalf("err = %v", err)
	}
	<-s.Done()
	if !errors.As(s.Err(), &ce) {
		t.Fatalf("Err = %v", s.Err())
	}
}

func TestNormalCloseReadsAsEOF(t *testing.T) {
	client, server := pair(t)
	go client.Close()
	if _, err := server.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	<-server.Done()
	if server.Err() != nil {
		t.Fatalf("Err = %v", server.Err())
	}
}

// link starts a panel (the WebSocket server, holding the Link) and an agent (dialing
// out and serving h), as in production.
func link(t *testing.T, h http.Handler) (*Link, *Conn) {
	t.Helper()
	links := make(chan *Link, 1)
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := Accept(w, r, http.Header{"Docklet-Test": {"yes"}})
		if err != nil {
			return
		}
		l, err := NewLink(ws)
		if err != nil {
			t.Error(err)
			return
		}
		links <- l
	}))
	t.Cleanup(panel.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ws, res, err := Dial(ctx, "ws"+strings.TrimPrefix(panel.URL, "http")+"/connect", DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Header.Get("Docklet-Test") != "yes" {
		t.Fatal("the 101 lost the panel's header")
	}
	go Serve(ctx, ws, h)
	l := <-links
	t.Cleanup(func() { l.Close() })
	return l, ws
}

func get(t *testing.T, l *Link, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", "http://agent"+path, nil)
	res, err := l.RoundTrip(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	return res
}

func TestRefusedHandshakeReturnsTheAnswer(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"code":"bad_token"}`)
	}))
	defer panel.Close()
	_, res, err := Dial(context.Background(), panel.URL, DialOptions{})
	var he *HandshakeError
	if !errors.As(err, &he) || he.Status != 401 || string(he.Body) != `{"code":"bad_token"}` || res == nil {
		t.Fatalf("err = %v", err)
	}
}

func TestManyConcurrentRequests(t *testing.T) {
	l, _ := link(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s", r.URL.Path, body)
	}))
	var wg sync.WaitGroup
	errs := make(chan error, 100)
	for i := range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest("POST", "http://agent/n/"+fmt.Sprint(i), strings.NewReader(fmt.Sprint("body", i)))
			res, err := l.RoundTrip(req)
			if err != nil {
				errs <- err
				return
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if want := fmt.Sprintf("/n/%d body%d", i, i); string(b) != want {
				errs <- fmt.Errorf("got %q, want %q", b, want)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestSlowReaderDoesNotStallAFastOne(t *testing.T) {
	chunk := bytes.Repeat([]byte("x"), 32<<10)
	l, _ := link(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := 64 << 20
		if r.URL.Path == "/slow" {
			n = 1 << 40 // until the reader goes away
		}
		for sent := 0; sent < n; sent += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	slow := get(t, l, "/slow")
	defer slow.Body.Close()
	slow.Body.Read(make([]byte, 1)) // started, then never read again
	done := make(chan int64, 1)
	go func() {
		fast := get(t, l, "/fast")
		n, _ := io.Copy(io.Discard, fast.Body)
		fast.Body.Close()
		done <- n
	}()
	select {
	case n := <-done:
		if n != 64<<20 {
			t.Fatalf("fast stream got %d bytes", n)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the fast stream stalled behind the slow one")
	}
}

func TestLargeStream(t *testing.T) {
	size := int64(1 << 30)
	if raceEnabled || testing.Short() {
		size = 64 << 20
	}
	chunk := make([]byte, 256<<10)
	for i := range chunk {
		chunk[i] = byte(i * 31)
	}
	l, _ := link(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" { // an upload: hash what arrives
			h := sha256.New()
			n, err := io.Copy(h, r.Body)
			fmt.Fprintf(w, "%d %x %v", n, h.Sum(nil), err)
			return
		}
		for sent := int64(0); sent < size; sent += int64(len(chunk)) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	want := sha256.New()
	for sent := int64(0); sent < size; sent += int64(len(chunk)) {
		want.Write(chunk)
	}
	res := get(t, l, "/download")
	h := sha256.New()
	n, err := io.Copy(h, res.Body)
	res.Body.Close()
	if err != nil || n != size || !bytes.Equal(h.Sum(nil), want.Sum(nil)) {
		t.Fatalf("download: %d bytes, %v", n, err)
	}
	pr, pw := io.Pipe()
	go func() {
		for sent := int64(0); sent < size; sent += int64(len(chunk)) {
			pw.Write(chunk)
		}
		pw.Close()
	}()
	req, _ := http.NewRequest("POST", "http://agent/upload", pr)
	res, err = l.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if wantAns := fmt.Sprintf("%d %x <nil>", size, want.Sum(nil)); string(b) != wantAns {
		t.Fatalf("upload answer %q, want %q", b, wantAns)
	}
}

func TestLinkDroppingMidRequest(t *testing.T) {
	started := make(chan struct{})
	l, agentEnd := link(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("part of it"))
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	res := get(t, l, "/follow")
	<-started
	b := make([]byte, 10)
	if _, err := io.ReadFull(res.Body, b); err != nil {
		t.Fatal(err)
	}
	agentEnd.c.Close() // the network goes, without a close frame
	errc := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(res.Body)
		errc <- err
	}()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("the body ended cleanly after the link dropped")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the reader hung after the link dropped")
	}
	select {
	case <-l.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done didn't fire")
	}
	req, _ := http.NewRequest("GET", "http://agent/status", nil)
	if _, err := l.RoundTrip(req); !errors.Is(err, ErrClosed) {
		t.Fatalf("after the drop: %v", err)
	}
}

func TestBackoffDoublesToTheCap(t *testing.T) {
	var b Backoff
	want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60}
	for i, w := range want {
		d, w := b.Next(), w*time.Second
		if d < w-w/10 || d > w+w/10 {
			t.Fatalf("wait %d = %v, want about %v", i, d, w)
		}
	}
	b.Reset()
	if d := b.Next(); d > 1100*time.Millisecond {
		t.Fatalf("after Reset: %v", d)
	}
}
