package alerts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChannelsSendWhatEachExpects(t *testing.T) {
	var got []*http.Request
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got, bodies = append(got, r), append(bodies, string(b))
	}))
	defer srv.Close()
	m := Message{Title: "worker is crash-looping", Body: "homelab-01 · 4 restarts in 10 min", URL: "/containers/worker/logs?host=local", Priority: Critical}
	abs := func(p string) string { return "https://docklet.example" + p }
	ctx := context.Background()

	if err := SendChannel(ctx, Channel{Kind: Ntfy, Settings: map[string]string{"url": srv.URL + "/docklet-homelab"}, Secret: "tk"}, m, abs); err != nil {
		t.Fatal(err)
	}
	r := got[0]
	if r.URL.Path != "/docklet-homelab" || r.Header.Get("Priority") != "5" || r.Header.Get("Click") != "https://docklet.example/containers/worker/logs?host=local" ||
		r.Header.Get("Authorization") != "Bearer tk" || bodies[0] != m.Body || !strings.Contains(r.Header.Get("Title"), "crash-looping") {
		t.Fatalf("ntfy: %v %q", r.Header, bodies[0])
	}

	if err := SendChannel(ctx, Channel{Kind: Discord, Secret: srv.URL + "/api/webhooks/1/x"}, m, abs); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Embeds []struct {
			Title string
			Color int
			URL   string
		}
	}
	_ = json.Unmarshal([]byte(bodies[1]), &d)
	if d.Embeds[0].Title != m.Title || d.Embeds[0].Color != 0xF0616D || d.Embeds[0].URL == "" {
		t.Fatalf("discord: %s", bodies[1])
	}

	if err := SendChannel(ctx, Channel{Kind: Webhook, Settings: map[string]string{"url": srv.URL + "/hook", "header": "X-Token"}, Secret: "s3"}, m, nil); err != nil {
		t.Fatal(err)
	}
	if got[2].Header.Get("X-Token") != "s3" || !strings.Contains(bodies[2], `"priority":"critical"`) || !strings.Contains(bodies[2], `"path":"/containers/worker/logs?host=local"`) {
		t.Fatalf("webhook: %v %s", got[2].Header, bodies[2])
	}
}

func TestCheckChannel(t *testing.T) {
	bad := []Channel{
		{Kind: Ntfy, Settings: map[string]string{"url": "ntfy.sh/x"}},
		{Kind: Discord, Secret: "https://example.com/hook"},
		{Kind: Email, Settings: map[string]string{"host": "smtp.example.com", "port": "x", "from": "a@b.c", "to": "d@e.f"}},
		{Kind: Email, Settings: map[string]string{"host": "smtp.example.com", "port": "587", "from": "a@b.c", "to": "nope"}},
	}
	for _, ch := range bad {
		if CheckChannel(ch) == nil {
			t.Errorf("%+v should be refused", ch)
		}
	}
	ok := Channel{Kind: Email, Settings: map[string]string{"host": "smtp.example.com", "port": "587", "from": "Docklet <a@b.c>", "to": "d@e.f, g@h.i"}}
	if err := CheckChannel(ok); err != nil {
		t.Error(err)
	}
	if Summary(Channel{Kind: Ntfy, Settings: map[string]string{"url": "https://ntfy.sh/docklet-homelab-7f3a"}}) != "ntfy.sh/docklet-homelab-7f3a" {
		t.Error("summary")
	}
}
