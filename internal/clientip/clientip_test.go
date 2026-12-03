package clientip

import (
	"crypto/tls"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func resolver(t *testing.T, cidrs ...string) *Resolver {
	var ps []netip.Prefix
	for _, c := range cidrs {
		ps = append(ps, netip.MustParsePrefix(c))
	}
	return New(ps)
}

func TestUntrustedPeerCannotSetHeaders(t *testing.T) {
	r := resolver(t, "172.18.0.0/16")
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "203.0.113.9:5555"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	req.Header.Set("CF-Connecting-IP", "5.6.7.8")
	req.Header.Set("X-Forwarded-Proto", "https")
	info := r.Resolve(req)
	if info.IP.String() != "203.0.113.9" || info.Secure || info.Proxy {
		t.Fatalf("untrusted peer influenced result: %+v", info)
	}
}

func TestNoProxiesConfigured(t *testing.T) {
	r := resolver(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:5555"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	req.Header.Set("X-Forwarded-Proto", "https")
	if info := r.Resolve(req); info.IP.String() != "127.0.0.1" || info.Secure {
		t.Fatalf("got %+v", info)
	}
}

func TestTrustedProxyForwardedFor(t *testing.T) {
	r := resolver(t, "172.18.0.0/16", "10.0.0.1/32")
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "172.18.0.5:40000"
	// The client spoofs a leading entry; the real client is the right-most untrusted hop.
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.24, 10.0.0.1")
	req.Header.Set("X-Forwarded-Proto", "https")
	info := r.Resolve(req)
	if info.IP.String() != "203.0.113.24" {
		t.Fatalf("client IP = %v, want 203.0.113.24", info.IP)
	}
	if !info.Secure || !info.Proxy || info.Peer.String() != "172.18.0.5" {
		t.Fatalf("got %+v", info)
	}
}

func TestTrustedProxyMultipleHeaderLines(t *testing.T) {
	r := resolver(t, "172.18.0.0/16")
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "172.18.0.5:40000"
	req.Header.Add("X-Forwarded-For", "9.9.9.9")
	req.Header.Add("X-Forwarded-For", "198.51.100.7")
	if info := r.Resolve(req); info.IP.String() != "198.51.100.7" {
		t.Fatalf("got %v", info.IP)
	}
}

func TestCloudflareHeaderWins(t *testing.T) {
	r := resolver(t, "172.18.0.0/16")
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "172.18.0.9:1"
	req.Header.Set("CF-Connecting-IP", "2001:db8::1")
	req.Header.Set("X-Forwarded-For", "203.0.113.1")
	if info := r.Resolve(req); info.IP.String() != "2001:db8::1" {
		t.Fatalf("got %v", info.IP)
	}
}

func TestTrustedProxyReportsHTTP(t *testing.T) {
	r := resolver(t, "172.18.0.0/16")
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "172.18.0.9:1"
	req.TLS = &tls.ConnectionState{} // TLS to the proxy hop, but the proxy says the client used http
	req.Header.Set("X-Forwarded-Proto", "http")
	if info := r.Resolve(req); info.Secure {
		t.Fatal("want Secure=false when trusted proxy reports http")
	}
}

func TestDirectTLS(t *testing.T) {
	r := resolver(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "[2001:db8::5]:443"
	req.TLS = &tls.ConnectionState{}
	if info := r.Resolve(req); !info.Secure || info.IP.String() != "2001:db8::5" {
		t.Fatalf("got %+v", info)
	}
}

func TestGarbageForwardedForFallsBack(t *testing.T) {
	r := resolver(t, "172.18.0.0/16")
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "172.18.0.9:1"
	req.Header.Set("X-Forwarded-For", "not-an-ip")
	if info := r.Resolve(req); info.IP.String() != "172.18.0.9" {
		t.Fatalf("got %v", info.IP)
	}
}

func TestMappedIPv4Peer(t *testing.T) {
	r := resolver(t, "172.18.0.0/16")
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "[::ffff:172.18.0.5]:1"
	req.Header.Set("X-Forwarded-For", "203.0.113.24")
	if info := r.Resolve(req); info.IP.String() != "203.0.113.24" {
		t.Fatalf("got %v", info.IP)
	}
}
