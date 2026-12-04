package server

import (
	"encoding/json"
	"strings"
	"testing"

	"docklet/internal/activity"
	"docklet/internal/jobs"
)

func TestPullStateTracksLayers(t *testing.T) {
	var s PullState
	line := func(j string) error {
		var m pullMsg
		if err := json.Unmarshal([]byte(j), &m); err != nil {
			t.Fatal(err)
		}
		return s.apply(m)
	}
	line(`{"status":"Pulling from library/x","id":"1"}`)
	line(`{"status":"Pulling fs layer","id":"aaaaaaaaaaaa"}`)
	line(`{"status":"Already exists","id":"bbbbbbbbbbbb"}`)
	line(`{"status":"Downloading","id":"aaaaaaaaaaaa","progressDetail":{"current":50,"total":200}}`)
	if len(s.Layers) != 2 || s.Status != "Pulling from library/x" {
		t.Fatalf("state: %+v", s)
	}
	if have, total := s.totals(); have != 50 || total != 200 {
		t.Fatalf("totals %d of %d", have, total)
	}
	line(`{"status":"Pull complete","id":"aaaaaaaaaaaa"}`)
	if have, total := s.totals(); have != 200 || total != 200 {
		t.Fatalf("totals after completion %d of %d", have, total)
	}
	line(`{"status":"Status: Image is up to date for x:1"}`)
	if !s.UpToDate || s.Status != "Image is up to date for x:1" {
		t.Fatalf("up to date: %+v", s)
	}
	if err := line(`{"error":"manifest unknown","errorDetail":{"message":"manifest unknown"}}`); err == nil || err.Error() != "manifest unknown" {
		t.Fatalf("error line: %v", err)
	}
}

func TestRefName(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                     "nginx:latest",
		"nginx:1.27":                "nginx:1.27",
		"localhost:5000/app":        "localhost:5000/app:latest",
		"ghcr.io/o/app:2":           "ghcr.io/o/app:2",
		"app@sha256:abc":            "app@sha256:abc",
		" postgres:16 ":             "postgres:16",
		"registry:5000/team/app:v1": "registry:5000/team/app:v1",
	} {
		if got := refName(in); got != want {
			t.Errorf("refName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPullRunsAsAJob(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	if r := b.do("POST", "/api/hosts/local/pull", map[string]any{"refs": []string{" "}}); r.status != 400 {
		t.Fatalf("empty pull: %d", r.status)
	}
	if r := b.do("POST", "/api/hosts/local/pull", map[string]any{"refs": []string{"a b"}}); r.status != 400 {
		t.Fatalf("pull with a space: %d", r.status)
	}

	res := b.raw("POST", "/api/hosts/local/pull", `{"refs":["jellyfin/jellyfin:10.10"]}`)
	var j jobs.Job
	json.NewDecoder(res.Body).Decode(&j)
	res.Body.Close()
	if res.StatusCode != 202 || j.Kind != "pull" || j.Title != "Pulling jellyfin/jellyfin:10.10" || j.Quiet {
		t.Fatalf("pull job: %d %+v", res.StatusCode, j)
	}
	done := waitJob(t, b, j.ID)
	if done.State != jobs.Done || done.Message != "Pulled jellyfin/jellyfin:10.10" || done.Detail != "434 MB" {
		t.Fatalf("finished: %+v", done)
	}
	var st PullState
	raw, _ := json.Marshal(done.Result)
	json.Unmarshal(raw, &st)
	if len(st.Layers) != 5 || !st.Layers[0].Done || len(st.Updated) != 1 {
		t.Fatalf("result: %+v", st)
	}

	// Pulling it again finds it up to date; one that doesn't exist fails without
	// failing the rest.
	res = b.raw("POST", "/api/hosts/local/pull", `{"refs":["jellyfin/jellyfin:10.10","acme/doesnotexist"]}`)
	json.NewDecoder(res.Body).Decode(&j)
	res.Body.Close()
	if j.Title != "Pulling 2 images" {
		t.Fatalf("title: %q", j.Title)
	}
	done = waitJob(t, b, j.ID)
	if done.State != jobs.Done || done.Message != "Pulled 1 of 2 images" ||
		!strings.HasPrefix(done.Detail, "The others were up to date. Couldn't pull acme/doesnotexist:latest: pull access denied") {
		t.Fatalf("partial: %+v", done)
	}

	// A single failure fails the job with Docker's message.
	res = b.raw("POST", "/api/hosts/local/pull", `{"refs":["acme/doesnotexist:1"]}`)
	json.NewDecoder(res.Body).Decode(&j)
	res.Body.Close()
	done = waitJob(t, b, j.ID)
	if done.State != jobs.Failed || !strings.HasPrefix(done.Error, "pull access denied for acme/doesnotexist") {
		t.Fatalf("failed: %+v", done)
	}

	entries := activity.Open(h.dir).Recent(10, func(e activity.Entry) bool { return strings.HasPrefix(e.Action, "Pulled image") })
	if len(entries) != 3 || entries[len(entries)-1].Target != "jellyfin/jellyfin:10.10" || entries[len(entries)-1].Detail != "Pulled jellyfin/jellyfin:10.10. 434 MB" {
		for _, e := range entries {
			t.Logf("%+v", e)
		}
		t.Fatal("activity log")
	}
}
