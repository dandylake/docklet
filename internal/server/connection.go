package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	"docklet/internal/activity"
	"docklet/internal/clientip"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
)

func (s *Server) connectionRoutes() {
	s.mux.Handle("GET /api/connection", s.authed(s.handleConnection))
	s.mux.Handle("GET /api/lockouts", s.authed(s.handleLockouts))
	s.mux.Handle("DELETE /api/lockouts/{ip}", s.authed(s.handleUnlock))
}

// Check states, as the board colours them.
const (
	CheckOK      = "ok"      // green
	CheckWarn    = "warn"    // amber
	CheckBad     = "bad"     // red
	CheckInfo    = "info"    // grey: nothing to do
	CheckUnknown = "unknown" // Docklet can't tell
)

// Check is one card of "How you're connected".
type Check struct {
	Key    string `json:"key"` // https, proxy, twofactor, port
	State  string `json:"state"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// Connection is GET /api/connection: about the request it was asked in.
type Connection struct {
	IP        string  `json:"ip"`
	Proxy     string  `json:"proxy,omitempty"` // the trusted proxy that forwarded it
	Public    bool    `json:"public"`          // the client IP is on the internet
	Secure    bool    `json:"secure"`
	TwoFactor bool    `json:"twoFactor"`
	Checks    []Check `json:"checks"`
}

func (s *Server) handleConnection(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	httpx.JSON(w, http.StatusOK, s.connection(ctx, r))
}

func (s *Server) connection(ctx context.Context, r *http.Request) Connection {
	info := clientip.From(r.Context())
	c := Connection{IP: info.IP.String(), Public: clientip.Public(info.IP), Secure: info.Secure, TwoFactor: s.auth.Status().TwoFactor}
	if info.Proxy {
		c.Proxy = info.Peer.String()
	}
	c.Checks = []Check{httpsCheck(info, c.Public), s.proxyCheck(r, info), twoFactorCheck(c.TwoFactor), s.portCheck(ctx, info)}
	return c
}

func httpsCheck(info clientip.Info, public bool) Check {
	switch {
	case info.Secure && info.Proxy:
		return Check{"https", CheckOK, "HTTPS", "Your connection to the proxy is encrypted."}
	case info.Secure:
		return Check{"https", CheckOK, "HTTPS", "Your connection is encrypted end to end."}
	case public:
		return Check{"https", CheckBad, "Plain HTTP from the internet", "Your password and session travel unencrypted. Put Docklet behind HTTPS, or reach it over a VPN."}
	default:
		return Check{"https", CheckWarn, "Plain HTTP", "Fine on a trusted LAN. Anywhere else, put Docklet behind HTTPS."}
	}
}

// forwardingHeaders are the headers a reverse proxy adds.
var forwardingHeaders = []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-Ip", "Forwarded", "Cf-Connecting-Ip"}

func (s *Server) proxyCheck(r *http.Request, info clientip.Info) Check {
	if info.Proxy {
		p, _ := s.ip.TrustedBy(info.Peer)
		from := p.String()
		if p.Bits() == p.Addr().BitLen() {
			from = p.Addr().String()
		}
		return Check{"proxy", CheckOK, "Trusted proxy", "Client IPs come from " + from + " (DOCKLET_TRUSTED_PROXIES)."}
	}
	for _, h := range forwardingHeaders {
		if r.Header.Get(h) != "" {
			return Check{"proxy", CheckWarn, "Untrusted proxy", "Forwarding headers from " + info.Peer.String() +
				" are ignored, so sign-in limits and the activity log see the proxy, not you. Add it to DOCKLET_TRUSTED_PROXIES."}
		}
	}
	return Check{"proxy", CheckInfo, "Trusted proxy: not used", "Requests reach Docklet directly."}
}

func twoFactorCheck(on bool) Check {
	if on {
		return Check{"twofactor", CheckOK, "Two-factor on", "Codes are required on new devices."}
	}
	return Check{"twofactor", CheckWarn, "Two-factor off", "Anyone with the password can sign in. Turn it on below."}
}

// portCheck looks at how Docklet's own container publishes its port.
func (s *Server) portCheck(ctx context.Context, info clientip.Info) Check {
	port := listenPort(s.cfg.Addr)
	unknown := func(why string) Check { return Check{"port", CheckUnknown, "Port " + port + ": can't tell", why} }
	if s.self == "" {
		return unknown("Docklet isn't running in a container, so it can't see how its port is published.")
	}
	h, ok := s.localHost()
	if !ok {
		return unknown("Docklet can't reach its local agent.")
	}
	var ctr struct {
		NetworkSettings struct {
			Ports map[string][]struct{ HostIp, HostPort string }
		}
	}
	if err := h.GetJSON(ctx, "/docker/containers/"+url.PathEscape(s.self)+"/json", &ctr); err != nil {
		return unknown("Docklet couldn't inspect its own container: " + err.Error())
	}
	binds := ctr.NetworkSettings.Ports[port+"/tcp"]
	if len(binds) == 0 {
		return Check{"port", CheckOK, "Port " + port + " isn't published", "Only containers on Docklet's networks can reach it directly."}
	}
	var all, local []string
	var other string
	hostPort := binds[0].HostPort
	for _, b := range binds {
		a, err := netip.ParseAddr(b.HostIp)
		switch {
		case b.HostIp == "" || (err == nil && a.IsUnspecified()):
			all = append(all, net.JoinHostPort(orNone(b.HostIp, "0.0.0.0"), b.HostPort))
		case err == nil && a.IsLoopback():
			local = append(local, b.HostIp)
		default:
			other = b.HostIp
		}
	}
	switch {
	case len(all) > 0 && info.Proxy:
		return Check{"port", CheckWarn, "Port " + hostPort + " is published",
			fmt.Sprintf("Docklet listens on %s. If you only use the proxy, remove the ports: entry or bind it to 127.0.0.1.", all[0])}
	case len(all) > 0:
		return Check{"port", CheckInfo, "Port " + hostPort + " is published", fmt.Sprintf("Docklet listens on %s, which is how you're reaching it. Keep it off the internet.", all[0])}
	case other != "":
		return Check{"port", CheckOK, "Port " + hostPort + " is published on " + other, "Only that address reaches it directly."}
	default:
		return Check{"port", CheckOK, "Port " + hostPort + " is bound to " + local[0], "Only this machine can reach it directly."}
	}
}

func listenPort(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil || p == "" {
		return "9000"
	}
	return p
}

// localHost is the panel's own agent.
func (s *Server) localHost() (*hosts.Host, bool) {
	if s.hosts == nil {
		return nil, false
	}
	return s.hosts.Get(hosts.LocalID)
}

// ---- lockouts ----

func (s *Server) handleLockouts(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.auth.Throttle.Locked())
}

func (s *Server) handleUnlock(w http.ResponseWriter, r *http.Request) {
	ip, err := netip.ParseAddr(r.PathValue("ip"))
	if err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "bad_ip", strconv.Quote(r.PathValue("ip"))+" isn't an IP address."))
		return
	}
	ip = ip.Unmap()
	if !s.auth.Throttle.Unlock(ip) {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "not_locked", ip.String()+" isn't locked."))
		return
	}
	s.act.Add(activity.Entry{Who: "admin", Type: "settings", Action: "Unlocked IP", Result: "ok", Target: ip.String(), Host: activity.PanelHost,
		IP: requestIP(r), Detail: "Sign-in from " + ip.String() + " is allowed again."})
	w.WriteHeader(http.StatusNoContent)
}
