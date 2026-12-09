package server

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/jobs"
)

func (b *browser) jobs(t *testing.T) []jobs.Job {
	t.Helper()
	res := b.raw("GET", "/api/jobs", "")
	defer res.Body.Close()
	var list []jobs.Job
	json.NewDecoder(res.Body).Decode(&list)
	return list
}

func waitJob(t *testing.T, b *browser, id string) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, j := range b.jobs(t) {
			if j.ID == id && j.State != jobs.Running {
				return j
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s didn't finish", id)
	return jobs.Job{}
}

func TestPruneRunsAsAJobAndRecalculates(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	// Disk usage is a quiet job too; the result is then read through the agent route.
	res := b.raw("POST", "/api/hosts/local/diskusage", "")
	var du jobs.Job
	json.NewDecoder(res.Body).Decode(&du)
	res.Body.Close()
	if res.StatusCode != 202 || !du.Quiet || du.Kind != "diskusage" {
		t.Fatalf("diskusage job: %d %+v", res.StatusCode, du)
	}
	waitJob(t, b, du.ID)
	res = b.raw("GET", "/api/hosts/local/diskusage", "")
	var u agent.DiskUsage
	json.NewDecoder(res.Body).Decode(&u)
	res.Body.Close()
	if u.At == 0 || u.Stopped.Count != 1 {
		t.Fatalf("disk usage after the job: %+v", u)
	}

	if r := b.do("POST", "/api/hosts/local/prune", map[string]any{}); r.status != 400 {
		t.Fatalf("empty prune: %d", r.status)
	}
	res = b.raw("POST", "/api/hosts/local/prune", `{"dangling":true,"buildCache":true,"containers":["`+u.Stopped.Items[0].ID+`"]}`)
	var j jobs.Job
	json.NewDecoder(res.Body).Decode(&j)
	res.Body.Close()
	if res.StatusCode != 202 || j.State != jobs.Running || j.Kind != "prune" || j.Quiet {
		t.Fatalf("prune job: %d %+v", res.StatusCode, j)
	}
	done := waitJob(t, b, j.ID)
	if done.State != jobs.Done || done.Message != "Freed 2.9 GB" || done.Detail != "Dangling images, build cache and 1 stopped container." {
		t.Fatalf("finished: %+v", done)
	}
	// The result has a line per step, for the review dialog's done view.
	var r PruneResult
	raw, _ := json.Marshal(done.Result)
	json.Unmarshal(raw, &r)
	if len(r.Steps) != 3 || r.Steps[1].Key != "buildCache" || r.Steps[1].Label != "Build cache" || r.Steps[2].Removed != 1 || r.Freed == 0 {
		t.Fatalf("result: %s", raw)
	}
	// A recalculation follows, so the dashboard shows fresh figures.
	var recalc *jobs.Job
	for _, x := range b.jobs(t) {
		if x.Kind == "diskusage" && x.ID != du.ID {
			recalc = &x
		}
	}
	if recalc == nil {
		t.Fatal("no recalculation after the prune")
	}
	waitJob(t, b, recalc.ID)
	entries := activity.Open(h.dir).Recent(5, func(e activity.Entry) bool { return e.Action == "Pruned unused data" })
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Detail, "Freed 2.9 GB.") {
		t.Fatalf("activity log: %+v", entries)
	}
}

func TestPruningOnlyNetworksSaysWhatWentNotZeroBytes(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	res := b.raw("POST", "/api/hosts/local/diskusage", "")
	var du jobs.Job
	json.NewDecoder(res.Body).Decode(&du)
	res.Body.Close()
	waitJob(t, b, du.ID)
	res = b.raw("GET", "/api/hosts/local/diskusage", "")
	var u agent.DiskUsage
	json.NewDecoder(res.Body).Decode(&u)
	res.Body.Close()
	res = b.raw("POST", "/api/hosts/local/prune", `{"networks":["`+u.Networks.Items[0].ID+`"]}`)
	var j jobs.Job
	json.NewDecoder(res.Body).Decode(&j)
	res.Body.Close()
	done := waitJob(t, b, j.ID)
	if done.State != jobs.Done || done.Message != "Pruned" || done.Detail != "1 network." {
		t.Fatalf("finished: %+v", done)
	}
	entries := activity.Open(h.dir).Recent(5, func(e activity.Entry) bool { return e.Action == "Pruned unused data" })
	if len(entries) != 1 || entries[0].Detail != "1 network." {
		t.Fatalf("activity log: %+v", entries)
	}
}

func TestJobsTopicPublishesProgress(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	msgs, stream, cancel := b.sse(t)
	defer cancel()
	if r := b.do("POST", "/api/stream/subscriptions", map[string]any{"stream": stream, "add": []string{"jobs"}}); r.status != 204 {
		t.Fatalf("subscribe: %d", r.status)
	}
	res := b.raw("POST", "/api/hosts/local/prune", `{"buildCache":true}`)
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	waitMsg(t, msgs, func(m sseMsg) bool {
		j, _ := m.data["data"].(map[string]any)
		return m.data["topic"] == "jobs" && m.data["type"] == "job" && j["kind"] == "prune" && j["state"] == jobs.Done
	})
}
