package jobs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type recorder struct {
	mu   sync.Mutex
	seen []Job
	done []Job
}

func (r *recorder) publish(j Job) { r.mu.Lock(); r.seen = append(r.seen, j); r.mu.Unlock() }
func (r *recorder) finish(j Job)  { r.mu.Lock(); r.done = append(r.done, j); r.mu.Unlock() }

func TestJobRunsAndPublishesEveryChange(t *testing.T) {
	r := &recorder{}
	m := New(context.Background(), Options{Publish: r.publish, Finished: r.finish})
	release := make(chan struct{})
	j := m.Start(Job{Host: "local", Kind: "prune", Title: "Pruning"}, func(ctx context.Context, p Progress) (Outcome, error) {
		p(func(j *Job) { j.Progress, j.Step = 0.5, "Build cache" })
		<-release
		return Outcome{Message: "Freed 2 GB", Result: 7}, nil
	})
	if j.State != Running || j.ID == "" || j.Progress >= 0 {
		t.Fatalf("started: %+v", j)
	}
	if got, ok := m.Running("local", "prune"); !ok || got.ID != j.ID {
		t.Fatal("Running should find it")
	}
	close(release)
	m.Wait()
	if _, ok := m.Running("local", "prune"); ok {
		t.Fatal("finished jobs aren't running")
	}
	if len(r.seen) != 3 || r.seen[1].Step != "Build cache" || r.seen[1].Progress != 0.5 {
		t.Fatalf("published: %+v", r.seen)
	}
	last := r.seen[2]
	if last.State != Done || last.Message != "Freed 2 GB" || last.Result != 7 || last.Progress != 1 || last.Finished == 0 {
		t.Fatalf("final: %+v", last)
	}
	if len(r.done) != 1 || r.done[0].ID != j.ID {
		t.Fatal("Finished is called once")
	}
	if l := m.List(); len(l) != 1 || l[0].State != Done {
		t.Fatalf("list: %+v", l)
	}
}

func TestFailedJobKeepsItsError(t *testing.T) {
	m := New(context.Background(), Options{})
	m.Start(Job{Kind: "x"}, func(context.Context, Progress) (Outcome, error) { return Outcome{}, errors.New("docker went away") })
	m.Wait()
	if j := m.List()[0]; j.State != Failed || j.Error != "docker went away" {
		t.Fatalf("got %+v", j)
	}
}

func TestJobsOutliveTheirStarterButNotTheManager(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := New(ctx, Options{})
	m.Start(Job{Kind: "slow"}, func(ctx context.Context, _ Progress) (Outcome, error) {
		<-ctx.Done()
		return Outcome{}, ctx.Err()
	})
	cancel()
	m.Wait()
	if m.List()[0].State != Failed {
		t.Fatal("shutting down stops jobs")
	}
}

func TestOldJobsAreDropped(t *testing.T) {
	m := New(context.Background(), Options{})
	clock := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }
	for i := 0; i < keepMost+10; i++ {
		m.Start(Job{Kind: "x"}, func(context.Context, Progress) (Outcome, error) { return Outcome{}, nil })
		m.Wait()
	}
	if n := len(m.List()); n != keepMost {
		t.Fatalf("kept %d, want %d", n, keepMost)
	}
	clock = clock.Add(2 * time.Hour)
	if n := len(m.List()); n != 0 {
		t.Fatalf("an hour later kept %d, want 0", n)
	}
}
