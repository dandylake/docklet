// Package server is Docklet's HTTP front: the API, the SSE stream and the embedded UI.
package server

import (
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/alerts"
	"docklet/internal/logring"

	"docklet/internal/auth"
	"docklet/internal/clientip"
	"docklet/internal/config"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/imageupdates"
	"docklet/internal/jobs"
	"docklet/internal/settings"
	"docklet/internal/stream"
	"docklet/internal/templates"
	"docklet/internal/updates"
	"docklet/internal/version"
)

// Server holds the panel's dependencies.
type Server struct {
	cfg *config.Config
	log *slog.Logger
	ip  *clientip.Resolver
	ui  fs.FS
	mux *http.ServeMux

	auth       *auth.Service
	hub        *stream.Hub
	hosts      *hosts.Registry
	jobs       *jobs.Manager
	act        *activity.Log
	names      *HostNames
	hostLabel  func() string
	settings   *settings.Store
	updates    *updates.Checker
	cli        agent.CLI
	started    time.Time
	env        func() []string
	logs       *logring.Ring
	self       string
	deploying  deploying  // projects being deployed
	noticeList noticeList // warnings and errors agents noticed
	hostStore  *hosts.Store
	templates  *templates.Store
	remotes    remotes
	imgUpdates *imageupdates.Store
	notes      notesCache
	// onUpdatesFound hears how many updates a host's check found (the alerts' digest).
	onUpdatesFound func(host string, n int)
	alerts         *alerts.Engine
	alertStore     *alerts.Store
	offlineSince   offlineSince
	push           pushKeys
	links          sync.WaitGroup // agent links' close watchers
	dupd           dockletUpdates // Update Docklet's run, see docklet_update.go
	now            func() time.Time
}

// Options are the dependencies New needs.
type Options struct {
	Config *config.Config
	Log    *slog.Logger
	UI     fs.FS
	Auth   *auth.Service
	Hub    *stream.Hub
	Hosts  *hosts.Registry
	Jobs   *jobs.Manager
	// Activity records changes made through the panel (file changes; auth has its own).
	Activity *activity.Log
	// HostNames names hosts in the activity log; made from Hosts if nil.
	HostNames *HostNames
	// HostLabel names the local machine on the sign-in screen (Docker's host name).
	HostLabel func() string
	// Settings are Settings · General; nil means the defaults.
	Settings *settings.Store
	// Updates is the daily release check; nil means none.
	Updates *updates.Checker
	// CLI is the bundled docker CLI, for its version and Compose's on About.
	CLI agent.CLI
	// Started is when the panel started (About's uptime); zero means now.
	Started time.Time
	// Environ lists the environment for diagnostics (names only); nil means os.Environ.
	Environ func() []string
	// Logs holds Docklet's recent log lines for diagnostics.
	Logs *logring.Ring
	// Self is Docklet's own container, to see how its port is published; empty when
	// it isn't in one.
	Self string
	// HostStore keeps remote hosts and join tokens; nil means no remote hosts.
	HostStore *hosts.Store
	// Templates keeps Compose templates; nil means none.
	Templates *templates.Store
	// ImageUpdates keeps image update checks, skips and Roll back; nil turns them off.
	ImageUpdates *imageupdates.Store
	// Alerts sends alerts; AlertStore keeps their settings. Nil turns them off.
	Alerts     *alerts.Engine
	AlertStore *alerts.Store
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// New builds the server and its routes.
func New(o Options) *Server {
	s := &Server{
		cfg: o.Config,
		log: o.Log,
		ip:  clientip.New(o.Config.TrustedProxies),
		ui:  o.UI,
		mux: http.NewServeMux(),

		auth:       o.Auth,
		hub:        o.Hub,
		hosts:      o.Hosts,
		jobs:       o.Jobs,
		act:        o.Activity,
		names:      o.HostNames,
		hostLabel:  o.HostLabel,
		settings:   o.Settings,
		updates:    o.Updates,
		cli:        o.CLI,
		started:    o.Started,
		env:        o.Environ,
		logs:       o.Logs,
		self:       o.Self,
		hostStore:  o.HostStore,
		templates:  o.Templates,
		now:        o.Now,
		imgUpdates: o.ImageUpdates,
		alerts:     o.Alerts,
		alertStore: o.AlertStore,
		remotes:    remotes{measured: map[string]time.Time{}, saved: map[string]time.Time{}, state: map[string]string{}, joined: map[string]string{}},
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.started.IsZero() {
		s.started = time.Now()
	}
	if s.names == nil {
		s.names = NewHostNames(o.Hosts)
	}
	if s.hosts != nil {
		if s.hostStore != nil {
			s.names.SetLocal(s.hostStore.LocalName)
			s.addRemotes()
		}
		s.watchRegistry()
	}
	s.loadDockletRun()
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version.Version})
	})
	s.authRoutes()
	s.streamRoutes()
	s.activityRoutes()
	s.settingsRoutes()
	s.updateRoutes()
	s.aboutRoutes()
	s.connectionRoutes()
	s.agentRoutes()
	if s.templates != nil {
		s.templateRoutes()
	}
	if s.hosts != nil {
		if s.hostStore != nil {
			s.hostAdminRoutes()
		}
		s.hostRoutes()
		if s.jobs != nil {
			s.jobRoutes()
		}
	}
	s.mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "not_found", "No such API endpoint."))
	}))
	s.mux.Handle("/", staticHandler(s.ui))
}

// Handler returns the full middleware chain.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	h = requireHeader(h)
	h = securityHeaders(h)
	h = logRequests(s.log)(h)
	h = s.ip.Middleware(h)
	h = recoverPanics(s.log)(h)
	return h
}
