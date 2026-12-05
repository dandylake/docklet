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
	"slices"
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
	// IP is the address of the person who started the job, for the activity log.
	IP string `json:"-"`
}

// Line is one line of a job's output (deploys): N counts from 0 for the job's first
// line, so a reader that missed some knows how many.
type Line struct {
	N      int    `json:"n"`
	Stream string `json:"s"` // "out", "err", or "cmd" for the command line itself
	Text   string `json:"t"`
}

// KeepLines is how many of a job's latest output lines are kept.
const KeepLines = 1000

// Output adds a line to a running job's output; the line is published.
type Output func(stream, text string)

// OutputFunc does a job's work, writing its output as it goes.
type OutputFunc func(ctx context.Context, progress Progress, out Output) (Outcome, error)

// output is a job's kept lines.
type output struct {
	lines []Line
	next  int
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
	line     func(id string, l Line)
	now      func() time.Time

	mu    sync.Mutex
	jobs  []*Job
	stops map[string]*stop   // running jobs
	out   map[string]*output // jobs that wrote output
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
	// Line sends a line of a job's output to the browsers watching (the "job/{id}" topic).
	Line func(id string, l Line)
}

// New returns a manager whose jobs stop when ctx ends.
func New(ctx context.Context, o Options) *Manager {
	m := &Manager{ctx: ctx, publish: o.Publish, finished: o.Finished, line: o.Line, now: time.Now,
		stops: map[string]*stop{}, out: map[string]*output{}}
	if m.publish == nil {
		m.publish = func(Job) {}
	}
	if m.finished == nil {
		m.finished = func(Job) {}
	}
	if m.line == nil {
		m.line = func(string, Line) {}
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
	return m.StartWithOutput(j, func(ctx context.Context, p Progress, _ Output) (Outcome, error) { return run(ctx, p) })
}

// StartWithOutput is Start for a job that writes output, kept with the job (see
// Get) and published line by line.
func (m *Manager) StartWithOutput(j Job, run OutputFunc) Job {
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
	write := func(stream, text string) {
		m.mu.Lock()
		if job.State != Running {
			m.mu.Unlock()
			return
		}
		o := m.out[job.ID]
		if o == nil {
			o = &output{}
			m.out[job.ID] = o
		}
		l := Line{N: o.next, Stream: stream, Text: text}
		o.next++
		o.lines = append(o.lines, l)
		if len(o.lines) >= 2*KeepLines { // trimmed now and then, not on every line
			o.lines = append([]Line(nil), o.lines[len(o.lines)-KeepLines:]...)
		}
		m.mu.Unlock()
		m.line(job.ID, l)
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		out, err := run(ctx, progress, write)
		cancel()
		m.mu.Lock()
		end := *job
		end.Finished = m.now().UnixMilli()
		switch {
		case err != nil && st.asked:
			// Whatever the run says about it, it ended because it was cancelled.
			end.State, end.Step = Cancelled, ""
		case err != nil:
			end.State, end.Error = Failed, err.Error()
		default:
			end.State, end.Progress, end.Message, end.Detail, end.Result = Done, 1, out.Message, out.Detail, out.Result
		}
		m.mu.Unlock()
		// The log first: whoever sees the job end can find its entry.
		m.finished(end)
		m.mu.Lock()
		delete(m.stops, job.ID)
		*job = end
		m.mu.Unlock()
		m.publish(end)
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
	m.dropOutput()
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
	m.dropOutput()
}

// dropOutput forgets the output of jobs no longer kept. Call with mu held.
func (m *Manager) dropOutput() {
	for id := range m.out {
		if !slices.ContainsFunc(m.jobs, func(j *Job) bool { return j.ID == id }) {
			delete(m.out, id)
		}
	}
}

// Get returns a job and its latest output lines (at most KeepLines).
func (m *Manager) Get(id string) (Job, []Line, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID != id {
			continue
		}
		lines := []Line{}
		if o := m.out[id]; o != nil {
			lines = append(lines, o.lines[max(0, len(o.lines)-KeepLines):]...)
		}
		return *j, lines, true
	}
	return Job{}, nil, false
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
