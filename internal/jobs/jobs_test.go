package jobs

import (
	"context"
	"errors"
	"strconv"
	"strings"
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

func TestCancelStopsACancellableJob(t *testing.T) {
	r := &recorder{}
	m := New(context.Background(), Options{Publish: r.publish, Finished: r.finish})
	progressed := make(chan struct{})
	var report Progress
	j := m.Start(Job{Kind: "pull", Cancellable: true}, func(ctx context.Context, p Progress) (Outcome, error) {
		report = p
		close(progressed)
		<-ctx.Done()
		return Outcome{}, ctx.Err()
	})
	<-progressed
	got, err := m.Cancel(j.ID)
	if err != nil || got.Step != "Cancelling…" || got.State != Running {
		t.Fatalf("cancel: %+v %v", got, err)
	}
	report(func(j *Job) { j.Step = "12 MB of 40 MB" }) // a late progress line doesn't hide it
	m.Wait()
	end := m.List()[0]
	if end.State != Cancelled || end.Error != "" || end.Step != "" {
		t.Fatalf("ended: %+v", end)
	}
	if len(r.done) != 1 || r.done[0].State != Cancelled {
		t.Fatalf("finished: %+v", r.done)
	}
	for _, s := range r.seen {
		if s.State == Running && s.Step == "12 MB of 40 MB" {
			t.Fatal("progress after Cancel replaced Cancelling…")
		}
	}
	if _, err := m.Cancel(j.ID); !errors.Is(err, ErrFinished) {
		t.Fatalf("cancelling a finished job: %v", err)
	}
	if _, err := m.Cancel("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown job: %v", err)
	}
}

func TestCancelRefusesOtherJobs(t *testing.T) {
	m := New(context.Background(), Options{})
	release := make(chan struct{})
	j := m.Start(Job{Kind: "prune"}, func(ctx context.Context, p Progress) (Outcome, error) {
		<-release
		return Outcome{}, nil
	})
	if _, err := m.Cancel(j.ID); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("got %v", err)
	}
	close(release)
	m.Wait()
}

func TestJobThatFinishesAsItIsCancelledIsDone(t *testing.T) {
	m := New(context.Background(), Options{})
	asked := make(chan struct{})
	j := m.Start(Job{Kind: "pull", Cancellable: true}, func(ctx context.Context, p Progress) (Outcome, error) {
		<-asked
		return Outcome{Message: "Pulled x"}, nil // it got there first
	})
	m.Cancel(j.ID)
	close(asked)
	m.Wait()
	if end := m.List()[0]; end.State != Done || end.Message != "Pulled x" {
		t.Fatalf("got %+v", end)
	}
}

func TestOutputIsKeptNumberedAndPublished(t *testing.T) {
	var mu sync.Mutex
	var published []Line
	m := New(context.Background(), Options{Line: func(id string, l Line) { mu.Lock(); published = append(published, l); mu.Unlock() }})
	var late Output
	j := m.StartWithOutput(Job{Kind: "deploy"}, func(ctx context.Context, _ Progress, out Output) (Outcome, error) {
		out("cmd", "$ docker run x")
		for i := range 2*KeepLines + 10 {
			out("out", "line "+strconv.Itoa(i))
		}
		late = out
		return Outcome{}, nil
	})
	m.Wait()
	late("err", "after the end") // dropped: the job has finished

	got, lines, ok := m.Get(j.ID)
	if !ok || got.State != Done {
		t.Fatalf("Get: %+v %v", got, ok)
	}
	total := 2*KeepLines + 11
	if len(lines) != KeepLines || lines[0].N != total-KeepLines || lines[KeepLines-1] != (Line{N: total - 1, Stream: "out", Text: "line 2009"}) {
		t.Fatalf("kept %d lines, first %+v last %+v", len(lines), lines[0], lines[len(lines)-1])
	}
	if len(published) != total || published[0] != (Line{N: 0, Stream: "cmd", Text: "$ docker run x"}) {
		t.Fatalf("published %d lines, first %+v", len(published), published[0])
	}
	if _, lines, _ := m.Get(m.Start(Job{}, func(context.Context, Progress) (Outcome, error) { return Outcome{}, nil }).ID); lines == nil || len(lines) != 0 {
		t.Errorf("a job without output: %v", lines)
	}
	if _, _, ok := m.Get("nope"); ok {
		t.Error("Get found an unknown job")
	}
}

func TestOutputGoesWithItsJob(t *testing.T) {
	m := New(context.Background(), Options{})
	now := time.Now()
	m.now = func() time.Time { return now }
	j := m.StartWithOutput(Job{Kind: "deploy"}, func(_ context.Context, _ Progress, out Output) (Outcome, error) {
		out("out", "x")
		return Outcome{}, nil
	})
	m.Wait()
	now = now.Add(2 * time.Hour)
	m.List()
	if _, _, ok := m.Get(j.ID); ok || len(m.out) != 0 {
		t.Fatalf("an hour later the job and its output stay: %d outputs", len(m.out))
	}
}

// Finished runs before anyone can see the job end, so whoever sees it end can
// find its activity entry.
func TestFinishedRunsBeforeTheJobShowsAsEnded(t *testing.T) {
	var m *Manager
	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	m = New(context.Background(), Options{
		Publish: func(j Job) { note("published " + j.State) },
		Finished: func(j Job) {
			got, _, _ := m.Get(j.ID)
			note("finished while " + got.State)
		},
	})
	m.Start(Job{Kind: "x"}, func(context.Context, Progress) (Outcome, error) { return Outcome{}, nil })
	m.Wait()
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(order, ", "); got != "published running, finished while running, published done" {
		t.Fatal(got)
	}
}
