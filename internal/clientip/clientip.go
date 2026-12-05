// Package clientip works out who a request came from and whether it arrived over HTTPS.
//
// Only requests whose socket address is in DOCKLET_TRUSTED_PROXIES may set the client IP
// (X-Forwarded-For, CF-Connecting-IP) or the protocol (X-Forwarded-Proto). Everything else
// uses the socket address and the connection's own TLS state.
package clientip

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Info describes where a request came from.
type Info struct {
	IP     netip.Addr // the client, after trusted proxies are peeled off
	Peer   netip.Addr // the socket address
	Proxy  bool       // true when Peer is a trusted proxy
	Secure bool       // HTTPS, directly or as reported by a trusted proxy
}

// Resolver resolves Info for requests.
type Resolver struct {
	trusted []netip.Prefix
}

// New returns a Resolver trusting the given prefixes.
func New(trusted []netip.Prefix) *Resolver { return &Resolver{trusted: trusted} }

// HasTrusted reports whether any proxy is configured.
func (r *Resolver) HasTrusted() bool { return len(r.trusted) > 0 }

func (r *Resolver) isTrusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range r.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Resolve works out the request's Info.
func (r *Resolver) Resolve(req *http.Request) Info {
	peer := parseHostPort(req.RemoteAddr)
	info := Info{IP: peer, Peer: peer, Secure: req.TLS != nil}
	if !peer.IsValid() || !r.isTrusted(peer) {
		return info
	}
	info.Proxy = true

	if ip, ok := parseAddr(req.Header.Get("CF-Connecting-IP")); ok {
		info.IP = ip
	} else if ip, ok := r.fromForwardedFor(req.Header.Values("X-Forwarded-For")); ok {
		info.IP = ip
	}

	if proto := firstValue(req.Header.Get("X-Forwarded-Proto")); proto != "" {
		info.Secure = strings.EqualFold(proto, "https")
	}
	return info
}

// fromForwardedFor walks X-Forwarded-For from the right, skipping trusted proxies, and
// returns the first address that isn't one. Entries left of that are client-controlled.
func (r *Resolver) fromForwardedFor(values []string) (netip.Addr, bool) {
	var hops []string
	for _, v := range values {
		hops = append(hops, strings.Split(v, ",")...)
	}
	var last netip.Addr
	for i := len(hops) - 1; i >= 0; i-- {
		ip, ok := parseAddr(hops[i])
		if !ok {
			// A malformed hop ends the trustworthy part of the chain.
			return last, last.IsValid()
		}
		last = ip
		if !r.isTrusted(ip) {
			return ip, true
		}
	}
	return last, last.IsValid()
}

func firstValue(s string) string {
	s, _, _ = strings.Cut(s, ",")
	return strings.TrimSpace(s)
}

func parseAddr(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Addr{}, false
	}
	if a, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}

func parseHostPort(s string) netip.Addr {
	host, _, err := net.SplitHostPort(s)
	if err != nil {
		host = s
	}
	a, _ := parseAddr(host)
	return a
}

type ctxKey struct{}

// Middleware stores the resolved Info in the request context.
func (r *Resolver) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		info := r.Resolve(req)
		next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), ctxKey{}, info)))
	})
}

// From returns the Info stored by Middleware.
func From(ctx context.Context) Info {
	info, _ := ctx.Value(ctxKey{}).(Info)
	return info
}

// String formats an address for display, "unknown" when missing.
func String(a netip.Addr) string {
	if !a.IsValid() {
		return "unknown"
	}
	return a.String()
}

// cgnat is 100.64.0.0/10, shared address space; Tailscale hands these out.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// Public reports whether a can be an address on the internet: not loopback, private
// (RFC 1918, fc00::/7), link-local, CGNAT or unspecified.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && !a.IsLoopback() && !a.IsPrivate() && !a.IsLinkLocalUnicast() && !a.IsLinkLocalMulticast() &&
		!a.IsUnspecified() && !a.IsMulticast() && !cgnat.Contains(a)
}

// TrustedBy returns the DOCKLET_TRUSTED_PROXIES entry that contains a.
func (r *Resolver) TrustedBy(a netip.Addr) (netip.Prefix, bool) {
	a = a.Unmap()
	for _, p := range r.trusted {
		if p.Contains(a) {
			return p, true
		}
	}
	return netip.Prefix{}, false
}
