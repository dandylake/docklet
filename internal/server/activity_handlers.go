package server

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"docklet/internal/activity"
	"docklet/internal/httpx"
)

func (s *Server) activityRoutes() {
	s.mux.Handle("GET /api/activity", s.authed(s.handleActivity))
	s.mux.Handle("GET /api/activity.csv", s.authed(s.handleActivityCSV))
}

// ActivityTypes are the log's types and what the viewer calls them.
var ActivityTypes = map[string]string{"signin": "Sign-in", "containers": "Containers", "files": "Files", "hosts": "Hosts", "settings": "Settings", "updates": "Updates", "alerts": "Alerts"}

const (
	activityPage    = 200
	activityPageMax = 1000
)

// activityQuery reads the filter: type, host, since and before (unix ms or
// RFC 3339), q (text).
func activityQuery(r *http.Request) (activity.Query, error) {
	v := r.URL.Query()
	q := activity.Query{Type: v.Get("type"), Host: v.Get("host"), Text: strings.TrimSpace(v.Get("q"))}
	if _, ok := ActivityTypes[q.Type]; q.Type != "" && !ok {
		return q, httpx.Errorf(http.StatusBadRequest, "bad_type", "Unknown type "+strconv.Quote(q.Type)+".")
	}
	var err error
	if q.Since, err = queryTime(v.Get("since")); err != nil {
		return q, httpx.Errorf(http.StatusBadRequest, "bad_since", "since must be a time.")
	}
	if q.Before, err = queryTime(v.Get("before")); err != nil {
		return q, httpx.Errorf(http.StatusBadRequest, "bad_before", "before must be a time.")
	}
	return q, nil
}

// queryTime reads unix milliseconds or an RFC 3339 time; "" is no time.
func queryTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms).UTC(), nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

// handleActivity is a page of the activity log, newest first, with the total that
// matched and the file's facts. The next page passes the answer's next as before.
func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	q, err := activityQuery(r)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = activityPage
	}
	limit = min(limit, activityPageMax)
	if s.act == nil {
		httpx.JSON(w, http.StatusOK, activity.Page{Entries: []activity.Entry{}, Hosts: []string{}})
		return
	}
	p, err := s.act.Page(q, limit)
	if err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusInternalServerError, "read_failed", "Couldn't read the activity log: "+err.Error()))
		return
	}
	httpx.JSON(w, http.StatusOK, p)
}

// handleActivityCSV streams every entry the filter matches as CSV, newest first.
func (s *Server) handleActivityCSV(w http.ResponseWriter, r *http.Request) {
	q, err := activityQuery(r)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="docklet-activity-`+time.Now().Format("2006-01-02")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Time", "Who", "Type", "Action", "Result", "Target", "Host", "IP", "Detail"})
	if s.act != nil {
		_ = s.act.Each(q, func(e activity.Entry) error {
			typ := ActivityTypes[e.Type]
			if typ == "" {
				typ = e.Type
			}
			row := []string{e.Time.UTC().Format(time.RFC3339), e.Who, typ, e.Action, e.Result, e.Target, e.Host, e.IP, e.Detail}
			for i := range row {
				row[i] = csvCell(row[i])
			}
			return cw.Write(row)
		})
	}
	cw.Flush()
}

// csvCell keeps a spreadsheet from reading a cell as a formula: entries can hold
// text from anyone who can reach the sign-in page.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
