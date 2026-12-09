package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/clientip"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/state"
	"docklet/internal/tunnel"
	"docklet/internal/version"
)

// HostsTopic carries hosts joining, leaving, being renamed and changing status, so
// open tabs refetch the hosts list.
const HostsTopic = "hosts"

// measureEvery is how often the panel reads each remote agent's status, timing it
// for the latency column.
const measureEvery = 20 * time.Second

// seenEvery is how often a connected host's last-seen time is saved, so a panel
// that stops without closing its links still knows roughly when each was there.
const seenEvery = 10 * time.Minute

func (s *Server) agentRoutes() {
	s.mux.HandleFunc("GET /api/agent/connect", s.handleAgentConnect)
}

// remotes keeps per-host bookkeeping for the watcher.
type remotes struct {
	mu       sync.Mutex
	measured map[string]time.Time // last status read started
	saved    map[string]time.Time // last-seen last saved
	state    map[string]string    // state last told to tabs
	joined   map[string]string    // join id → the host it became, for Add host's waiting line
}

// addRemotes puts every joined host in the registry, not yet connected.
func (s *Server) addRemotes() {
	now := s.now()
	for _, rec := range s.hostStore.Hosts() {
		if _, ok := s.hosts.Get(rec.ID); ok {
			continue
		}
		rm := hosts.NewRemote(rec.ID, rec.LastSeen, now, rec.Offline)
		s.hosts.Add(&hosts.Host{ID: rec.ID, Name: rec.Name, Transport: rm, Remote: rm})
	}
}

func agentFail(w http.ResponseWriter, status int, code, msg string) {
	httpx.Fail(w, httpx.Errorf(status, code, msg))
}

// handleAgentConnect opens an agent's link. The agent authenticates with a join
// token the first time and its credential after that; failures count toward the
// sign-in throttle for its IP.
func (s *Server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	if s.hostStore == nil {
		agentFail(w, http.StatusNotFound, "not_found", "This panel doesn't take agents.")
		return
	}
	c := s.client(r)
	if v := s.auth.Throttle.Check(c.IP); v.Wait > 0 {
		e := httpx.Errorf(http.StatusTooManyRequests, "slow_down", "Too many failed agent connections from this address. Wait and try again.")
		e.RetryAfter = max(1, int(v.Wait.Seconds()))
		httpx.Fail(w, e)
		return
	}
	if !tunnel.IsUpgrade(r) {
		agentFail(w, http.StatusBadRequest, "not_websocket", "This is where agents connect, over a WebSocket.")
		return
	}
	proto, _ := strconv.Atoi(r.Header.Get(hosts.HeaderProtocol))
	hello := hosts.Hello{AgentVersion: r.Header.Get(hosts.HeaderAgentVersion), Protocol: proto,
		EngineID: r.Header.Get(hosts.HeaderEngineID), Addr: clientip.String(c.IP)}
	if proto < hosts.Protocol {
		agentFail(w, http.StatusUpgradeRequired, "agent_too_old",
			fmt.Sprintf("This agent is older than the panel. Pull %s and recreate the agent with the same command.", s.agentImage()))
		return
	}
	cred := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	var rec state.Host
	var newCred, joinID string
	refuse := func(status int, code string, err error) {
		s.auth.Throttle.Fail(c.IP)
		s.log.Warn("refused an agent", "ip", hello.Addr, "reason", code)
		agentFail(w, status, code, err.Error())
	}
	switch {
	case strings.HasPrefix(cred, hosts.JoinPrefix):
		if local, ok := s.hosts.Get(hosts.LocalID); ok && hello.EngineID != "" {
			var st agent.Status
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			err := local.GetJSON(ctx, "/status", &st)
			cancel()
			if err == nil && st.EngineID == hello.EngineID {
				agentFail(w, http.StatusConflict, "already_host", (&hosts.AlreadyHostError{Name: s.names.Name(hosts.LocalID)}).Error())
				return
			}
		}
		j, err := s.hostStore.Redeem(cred, hello.EngineID, r.Header.Get(hosts.HeaderAgentName), s.namesInUse())
		var ah *hosts.AlreadyHostError
		switch {
		case errors.As(err, &ah):
			agentFail(w, http.StatusConflict, "already_host", err.Error())
			return
		case errors.Is(err, hosts.ErrJoinExpired):
			refuse(http.StatusUnauthorized, "join_expired", err)
			return
		case errors.Is(err, hosts.ErrJoinInvalid):
			refuse(http.StatusUnauthorized, "join_invalid", err)
			return
		case err != nil:
			httpx.Fail(w, err)
			return
		}
		rec, newCred, joinID = j.Host, j.Credential, j.JoinID
	case strings.HasPrefix(cred, hosts.CredentialPrefix):
		var err error
		if rec, err = s.hostStore.Authenticate(cred); err != nil {
			refuse(http.StatusUnauthorized, "revoked", err)
			return
		}
	default:
		refuse(http.StatusUnauthorized, "no_credential", errors.New("Agents connect with a join token or their credential."))
		return
	}
	hdr := http.Header{hosts.HeaderHostID: {rec.ID}, hosts.HeaderHostName: {rec.Name}}
	if newCred != "" {
		hdr.Set(hosts.HeaderCredential, newCred)
	}
	ws, err := tunnel.Accept(w, r, hdr)
	if err == nil {
		var l *tunnel.Link
		if l, err = tunnel.NewLink(ws); err == nil {
			s.attach(rec, l, hello, joinID)
			return
		}
	}
	s.log.Warn("agent link failed to open", "host", rec.ID, "err", err)
	if newCred != "" {
		// The agent may never have had its credential; let it join again.
		s.hostStore.Revoke(rec.ID)
	}
}

// attach makes l the host's link, adding a newly joined host (joinID set) to the
// registry.
func (s *Server) attach(rec state.Host, l *tunnel.Link, hello hosts.Hello, joinID string) {
	joined := joinID != ""
	now := s.now()
	h, ok := s.hosts.Get(rec.ID)
	if !ok {
		rm := hosts.NewRemote(rec.ID, rec.LastSeen, now, rec.Offline)
		h = &hosts.Host{ID: rec.ID, Name: rec.Name, Transport: rm, Remote: rm}
	}
	s.hostStore.Seen(rec.ID, now)
	s.remotes.mu.Lock()
	s.remotes.saved[rec.ID] = now
	if joined {
		s.remotes.joined[joinID] = rec.ID
	}
	s.remotes.mu.Unlock()
	s.log.Info("agent connected", "host", rec.ID, "name", rec.Name, "ip", hello.Addr, "version", hello.AgentVersion)
	if joined {
		s.act.Add(activity.Entry{Who: "admin", Type: "hosts", Action: "Added host", Result: "ok", Target: rec.Name, Host: rec.Name,
			IP: hello.Addr, Detail: "Joined from " + hello.Addr + "."})
	}
	// Online only now, with the join and its entry recorded.
	h.Remote.Attach(l, hello, now)
	if ok {
		s.hosts.Changed(rec.ID)
	} else {
		s.hosts.Add(h)
	}
	s.report(h)
	go s.measure(h.ID, l)
	s.links.Add(1)
	go func() {
		defer s.links.Done()
		<-l.Done()
		at := s.now()
		if h.Remote.Detach(l, at) {
			s.log.Info("agent disconnected", "host", rec.ID, "err", l.Err())
			s.hostStore.Seen(rec.ID, at)
			s.hosts.Changed(rec.ID)
		}
	}()
}

// measure reads the agent's status over l, timing it.
func (s *Server) measure(id string, l hosts.Link) {
	h, ok := s.hosts.Get(id)
	if !ok || h.Remote == nil {
		return
	}
	s.remotes.mu.Lock()
	s.remotes.measured[id] = s.now()
	s.remotes.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent/status", nil)
	start := time.Now()
	res, err := l.RoundTrip(req)
	if err != nil {
		return
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	d := time.Since(start)
	if err != nil || res.StatusCode != http.StatusOK || !json.Valid(b) {
		h.Remote.Measured(l, d, nil, s.now())
		return
	}
	h.Remote.Measured(l, d, b, s.now())
	var st agent.Status
	if json.Unmarshal(b, &st) == nil && st.AgentVersion != "" && st.DockerVersion != "" {
		s.hostStore.SetVersions(id, st.AgentVersion, st.DockerVersion)
	}
}

// WatchHosts keeps remote hosts' statuses current until ctx ends: it reads each
// connected agent's status every 20 seconds, saves last-seen times, and logs hosts
// going offline and coming back. Run it once.
func (s *Server) WatchHosts(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		s.checkHosts()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// checkHosts is one round of WatchHosts.
func (s *Server) checkHosts() {
	now := s.now()
	for _, h := range s.hosts.List() {
		rm := h.Remote
		if rm == nil {
			continue
		}
		s.remotes.mu.Lock()
		due := now.Sub(s.remotes.measured[h.ID]) >= measureEvery
		save := now.Sub(s.remotes.saved[h.ID]) >= seenEvery
		st := rm.State(now)
		changed := s.remotes.state[h.ID] != "" && s.remotes.state[h.ID] != st
		s.remotes.state[h.ID] = st
		if l := rm.CurrentLink(); l != nil {
			if due {
				s.remotes.measured[h.ID] = now
				go s.measure(h.ID, l)
			}
			if save {
				s.remotes.saved[h.ID] = now
			}
		}
		s.remotes.mu.Unlock()
		if save && rm.Connected() {
			s.hostStore.Seen(h.ID, now)
		}
		if changed {
			s.hosts.Changed(h.ID)
			s.hostStateAlert(h, st)
		}
		s.report(h)
	}
}

// report logs a host going offline or coming back, once each, with a notification.
func (s *Server) report(h *hosts.Host) {
	switch h.Remote.Report(s.now()) {
	case hosts.StateOffline:
		mins := int(hosts.OfflineAfter.Minutes())
		s.hostStore.SetOffline(h.ID, true)
		s.act.Add(activity.Entry{Who: "system", Type: "hosts", Action: "Agent offline", Result: "failed", Target: h.Name, Host: h.Name,
			Detail: fmt.Sprintf("No heartbeat for %d min.", mins)})
		s.publishNotice(h, agent.Notice{Kind: "offline", Level: "warn", Title: h.Name + " is offline",
			Body: fmt.Sprintf("Its agent hasn't been heard from for %d minutes. Its pages show the last known state.", mins)})
	case hosts.StateOnline:
		s.hostStore.SetOffline(h.ID, false)
		s.act.Add(activity.Entry{Who: "system", Type: "hosts", Action: "Agent back online", Result: "ok", Target: h.Name, Host: h.Name})
		s.publishNotice(h, agent.Notice{Kind: "online", Level: "info", Title: h.Name + " is back online"})
	}
}

// watchRegistry tells tabs about host changes on the hosts topic.
func (s *Server) watchRegistry() {
	if s.hub == nil {
		return
	}
	s.hosts.Watch(func(c hosts.Change) {
		s.hub.Publish(HostsTopic, c.Kind, map[string]string{"id": c.Host.ID, "name": c.Host.Name})
	})
}

// agentImage is the image the join command runs: the panel's own release, so agent
// and panel match; latest for a development build.
func (s *Server) agentImage() string {
	if s.cfg != nil && s.cfg.AgentImage != "" {
		return s.cfg.AgentImage
	}
	v := strings.TrimPrefix(version.Version, "v")
	if v == "" || v[0] < '0' || v[0] > '9' || strings.Contains(v, "dirty") || strings.Count(v, "-g") > 0 {
		v = "latest"
	}
	return "ghcr.io/dandylake/docklet:" + v
}

// CloseLinks closes every agent link as the panel stops, and waits until each is
// recorded as closed. Agents redial on their own.
func (s *Server) CloseLinks() {
	for _, h := range s.hosts.List() {
		if h.Remote != nil {
			h.Remote.Disconnect(1001, "The panel is stopping.")
		}
	}
	s.links.Wait()
}

// revokeHost deletes a host's record and closes its link: the credential stops
// working at once. Containers on the machine keep running.
func (s *Server) revokeHost(id string) (state.Host, error) {
	rec, err := s.hostStore.Revoke(id)
	if err != nil {
		return rec, err
	}
	if h, ok := s.hosts.Get(id); ok && h.Remote != nil {
		h.Remote.Disconnect(hosts.CloseRevoked, "This agent was revoked from the panel.")
		s.hosts.Remove(id)
	}
	s.remotes.mu.Lock()
	delete(s.remotes.measured, id)
	delete(s.remotes.saved, id)
	delete(s.remotes.state, id)
	s.remotes.mu.Unlock()
	return rec, nil
}
