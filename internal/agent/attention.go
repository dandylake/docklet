package agent

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"docklet/internal/docker"
	"docklet/internal/httpx"
)

// Issue is one row of the dashboard's Needs attention table.
type Issue struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Image    string `json:"image"`
	Kind     string `json:"kind"`    // crashloop, oom, dead, unhealthy, crashed
	Problem  string `json:"problem"` // the pill: "Crash loop", "Out of memory", ...
	Tone     string `json:"tone"`    // red or amber
	Detail   string `json:"detail"`  // plain language
	Restarts int    `json:"restarts"`
	Since    int64  `json:"since,omitempty"` // unix ms when the problem started, if known
	Action   string `json:"action"`          // stop, restart or remove
}

// severity orders the table: crash loops first, then OOM kills, then the rest.
var severity = map[string]int{"crashloop": 0, "oom": 1, "dead": 2, "unhealthy": 3, "crashed": 4}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() < 1971 {
		return time.Time{}
	}
	return t
}

// human says a duration the way the table does: "12 seconds", "about 2 minutes".
func human(d time.Duration) string {
	unit := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	switch {
	case d < time.Minute:
		return unit(max(1, int(d.Round(time.Second)/time.Second)), "second")
	case d < time.Hour:
		return unit(int((d+30*time.Second)/time.Minute), "minute")
	case d < 48*time.Hour:
		return unit(int((d+30*time.Minute)/time.Hour), "hour")
	}
	return unit(int((d+12*time.Hour)/(24*time.Hour)), "day")
}

func mb(n int64) string {
	if n >= 1<<30 {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/(1<<30)), ".0") + " GB"
	}
	return fmt.Sprintf("%d MB", (n+(1<<19))>>20)
}

// IssueFor describes a container that needs attention. since is when the event log saw
// the trouble start (0 if it didn't).
func IssueFor(c Container, ins docker.ContainerJSON, since int64) Issue {
	is := Issue{ID: c.ID, Name: c.Name, Image: c.Image, Kind: c.Kind, Restarts: ins.RestartCount, Tone: "red", Action: "restart"}
	st := ins.State
	started, finished := parseTime(st.StartedAt), parseTime(st.FinishedAt)
	ran := time.Duration(0)
	if !started.IsZero() && finished.After(started) {
		ran = finished.Sub(started)
	}
	ms := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.UnixMilli()
	}
	switch c.Kind {
	case "crashloop":
		is.Problem, is.Action = "Crash loop", "stop"
		switch {
		case st.OOMKilled:
			is.Detail = "Runs out of memory and restarts"
		case ran > 0 && ran < 10*time.Second:
			is.Detail = fmt.Sprintf("Exits with code %d a few seconds after start", st.ExitCode)
		case ran > 0:
			is.Detail = fmt.Sprintf("Exits with code %d about %s after start", st.ExitCode, human(ran))
		default:
			is.Detail = fmt.Sprintf("Exits with code %d and keeps restarting", st.ExitCode)
		}
		is.Since = since
		if is.Since == 0 {
			is.Since = ms(finished)
		}
	case "oom":
		is.Problem = "Out of memory"
		if lim := ins.HostConfig.Memory; lim > 0 {
			is.Detail = fmt.Sprintf("Killed at its %s limit (exit %d)", mb(lim), st.ExitCode)
		} else {
			is.Detail = fmt.Sprintf("The machine ran out of memory and killed it (exit %d)", st.ExitCode)
		}
		is.Since = ms(finished)
	case "dead":
		is.Problem, is.Action = "Dead", "remove"
		is.Detail = "Docker couldn't finish stopping or removing it"
		if st.Error != "" {
			is.Detail += ": " + st.Error
		}
		is.Since = ms(finished)
	case "unhealthy":
		is.Problem, is.Tone = "Unhealthy", "amber"
		n := 0
		if st.Health != nil {
			n = st.Health.FailingStreak
		}
		switch n {
		case 0:
			is.Detail = "Health check is failing"
		case 1:
			is.Detail = "Health check failed once"
		default:
			is.Detail = fmt.Sprintf("Health check failed %d times in a row", n)
		}
		is.Since = since
		if is.Since == 0 && st.Health != nil {
			is.Since = firstFailure(st.Health.Log)
		}
	case "crashed":
		is.Problem = fmt.Sprintf("Exited (%d)", st.ExitCode)
		is.Detail = fmt.Sprintf("Exited with code %d", st.ExitCode)
		if ran > 0 {
			is.Detail += " after running " + human(ran)
		}
		is.Since = ms(finished)
	}
	return is
}

// firstFailure is when the trailing run of failed health checks started, as far as
// Docker's short health log goes back.
func firstFailure(log []docker.HealthLog) int64 {
	var t int64
	for i := len(log) - 1; i >= 0 && log[i].ExitCode != 0; i-- {
		if s := parseTime(log[i].Start); !s.IsZero() {
			t = s.UnixMilli()
		}
	}
	return t
}

// Attention lists the containers that need attention, most severe first.
func (a *Agent) Attention(r *http.Request) ([]Issue, error) {
	list, err := a.Containers(r.Context())
	if err != nil {
		return nil, err
	}
	out := []Issue{}
	for _, c := range list {
		if !c.Attention {
			continue
		}
		ins, err := a.dc.Inspect(r.Context(), c.ID)
		if err != nil {
			continue // removed meanwhile
		}
		out = append(out, IssueFor(c, ins, a.events.problemSince(c.ID, c.Kind)))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if severity[out[i].Kind] != severity[out[j].Kind] {
			return severity[out[i].Kind] < severity[out[j].Kind]
		}
		return out[i].Since > out[j].Since
	})
	return out, nil
}

func (a *Agent) handleAttention(w http.ResponseWriter, r *http.Request) {
	list, err := a.Attention(r)
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}
