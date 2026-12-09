package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
)

// NoticesTopic carries the problems agents notice on their own to every tab.
const NoticesTopic = "notices"

// Notice is an agent's notice as tabs get it: with its host and a number of the
// panel's own, which GET /api/notices pages by after a reconnect.
type Notice struct {
	agent.Notice
	N        int64  `json:"n"`
	Host     string `json:"host"`
	HostName string `json:"hostName"`
}

// noticesKeep is how many warnings and errors the panel keeps for tabs catching up.
const noticesKeep = 50

type noticeList struct {
	mu   sync.Mutex
	n    int64
	kept []Notice
}

// WatchNotices follows every host's notices until ctx ends: each goes to the
// activity log as `system`, and warnings and errors to the tabs. Hosts that join
// later are followed from then; revoked ones are dropped. Run it once.
func (s *Server) WatchNotices(ctx context.Context) {
	type follower struct {
		cancel func()
		wake   chan struct{}
	}
	var mu sync.Mutex
	followers := map[string]*follower{}
	start := func(id string, from int64) {
		mu.Lock()
		defer mu.Unlock()
		if _, ok := followers[id]; ok || ctx.Err() != nil {
			return
		}
		fctx, cancel := context.WithCancel(ctx)
		f := &follower{cancel: cancel, wake: make(chan struct{}, 1)}
		followers[id] = f
		go s.followNotices(fctx, id, from, f.wake)
	}
	stop := s.hosts.Watch(func(c hosts.Change) {
		switch c.Kind {
		case hosts.Added:
			start(c.Host.ID, s.now().UnixMilli())
		case hosts.Removed:
			mu.Lock()
			if f := followers[c.Host.ID]; f != nil {
				f.cancel()
				delete(followers, c.Host.ID)
			}
			mu.Unlock()
		case hosts.Status:
			// A link came back: resume now rather than at the end of the backoff.
			mu.Lock()
			if f := followers[c.Host.ID]; f != nil {
				select {
				case f.wake <- struct{}{}:
				default:
				}
			}
			mu.Unlock()
		}
	})
	defer stop()
	from := s.now().UnixMilli()
	for _, h := range s.hosts.List() {
		start(h.ID, from)
	}
	<-ctx.Done()
}

// followNotices keeps a host's notice stream open, resuming after a break from the
// last one it had. Until it has one, it asks for those from `from` (unix ms) on:
// what the agent kept from before was logged then, or isn't news.
func (s *Server) followNotices(ctx context.Context, id string, from int64, wake <-chan struct{}) {
	boot, after := "", int64(-1)
	backoff := time.Second
	for ctx.Err() == nil {
		h, ok := s.hosts.Get(id)
		if !ok {
			return
		}
		err := s.readNotices(ctx, h, boot, after, from, func(n agent.Notice) {
			boot, after = n.Boot, n.Seq
			backoff = time.Second
			if h2, ok := s.hosts.Get(id); ok {
				h = h2 // renamed since
			}
			s.notice(h, n)
		})
		if ctx.Err() != nil {
			return
		}
		s.log.Debug("notices stream ended", "host", id, "err", err)
		select {
		case <-ctx.Done():
			return
		case <-wake:
			backoff = time.Second
		case <-time.After(backoff):
			backoff = min(backoff*2, 30*time.Second)
		}
	}
}

func (s *Server) readNotices(ctx context.Context, h *hosts.Host, boot string, after, from int64, fn func(agent.Notice)) error {
	q := url.Values{"after": {strconv.FormatInt(after, 10)}, "boot": {boot}, "since": {strconv.FormatInt(from, 10)}}
	res, err := h.Get(ctx, "/notices?"+q.Encode())
	if err != nil {
		return err
	}
	defer res.Body.Close()
	go func() { <-ctx.Done(); res.Body.Close() }()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var n agent.Notice
		if json.Unmarshal(sc.Bytes(), &n) == nil && n.Seq > 0 {
			fn(n)
		}
	}
	return sc.Err()
}

// noticeResult is how the activity log marks a notice: problems in red or amber.
var noticeResult = map[string]string{"error": "failed", "warn": "warning", "info": "ok"}

// notice logs one notice and shows the problems in every tab.
func (s *Server) notice(h *hosts.Host, an agent.Notice) {
	name := s.names.Name(h.ID)
	s.act.Add(activity.Entry{Who: "system", Type: "containers", Host: name, Action: an.Action, Result: noticeResult[an.Level],
		Target: an.Name, Detail: an.Body})
	s.noticeAlert(h, an)
	if an.Level == "info" {
		return
	}
	s.publishNotice(h, an)
}

// publishNotice shows a notice in every tab and keeps it for tabs catching up.
func (s *Server) publishNotice(h *hosts.Host, an agent.Notice) {
	name := s.names.Name(h.ID)
	if an.At == 0 {
		an.At = s.now().UnixMilli()
	}
	s.noticeList.mu.Lock()
	s.noticeList.n++
	n := Notice{Notice: an, N: s.noticeList.n, Host: h.ID, HostName: name}
	s.noticeList.kept = append(s.noticeList.kept, n)
	if len(s.noticeList.kept) > noticesKeep {
		s.noticeList.kept = append([]Notice(nil), s.noticeList.kept[len(s.noticeList.kept)-noticesKeep:]...)
	}
	s.noticeList.mu.Unlock()
	if s.hub != nil {
		s.hub.Publish(NoticesTopic, "notice", n)
	}
}

// handleNotices lists the warnings and errors kept, oldest first: a tab that
// reconnects shows the ones after the last it had.
func (s *Server) handleNotices(w http.ResponseWriter, r *http.Request) {
	s.noticeList.mu.Lock()
	out := append([]Notice{}, s.noticeList.kept...)
	s.noticeList.mu.Unlock()
	httpx.JSON(w, http.StatusOK, out)
}
