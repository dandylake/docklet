package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"docklet/internal/activity"
	"docklet/internal/clientip"
	"docklet/internal/config"
	"docklet/internal/hosts"
)

func checks(r resp) map[string]map[string]any {
	out := map[string]map[string]any{}
	list, _ := r.body["checks"].([]any)
	for _, c := range list {
		m := c.(map[string]any)
		out[m["key"].(string)] = m
	}
	return out
}

func TestConnectionThroughATrustedProxy(t *testing.T) {
	h := newHarness(t, "127.0.0.1")
	b := h.claim()
	b.headers = map[string]string{"X-Forwarded-For": "203.0.113.24", "X-Forwarded-Proto": "https"}
	r := b.do("GET", "/api/connection", nil)
	c := checks(r)
	if r.status != 200 || r.str("ip") != "203.0.113.24" || r.str("proxy") != "127.0.0.1" || r.body["public"] != true || r.body["secure"] != true {
		t.Fatalf("%d %v", r.status, r.body)
	}
	if c["https"]["state"] != CheckOK || c["proxy"]["state"] != CheckOK || c["proxy"]["detail"] != "Client IPs come from 127.0.0.1 (DOCKLET_TRUSTED_PROXIES)." {
		t.Fatalf("%v", c)
	}
	if c["twofactor"]["state"] != CheckWarn || c["port"]["state"] != CheckUnknown {
		t.Fatalf("%v", c)
	}
	h.enable2FA(b)
	if c := checks(b.do("GET", "/api/connection", nil)); c["twofactor"]["state"] != CheckOK {
		t.Fatalf("2FA on: %v", c["twofactor"])
	}

	// Plain HTTP from the internet is red; from the LAN amber.
	b.headers = map[string]string{"X-Forwarded-For": "203.0.113.24", "X-Forwarded-Proto": "http"}
	if c := checks(b.do("GET", "/api/connection", nil)); c["https"]["state"] != CheckBad {
		t.Fatalf("public over HTTP: %v", c["https"])
	}
	b.headers = map[string]string{"X-Forwarded-For": "192.168.1.42"}
	r = b.do("GET", "/api/connection", nil)
	if c := checks(r); c["https"]["state"] != CheckWarn || r.body["public"] != false {
		t.Fatalf("LAN over HTTP: %v", r.body)
	}
	if r := h.browser().do("GET", "/api/connection", nil); r.status != 401 {
		t.Fatalf("without a session: %d", r.status)
	}
}

func TestConnectionWithAnUntrustedForwarder(t *testing.T) {
	h := newHarness(t, "")
	b := h.claim()
	b.headers = map[string]string{"X-Forwarded-For": "203.0.113.24", "X-Forwarded-Proto": "https"}
	r := b.do("GET", "/api/connection", nil)
	c := checks(r)
	if r.str("ip") != "127.0.0.1" || r.body["secure"] != false || c["proxy"]["state"] != CheckWarn || c["https"]["state"] != CheckWarn {
		t.Fatalf("%v", r.body)
	}
	b.headers = nil
	if c := checks(b.do("GET", "/api/connection", nil)); c["proxy"]["state"] != CheckInfo {
		t.Fatalf("no proxy: %v", c["proxy"])
	}
}

func TestHTTPSCheck(t *testing.T) {
	direct := clientip.Info{Secure: true}
	viaProxy := clientip.Info{Secure: true, Proxy: true}
	for _, c := range []struct {
		info   clientip.Info
		public bool
		want   string
	}{{direct, true, CheckOK}, {viaProxy, true, CheckOK}, {clientip.Info{}, true, CheckBad}, {clientip.Info{}, false, CheckWarn}} {
		if got := httpsCheck(c.info, c.public); got.State != c.want {
			t.Errorf("%+v public=%v: %+v", c.info, c.public, got)
		}
	}
	if httpsCheck(direct, false).Detail != "Your connection is encrypted end to end." {
		t.Error("direct HTTPS detail")
	}
}

// inspectOnly answers the agent's container inspect with ports.
type inspectOnly string

func (p inspectOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != "/docker/containers/docklet/json" {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(bytes.NewReader([]byte(`{"error":"no"}`))), Header: http.Header{}}, nil
	}
	body := `{"NetworkSettings":{"Ports":` + string(p) + `}}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(body))), Header: http.Header{"Content-Type": {"application/json"}}}, nil
}

func TestPortCheck(t *testing.T) {
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"DOCKLET_ADDR": ":9000", "DOCKLET_STATE": t.TempDir()}[k]
	})
	srv := func(ports string, self string) *Server {
		reg := hosts.NewRegistry()
		reg.Add(&hosts.Host{ID: hosts.LocalID, Name: "local", Local: true, Transport: inspectOnly(ports)})
		return New(Options{Config: cfg, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Hosts: reg, Self: self})
	}
	proxy := clientip.Info{Proxy: true}
	direct := clientip.Info{}
	ctx := context.Background()
	for _, c := range []struct {
		ports, self string
		info        clientip.Info
		state       string
		title       string
	}{
		{`{"9000/tcp":[{"HostIp":"0.0.0.0","HostPort":"9000"},{"HostIp":"::","HostPort":"9000"}]}`, "docklet", proxy, CheckWarn, "Port 9000 is published"},
		{`{"9000/tcp":[{"HostIp":"","HostPort":"8080"}]}`, "docklet", direct, CheckInfo, "Port 8080 is published"},
		{`{"9000/tcp":[{"HostIp":"127.0.0.1","HostPort":"9000"}]}`, "docklet", proxy, CheckOK, "Port 9000 is bound to 127.0.0.1"},
		{`{"9000/tcp":[{"HostIp":"192.168.1.10","HostPort":"9000"}]}`, "docklet", proxy, CheckOK, "Port 9000 is published on 192.168.1.10"},
		{`{"9000/tcp":null}`, "docklet", proxy, CheckOK, "Port 9000 isn't published"},
		{`{}`, "", proxy, CheckUnknown, "Port 9000: can't tell"},
		{`{}`, "someone-else", proxy, CheckUnknown, "Port 9000: can't tell"},
	} {
		got := srv(c.ports, c.self).portCheck(ctx, c.info)
		if got.State != c.state || got.Title != c.title {
			t.Errorf("%s (self %q): %+v", c.ports, c.self, got)
		}
	}
}

func TestUnlockIP(t *testing.T) {
	h := newHarness(t, "127.0.0.1")
	admin := h.claim()
	attacker := h.browser("X-Forwarded-For", "45.155.204.11")
	for i := 0; i < 10; i++ {
		h.clock.Add(time.Minute)
		attacker.do("POST", "/api/login", map[string]string{"email": email, "password": "wrong-password-123"})
	}
	if r := attacker.do("POST", "/api/login", map[string]string{"email": email, "password": password}); r.status != 429 {
		t.Fatalf("not locked: %d", r.status)
	}
	res := admin.raw("GET", "/api/lockouts", "")
	var locks []struct {
		IP    netip.Addr
		Until time.Time
	}
	jsonDecode(t, res.Body, &locks)
	if len(locks) != 1 || locks[0].IP.String() != "45.155.204.11" || !locks[0].Until.Equal(h.clock.Now().Add(15*time.Minute)) {
		t.Fatalf("%+v", locks)
	}
	if r := admin.do("DELETE", "/api/lockouts/45.155.204.11", nil); r.status != 204 {
		t.Fatalf("unlock: %d %v", r.status, r.body)
	}
	if r := attacker.do("POST", "/api/login", map[string]string{"email": email, "password": password}); r.status != 200 {
		t.Fatalf("after unlock: %d %v", r.status, r.body)
	}
	e := activity.Open(h.dir).Recent(1, func(e activity.Entry) bool { return e.Action == "Unlocked IP" })
	if len(e) != 1 || e[0].Target != "45.155.204.11" || e[0].Type != "settings" || e[0].Who != "admin" {
		t.Fatalf("%+v", e)
	}
	if r := admin.do("DELETE", "/api/lockouts/45.155.204.11", nil); r.status != 404 {
		t.Fatalf("again: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/lockouts/nope", nil); r.status != 400 {
		t.Fatalf("bad ip: %d", r.status)
	}
	if r := h.browser().do("DELETE", "/api/lockouts/45.155.204.11", nil); r.status != 401 {
		t.Fatalf("without a session: %d", r.status)
	}
}

func jsonDecode(t *testing.T, r io.ReadCloser, v any) {
	t.Helper()
	defer r.Close()
	if err := json.NewDecoder(r).Decode(v); err != nil {
		t.Fatal(err)
	}
}
