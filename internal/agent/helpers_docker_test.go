package agent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"docklet/internal/docker"
)

// TestHelpersOnRealDocker browses a volume through a helper container, as Docklet
// does on Docker Desktop. Opt in with DOCKLET_TEST_DOCKER=1; uses alpine:3.22.
func TestHelpersOnRealDocker(t *testing.T) {
	if os.Getenv("DOCKLET_TEST_DOCKER") == "" {
		t.Skip("set DOCKLET_TEST_DOCKER=1 to run against the local Docker")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil || dc.Ping(context.Background()) != nil {
		t.Fatalf("docker: %v", err)
	}
	ctx := context.Background()
	const vol = "docklet-test-vol"
	del := func() {
		dc.Do(ctx, http.MethodDelete, "/containers/"+helperPrefix+vol, url.Values{"force": {"1"}}, nil, "")
		dc.Do(ctx, http.MethodDelete, "/volumes/"+vol, url.Values{"force": {"1"}}, nil, "")
	}
	del()
	t.Cleanup(del)
	if err := dc.JSON(ctx, http.MethodPost, "/volumes/create", nil, map[string]any{"Name": vol}, nil); err != nil {
		t.Fatal(err)
	}
	a := New(dc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.EnableFiles(FilesConfig{HelperImage: "alpine:3.22", VolumesDir: t.TempDir()})
	if w, m := req(t, a, "POST", "/fs/newfile?t=vol:"+vol+"&path=/hello.txt", ""); w.Code != 201 || m["uid"] != 0.0 {
		t.Fatalf("new file: %d %v", w.Code, m)
	}
	w, m := req(t, a, "GET", "/fs/list?t=vol:"+vol+"&path=/", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "hello.txt") || !strings.HasSuffix(m["real"].(string), "/volumes/"+vol+"/_data") {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if code, _, lines := runJob(t, a, "compress", `{"t":"vol:`+vol+`","dir":"/","names":["hello.txt"],"name":"h.zip","format":"zip"}`); code != 200 || end(t, lines).Output != "/h.zip" {
		t.Fatalf("compress in a volume: %d %+v", code, lines)
	}
	if w := get(t, a, "/volumes/"+vol+"/backup"); w.Code != 200 || tgzNames(t, w.Body.Bytes()) != "h.zip hello.txt" {
		t.Fatalf("backup through a helper: %d", w.Code)
	}
	ins, err := dc.Inspect(ctx, helperPrefix+vol)
	if err != nil || ins.Config.Labels[HelperLabel] != "true" {
		t.Fatalf("helper: %v %+v", err, ins.Config.Labels)
	}
	cs, _ := a.Containers(ctx)
	for _, c := range cs {
		if c.Name == helperPrefix+vol {
			t.Fatal("helper listed")
		}
	}
	a.fs.helpers.reap(ctx, true)
	if _, err := dc.Inspect(ctx, helperPrefix+vol); err == nil {
		t.Fatal("helper not removed")
	}
}
