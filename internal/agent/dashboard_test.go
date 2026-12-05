package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"docklet/internal/docker"
	"docklet/internal/docker/fakedocker"
)

func fakeAgent(t *testing.T) (*Agent, *fakedocker.Engine) {
	t.Helper()
	eng := fakedocker.New()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	go eng.Serve(sock)
	dc, _ := docker.New("unix://" + sock)
	for i := 0; dc.Ping(context.Background()) != nil; i++ {
		if i > 100 {
			t.Fatal("fake engine didn't start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return New(dc, slog.New(slog.NewTextHandler(io.Discard, nil))), eng
}

func call(t *testing.T, a *Agent, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func names(items []DUItem) string {
	var out []string
	for _, it := range items {
		out = append(out, it.Name)
	}
	return strings.Join(out, ",")
}

func TestDiskUsageIsOnlyCalculatedWhenAsked(t *testing.T) {
	a, _ := fakeAgent(t)
	var u DiskUsage
	w := call(t, a, "GET", "/diskusage", "")
	json.Unmarshal(w.Body.Bytes(), &u)
	if w.Code != 200 || u.At != 0 {
		t.Fatalf("GET before any calculation: %d %+v", w.Code, u)
	}
	w = call(t, a, "POST", "/diskusage", "")
	json.Unmarshal(w.Body.Bytes(), &u)
	if w.Code != 200 || u.At == 0 {
		t.Fatalf("POST: %d %s", w.Code, w.Body)
	}
	const mb = 1 << 20
	if u.Dangling.Count != 4 || u.Dangling.Size != (412+288+196+104)*mb {
		t.Errorf("dangling: %+v", u.Dangling)
	}
	if u.Images.Count != u.Dangling.Count+u.Tagged.Count || u.Images.Size != u.Dangling.Size+u.Tagged.Size {
		t.Errorf("images total %+v should add up dangling %+v and tagged %+v", u.Images, u.Dangling, u.Tagged)
	}
	if u.BuildCache.Size != 1946*mb {
		t.Errorf("build cache: %+v", u.BuildCache)
	}
	if names(u.Stopped.Items) != "backup-job" || u.Stopped.Size != 12*mb {
		t.Errorf("stopped should be the clean exit only (crashes stay for Needs attention): %+v", u.Stopped)
	}
	if names(u.Networks.Items) != "old_test" {
		t.Errorf("networks: %+v", u.Networks)
	}
	if u.Volumes.Count != 2 || u.Volumes.Items[0].Name != "old_cache" || !u.Volumes.Items[1].Anonymous {
		t.Errorf("volumes: %+v", u.Volumes)
	}
	// GET now returns the kept calculation.
	var again DiskUsage
	json.Unmarshal(call(t, a, "GET", "/diskusage", "").Body.Bytes(), &again)
	if again.At != u.At {
		t.Fatal("GET should return the kept calculation")
	}
}

func TestImagesReclaimableFollowsDocker(t *testing.T) {
	var df systemDF
	if got := imagesReclaimable(df, 0, 300); got != 300 {
		t.Errorf("no engine figures: %d, want the images' own sizes", got)
	}
	df.LayersSize = 1000
	if got := imagesReclaimable(df, 400, 300); got != 600 {
		t.Errorf("before Docker 29: %d, want layers minus what's in use", got)
	}
	// Docker 29 with the containerd store: LayersSize is far above what pruning frees.
	if err := json.Unmarshal([]byte(`{"LayersSize":21165966178,"ImageUsage":{"ActiveCount":5,"Reclaimable":2798492279,"TotalCount":17}}`), &df); err != nil {
		t.Fatal(err)
	}
	if got := imagesReclaimable(df, 390_000_000, 2_798_400_000); got != 2798492279 {
		t.Errorf("Docker 29: %d, want ImageUsage.Reclaimable", got)
	}
}

func readSteps(t *testing.T, body io.Reader) []PruneStep {
	t.Helper()
	var out []PruneStep
	sc := bufio.NewScanner(body)
	for sc.Scan() {
		var s PruneStep
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		if s.T != "" {
			out = append(out, s)
		}
	}
	return out
}

func TestPruneRemovesWhatWasListedAndReportsProgress(t *testing.T) {
	a, _ := fakeAgent(t)
	u, err := a.DiskUsage(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(PruneRequest{Dangling: true, BuildCache: true, Containers: []string{u.Stopped.Items[0].ID},
		Networks: []string{u.Networks.Items[0].ID}, Volumes: []string{"old_cache", "pg_data"}})
	w := call(t, a, "POST", "/prune", string(req))
	steps := readSteps(t, w.Body)
	var kinds []string
	for _, s := range steps {
		kinds = append(kinds, s.T+":"+s.Key)
	}
	want := "step:dangling,done:dangling,step:buildCache,done:buildCache,step:stopped,done:stopped,step:networks,done:networks,step:volumes,done:volumes,end:"
	if strings.Join(kinds, ",") != want {
		t.Fatalf("steps:\n%s\nwant\n%s", strings.Join(kinds, ","), want)
	}
	end := steps[len(steps)-1]
	const mb = 1 << 20
	wantFreed := int64((412+288+196+104)+1946+12+640) * mb
	if end.Freed != wantFreed || end.Removed != 4+1+1+1+1 {
		t.Errorf("end: freed %d removed %d, want %d and 8", end.Freed, end.Removed, wantFreed)
	}
	if len(end.Failed) != 1 || end.Failed[0].Name != "pg_data" {
		t.Errorf("pg_data is in use and must be refused: %+v", end.Failed)
	}
	after, _ := a.DiskUsage(context.Background(), false)
	if !after.Stale {
		t.Error("the kept calculation should be marked stale after a prune")
	}
	fresh, _ := a.DiskUsage(context.Background(), true)
	if fresh.Dangling.Count != 0 || fresh.BuildCache.Size != 0 || fresh.Stopped.Count != 0 || fresh.Networks.Count != 0 || fresh.Volumes.Count != 1 {
		t.Errorf("after the prune: %+v", fresh)
	}
}

func TestPruneLeavesContainersThatStartedAgain(t *testing.T) {
	a, _ := fakeAgent(t)
	u, _ := a.DiskUsage(context.Background(), true)
	id := u.Stopped.Items[0].ID
	if w := call(t, a, "POST", "/docker/containers/"+id+"/start", ""); w.Code >= 300 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	req, _ := json.Marshal(PruneRequest{Containers: []string{id}})
	steps := readSteps(t, call(t, a, "POST", "/prune", string(req)).Body)
	end := steps[len(steps)-1]
	if end.Removed != 0 || len(end.Failed) != 1 || !strings.Contains(end.Failed[0].Message, "isn't stopped") {
		t.Fatalf("a container that started again must be left alone: %+v", end)
	}
}

func TestPruneTaggedImagesSkipsImagesInUse(t *testing.T) {
	a, _ := fakeAgent(t)
	u, _ := a.DiskUsage(context.Background(), true)
	var ids []string
	for _, it := range u.Tagged.Items {
		ids = append(ids, it.ID)
	}
	ids = append(ids, "sha256:a91f3c02be4d") // nextcloud:29-apache, used by a container
	req, _ := json.Marshal(PruneRequest{Tagged: ids})
	steps := readSteps(t, call(t, a, "POST", "/prune", string(req)).Body)
	end := steps[len(steps)-1]
	if end.Removed != len(u.Tagged.Items) || len(end.Failed) != 1 || !strings.Contains(end.Failed[0].Message, "uses it") {
		t.Fatalf("got %+v", end)
	}
}

func TestPruneNeedsSomething(t *testing.T) {
	a, _ := fakeAgent(t)
	if w := call(t, a, "POST", "/prune", "{}"); w.Code != http.StatusBadRequest {
		t.Fatalf("empty prune: %d", w.Code)
	}
}

func TestAttentionAndEventsFromTheEngine(t *testing.T) {
	a, _ := fakeAgent(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.runEvents(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for len(a.events.Recent(50)) < 9 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	var whats []string
	for _, r := range a.events.Recent(50) {
		whats = append(whats, r.Object+" "+r.What)
	}
	want := "nextcloud unhealthy,worker restarted ×4,imgproxy OOM killed,postgres:16 image pulled,backup-job exited 0,backup-job started,app_data volume created,old-builder removed,grafana healthy"
	if strings.Join(whats, ",") != want {
		t.Fatalf("events replayed from the engine:\n%s\nwant\n%s", strings.Join(whats, ","), want)
	}

	var list []Issue
	w := call(t, a, "GET", "/attention", "")
	json.Unmarshal(w.Body.Bytes(), &list)
	var got []string
	for _, is := range list {
		got = append(got, is.Name+":"+is.Problem+":"+is.Action)
	}
	if strings.Join(got, ",") != "worker:Crash loop:stop,imgproxy:Out of memory:restart,nextcloud:Unhealthy:restart" {
		t.Fatalf("attention: %v", got)
	}
	since := time.UnixMilli(list[0].Since)
	if d := time.Since(since); d < 9*time.Minute || d > 11*time.Minute {
		t.Errorf("the crash loop started at the first restart, about 10 min ago; got %v", d)
	}
	if list[1].Detail != "Killed at its 512 MB limit (exit 137)" || list[2].Detail != "Health check failed 3 times in a row" {
		t.Errorf("details: %q / %q", list[1].Detail, list[2].Detail)
	}
}
