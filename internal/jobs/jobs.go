// Package jobs runs long operations (prune, disk usage, pulls; later deploys, archive
// work) in the panel, apart from the request that started them, so they keep going
// when the page that started them closes. Every change is published to the "jobs"
// topic of the live stream; the browser shows running jobs as notifications.
//
// Jobs live in memory. Finished ones are kept for an hour (at most 50).
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

// States of a job.
const (
	Running   = "running"
	Done      = "done"
	Failed    = "failed"
	Cancelled = "cancelled"
)

// Errors from Cancel.
var (
	ErrNotFound       = errors.New("there's no such job")
	ErrNotCancellable = errors.New("this job can't be cancelled")
	ErrFinished       = errors.New("the job has already finished")
)

// Job is one operation and its progress.
type Job struct {
	ID    string `json:"id"`
	Host  string `json:"host"`
	Kind  string `json:"kind"`  // prune, diskusage, pull
	Title string `json:"title"` // "Pruning unused data"
	Quiet bool   `json:"quiet"` // no notification (the page that cares shows it)
	// Cancellable jobs stop when Cancel is called: their context ends.
	Cancellable bool    `json:"cancellable,omitempty"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"` // 0–1; negative while unknown
	Step        string  `json:"step,omitempty"`
	Message     string  `json:"message,omitempty"` // the outcome, e.g. "Freed 2.9 GB"
	Detail      string  `json:"detail,omitempty"`
	Error       string  `json:"error,omitempty"`
	Started     int64   `json:"started"` // unix ms
	Finished    int64   `json:"finished,omitempty"`
	Result      any     `json:"result,omitempty"` // kind-specific; a pull updates it while running
}

// Outcome is what a finished run reports.
type Outcome struct {
	Message, Detail string
	Result          any
}

// Progress changes a running job; the change is published.
type Progress func(change func(*Job))

// RunFunc does a job's work.
type RunFunc func(ctx context.Context, progress Progress) (Outcome, error)

const (
	keepFor  = time.Hour
	keepMost = 50
)

// Manager holds the jobs.
type Manager struct {
	ctx      context.Context
	publish  func(Job)
	finished func(Job)
	now      func() time.Time

	mu    sync.Mutex
	jobs  []*Job
	stops map[string]*stop // running jobs
	wg    sync.WaitGroup
}

// stop cancels a running job and remembers that someone asked.
type stop struct {
	cancel context.CancelFunc
	asked  bool
}

// Options configures a Manager.
type Options struct {
	// Publish sends a job's new state to the browsers watching (the "jobs" topic).
	Publish func(Job)
	// Finished is called once when a job ends, e.g. to write the activity log.
	Finished func(Job)
}

// New returns a manager whose jobs stop when ctx ends.
func New(ctx context.Context, o Options) *Manager {
	m := &Manager{ctx: ctx, publish: o.Publish, finished: o.Finished, now: time.Now, stops: map[string]*stop{}}
	if m.publish == nil {
		m.publish = func(Job) {}
	}
	if m.finished == nil {
		m.finished = func(Job) {}
	}
	return m
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Start runs a job in the background and returns it as it starts.
func (m *Manager) Start(j Job, run RunFunc) Job {
	j.ID, j.State, j.Started, j.Progress = newID(), Running, m.now().UnixMilli(), -1
	ctx, cancel := context.WithCancel(m.ctx)
	st := &stop{cancel: cancel}
	m.mu.Lock()
	m.trim()
	job := &j
	m.jobs = append(m.jobs, job)
	m.stops[j.ID] = st
	snap := *job
	m.mu.Unlock()
	m.publish(snap)

	progress := func(change func(*Job)) {
		m.mu.Lock()
		if job.State != Running {
			m.mu.Unlock()
			return
		}
		change(job)
		job.State = Running
		if st.asked {
			job.Step = "Cancelling…"
		}
		snap := *job
		m.mu.Unlock()
		m.publish(snap)
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		out, err := run(ctx, progress)
		cancel()
		m.mu.Lock()
		delete(m.stops, job.ID)
		job.Finished = m.now().UnixMilli()
		switch {
		case err != nil && st.asked:
			// Whatever the run says about it, it ended because it was cancelled.
			job.State, job.Step = Cancelled, ""
		case err != nil:
			job.State, job.Error = Failed, err.Error()
		default:
			job.State, job.Progress, job.Message, job.Detail, job.Result = Done, 1, out.Message, out.Detail, out.Result
		}
		snap := *job
		m.mu.Unlock()
		m.publish(snap)
		m.finished(snap)
	}()
	return snap
}

// Cancel asks a running cancellable job to stop. It ends soon after as Cancelled,
// or as Done if it finished first.
func (m *Manager) Cancel(id string) (Job, error) {
	m.mu.Lock()
	var job *Job
	for _, j := range m.jobs {
		if j.ID == id {
			job = j
		}
	}
	if job == nil {
		m.mu.Unlock()
		return Job{}, ErrNotFound
	}
	snap := *job
	switch {
	case !job.Cancellable:
		m.mu.Unlock()
		return snap, ErrNotCancellable
	case job.State != Running:
		m.mu.Unlock()
		return snap, ErrFinished
	}
	st := m.stops[id]
	first := !st.asked
	st.asked = true
	job.Step = "Cancelling…"
	snap = *job
	m.mu.Unlock()
	if first {
		m.publish(snap)
		st.cancel()
	}
	return snap, nil
}

// Wait blocks until every started job has finished (for shutdown and tests).
func (m *Manager) Wait() { m.wg.Wait() }

// trim drops old finished jobs. Call with mu held.
func (m *Manager) trim() {
	cut := m.now().Add(-keepFor).UnixMilli()
	kept := m.jobs[:0]
	for _, j := range m.jobs {
		if j.State == Running || j.Finished >= cut {
			kept = append(kept, j)
		}
	}
	m.jobs = kept
	// Over the cap: drop the oldest finished jobs; running ones always stay.
	extra := len(m.jobs) - keepMost
	if extra <= 0 {
		return
	}
	kept = m.jobs[:0]
	for _, j := range m.jobs {
		if extra > 0 && j.State != Running {
			extra--
			continue
		}
		kept = append(kept, j)
	}
	m.jobs = kept
}

// List returns the jobs, newest first.
func (m *Manager) List() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.trim()
	out := make([]Job, 0, len(m.jobs))
	for i := len(m.jobs) - 1; i >= 0; i-- {
		out = append(out, *m.jobs[i])
	}
	return out
}

// Running returns the running job of a kind on a host, if there is one.
func (m *Manager) Running(host, kind string) (Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.Host == host && j.Kind == kind && j.State == Running {
			return *j, true
		}
	}
	return Job{}, false
}
