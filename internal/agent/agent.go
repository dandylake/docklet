// Package agent is the per-machine side of Docklet: an http.Handler that serves the
// Docker passthrough and the endpoints Docklet adds on top (container summaries, logs,
// exec, stats, events, status). The panel reaches it through a hosts.Host transport:
// in-process for the built-in local agent, over the agent WebSocket for remote ones.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"docklet/internal/docker"
	"docklet/internal/hostmetrics"
	"docklet/internal/httpx"
	"docklet/internal/version"
)

// Agent serves one machine's Docker.
type Agent struct {
	dc  *docker.Client
	log *slog.Logger
	mux *http.ServeMux

	events  *EventLog
	metrics *hostmetrics.Sampler // nil until Start

	usageMu sync.Mutex // disk usage cache, see diskusage.go
	usage   *DiskUsage
	usageCh chan struct{} // closed when the calculation in progress ends

	infoMu  sync.Mutex
	info    docker.Info
	infoAt  time.Time
	dockerV string
	infoErr error

	fs      *fileState // see files.go
	run     *RunConfig // see run.go; nil until EnableRun
	notices *notices   // see notices.go

	selfState // Docklet's own container, see self.go
}

// New returns an agent for the given Docker client.
func New(dc *docker.Client, log *slog.Logger) *Agent {
	a := &Agent{dc: dc, log: log, mux: http.NewServeMux(), events: NewEventLog(), notices: newNotices()}
	a.mux.Handle("/docker/", a.passthrough())
	a.mux.HandleFunc("GET /status", a.handleStatus)
	a.mux.HandleFunc("GET /containers", a.handleContainers)
	a.mux.HandleFunc("GET /containers/{id}/logs", a.handleLogs)
	a.mux.HandleFunc("POST /containers/{id}/exec", a.handleExec)
	a.mux.HandleFunc("GET /containers/{id}/stats", a.handleStats)
	a.mux.HandleFunc("GET /events", a.handleEvents)
	a.mux.HandleFunc("GET /events/recent", a.handleRecentEvents)
	a.mux.HandleFunc("GET /notices", a.handleNotices)
	a.mux.HandleFunc("GET /metrics", a.handleMetrics)
	a.mux.HandleFunc("GET /attention", a.handleAttention)
	a.mux.HandleFunc("GET /diskusage", a.handleDiskUsage)
	a.mux.HandleFunc("POST /diskusage", a.handleDiskUsageRefresh)
	a.mux.HandleFunc("POST /prune", a.handlePrune)
	a.fileRoutes()
	a.runRoutes()
	a.updateRoutes()
	a.selfUpdateRoutes()
	a.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "not_found", "No such agent endpoint."))
	})
	return a
}

// Start runs the agent's background work until ctx ends: sampling the machine's CPU,
// memory, network and disk for the dashboard, and recording Docker events.
func (a *Agent) Start(ctx context.Context, src hostmetrics.Sources) {
	a.metrics = hostmetrics.New(src)
	go a.metrics.Run(ctx)
	// Only what happens from now on raises notices, not the day's replay.
	a.events.Live(time.Now(), a.notices.raise)
	go a.runNotices(ctx)
	go a.runEvents(ctx)
	go a.fs.helpers.run(ctx)
	go a.reapUploads(ctx)
}

// DockerRootDir is where Docker keeps its data, from the engine info.
func (a *Agent) DockerRootDir() string {
	a.infoMu.Lock()
	defer a.infoMu.Unlock()
	return a.info.DockerRootDir
}

func (a *Agent) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if a.metrics == nil {
		httpx.Fail(w, httpx.Errorf(http.StatusServiceUnavailable, "not_sampling", "This agent isn't sampling the machine."))
		return
	}
	httpx.JSON(w, http.StatusOK, a.metrics.Series(r.URL.Query().Get("range")))
}

// ServeHTTP implements http.Handler.
func (a *Agent) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.mux.ServeHTTP(w, r) }

// dockerError turns a Docker client error into an API error.
func dockerError(err error) error {
	var un *docker.Unreachable
	if errors.As(err, &un) {
		return &httpx.Error{Status: http.StatusBadGateway, Code: "docker_unreachable", Message: un.Error()}
	}
	var de *docker.Error
	if errors.As(err, &de) {
		return &httpx.Error{Status: de.Status, Code: "docker", Message: de.Message}
	}
	if errors.Is(err, context.Canceled) {
		return &httpx.Error{Status: 499, Code: "canceled", Message: "Request cancelled."}
	}
	return err
}

// ---- passthrough ----

// Passthrough blocks endpoints that hijack the connection (attach, exec start, BuildKit
// sessions) and anything asking for a protocol upgrade. Exec goes through /exec instead.
var blocked = []*regexp.Regexp{
	regexp.MustCompile(`^(/v[\d.]+)?/containers/[^/]+/attach(/ws)?$`),
	regexp.MustCompile(`^(/v[\d.]+)?/exec/[^/]+/start$`),
	regexp.MustCompile(`^(/v[\d.]+)?/(session|grpc)$`),
}

func (a *Agent) passthrough() http.Handler {
	target, _ := url.Parse("http://docker")
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, "/docker")
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("X-Docklet")
		},
		Transport:     a.dc.Transport(),
		FlushInterval: -1, // pull progress and other streams pass straight through
		// Copy errors when a stream is cut off (a cancelled pull, a closed tab) are
		// expected; keep them out of the normal log.
		ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return
			}
			httpx.Fail(w, &httpx.Error{Status: http.StatusBadGateway, Code: "docker_unreachable", Message: err.Error()})
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/docker")
		if r.Header.Get("Upgrade") != "" {
			httpx.Fail(w, httpx.Errorf(http.StatusForbidden, "blocked", "Docklet doesn't pass connection upgrades to Docker."))
			return
		}
		for _, re := range blocked {
			if re.MatchString(p) {
				httpx.Fail(w, httpx.Errorf(http.StatusForbidden, "blocked", "This Docker endpoint isn't available through Docklet."))
				return
			}
		}
		if err := a.guardDocker(r, p); err != nil {
			httpx.Fail(w, err)
			return
		}
		switch {
		case r.Method == http.MethodGet && containerList.MatchString(p):
			a.listContainers(w, r)
			return
		case r.Method == http.MethodDelete:
			if m := volumeItem.FindStringSubmatch(p); m != nil {
				if name, err := url.PathUnescape(m[2]); err == nil {
					a.fs.helpers.drop(r.Context(), name)
				}
			}
		}
		rp.ServeHTTP(w, r)
	})
}

var (
	containerList = regexp.MustCompile(`^(/v[\d.]+)?/containers/json$`)
	volumeItem    = regexp.MustCompile(`^(/v[\d.]+)?/volumes/([^/]+)$`)
)

// listContainers answers /containers/json without Docklet's helper containers, so
// no page lists them or counts their mounts and networks.
func (a *Agent) listContainers(w http.ResponseWriter, r *http.Request) {
	var list []json.RawMessage
	if err := a.dc.JSON(r.Context(), http.MethodGet, "/containers/json", r.URL.Query(), nil, &list); err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	out := make([]json.RawMessage, 0, len(list))
	for _, raw := range list {
		var c struct{ Labels map[string]string }
		if json.Unmarshal(raw, &c) == nil && c.Labels[HelperLabel] == "true" {
			continue
		}
		out = append(out, raw)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// ---- status ----

// Status is the agent's health and identity.
type Status struct {
	Reachable     bool   `json:"reachable"`
	Error         string `json:"error,omitempty"`
	DockerHost    string `json:"dockerHost"`
	Name          string `json:"name,omitempty"`
	EngineID      string `json:"engineId,omitempty"`
	DockerVersion string `json:"dockerVersion,omitempty"`
	AgentVersion  string `json:"agentVersion"`
	NCPU          int    `json:"ncpu,omitempty"`
	MemTotal      int64  `json:"memTotal,omitempty"`
	// Containers and Running count the machine's containers (from engine info, up
	// to a minute old); CPU (percent of the machine) and MemUsed are the latest
	// sample, when the agent samples the machine. For the Hosts table.
	Containers int     `json:"containers"`
	Running    int     `json:"running"`
	CPU        float64 `json:"cpu"`
	MemUsed    uint64  `json:"memUsed,omitempty"`
	// Self is Docklet's own container on this machine (the panel's, or this agent's),
	// and SelfProject its Compose project: the panel can't stop, remove or update any
	// of them. Empty when there's none.
	Self        string `json:"self,omitempty"`
	SelfProject string `json:"selfProject,omitempty"`
	// SelfImage is the image ID Docklet's own container runs, to tell after Update
	// Docklet whether the new one took.
	SelfImage string `json:"selfImage,omitempty"`
}

// Status pings Docker and returns cached engine info.
func (a *Agent) Status(ctx context.Context) Status {
	st := Status{DockerHost: a.dc.Host(), AgentVersion: version.Version}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.dc.Ping(ctx); err != nil {
		st.Error = err.Error()
		return st
	}
	st.Reachable = true
	if s := a.self(ctx); s != nil {
		st.Self, st.SelfProject, st.SelfImage = s.ID, s.Project, s.Image
	}
	a.infoMu.Lock()
	defer a.infoMu.Unlock()
	if time.Since(a.infoAt) > time.Minute || a.info.Name == "" {
		if info, err := a.dc.Info(ctx); err == nil {
			a.info, a.infoAt = info, time.Now()
		}
		if v, err := a.dc.Version(ctx); err == nil {
			a.dockerV = v.Version
		}
	}
	st.Name, st.EngineID, st.DockerVersion, st.NCPU, st.MemTotal = a.info.Name, a.info.ID, a.dockerV, a.info.NCPU, a.info.MemTotal
	st.Containers, st.Running = a.info.Containers, a.info.ContainersRunning
	if a.metrics != nil {
		if now := a.metrics.Latest(); now != nil {
			st.CPU, st.MemUsed = now.CPU, now.Mem
		}
	}
	return st
}

func (a *Agent) handleStatus(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, a.Status(r.Context()))
}

// ---- events ----

// handleEvents streams Docker events as NDJSON, with a keep-alive line every 15 s.
func (a *Agent) handleEvents(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	lines := make(chan any, 64)
	errc := make(chan error, 1)
	go func() {
		errc <- a.dc.Events(ctx, func(ev docker.Event) {
			select {
			case lines <- ev:
			case <-ctx.Done():
			}
		})
	}()
	// Make sure Docker accepted the request before sending 200.
	select {
	case err := <-errc:
		if err != nil {
			httpx.Fail(w, dockerError(err))
			return
		}
	case <-time.After(150 * time.Millisecond):
	}
	ndjson(w, r, lines, errc)
}

// ndjson writes values from lines as NDJSON until errc yields or the client leaves.
func ndjson(w http.ResponseWriter, r *http.Request, lines <-chan any, errc <-chan error) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	httpx.Flush(w)
	enc := json.NewEncoder(w)
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case v := <-lines:
			if enc.Encode(v) != nil {
				return
			}
			// Drain what's queued before flushing.
			for n := len(lines); n > 0; n-- {
				enc.Encode(<-lines)
			}
			httpx.Flush(w)
		case err := <-errc:
			for n := len(lines); n > 0; n-- {
				enc.Encode(<-lines)
			}
			if err != nil {
				enc.Encode(map[string]string{"t": "error", "message": err.Error()})
			}
			httpx.Flush(w)
			return
		case <-ping.C:
			enc.Encode(map[string]string{"t": "ping"})
			httpx.Flush(w)
		}
	}
}
