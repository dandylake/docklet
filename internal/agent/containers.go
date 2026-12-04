package agent

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"

	"docklet/internal/docker"
	"docklet/internal/httpx"
)

// Container is one row of the Containers page: the list entry joined with the inspect
// fields the list needs.
type Container struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Image         string        `json:"image"`
	ImageID       string        `json:"imageId"`
	Project       string        `json:"project,omitempty"`
	Service       string        `json:"service,omitempty"`
	State         string        `json:"state"` // Docker's state: running, exited, restarting, ...
	Status        string        `json:"status"`
	Kind          string        `json:"kind"` // Docklet's reading, see Classify
	Attention     bool          `json:"attention"`
	Health        string        `json:"health,omitempty"`
	ExitCode      int           `json:"exitCode"`
	OOMKilled     bool          `json:"oomKilled"`
	RestartCount  int           `json:"restartCount"`
	RestartPolicy string        `json:"restartPolicy"`
	MemLimit      int64         `json:"memLimit"`
	Created       int64         `json:"created"`
	StartedAt     string        `json:"startedAt"`
	FinishedAt    string        `json:"finishedAt"`
	Ports         []docker.Port `json:"ports"`
	Networks      []string      `json:"networks"`
}

// Classify turns Docker's state into what Docklet shows:
//
//	running, unhealthy, starting (health check pending), paused,
//	crashloop (restarting), oom (exited, OOM-killed), crashed (exited non-zero),
//	exited (exit 0), created, dead, removing
//
// and whether it needs attention.
func Classify(s docker.ContainerState) (kind string, attention bool) {
	switch s.Status {
	case "running":
		if s.Health != nil {
			switch s.Health.Status {
			case "unhealthy":
				return "unhealthy", true
			case "starting":
				return "starting", false
			}
		}
		return "running", false
	case "restarting":
		return "crashloop", true
	case "paused":
		return "paused", false
	case "exited":
		switch {
		case s.OOMKilled:
			return "oom", true
		case s.ExitCode != 0:
			return "crashed", true
		}
		return "exited", false
	case "dead":
		return "dead", true
	}
	return s.Status, false
}

// Containers lists every container with the fields the Containers page needs.
func (a *Agent) Containers(ctx context.Context) ([]Container, error) {
	list, err := a.dc.Containers(ctx, true)
	if err != nil {
		return nil, err
	}
	// Helper containers (see helpers.go) are Docklet's own plumbing: never listed.
	list = slices.DeleteFunc(list, func(s docker.ContainerSummary) bool { return s.Labels[HelperLabel] == "true" })
	out := make([]Container, len(list))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, s := range list {
		name := ""
		if len(s.Names) > 0 {
			name = strings.TrimPrefix(s.Names[0], "/")
		}
		out[i] = Container{ID: s.ID, Name: name, Image: s.Image, ImageID: s.ImageID, State: s.State, Status: s.Status,
			Created: s.Created, Ports: s.Ports, Project: s.Labels["com.docker.compose.project"], Service: s.Labels["com.docker.compose.service"]}
		if out[i].Ports == nil {
			out[i].Ports = []docker.Port{}
		}
		wg.Add(1)
		go func(c *Container) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ins, err := a.dc.Inspect(ctx, c.ID)
			if err != nil {
				c.Kind = c.State // removed while listing; show what the list said
				return
			}
			c.Kind, c.Attention = Classify(ins.State)
			if ins.State.Health != nil {
				c.Health = ins.State.Health.Status
			}
			c.ExitCode, c.OOMKilled, c.RestartCount = ins.State.ExitCode, ins.State.OOMKilled, ins.RestartCount
			c.RestartPolicy, c.MemLimit = ins.HostConfig.RestartPolicy.Name, ins.HostConfig.Memory
			c.StartedAt, c.FinishedAt = ins.State.StartedAt, ins.State.FinishedAt
		}(&out[i])
	}
	wg.Wait()
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (a *Agent) handleContainers(w http.ResponseWriter, r *http.Request) {
	list, err := a.Containers(r.Context())
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}
