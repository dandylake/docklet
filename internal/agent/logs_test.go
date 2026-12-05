package agent

import (
	"strings"
	"testing"
)

func TestLogsReportDockerRefusingTheRequest(t *testing.T) {
	a, _ := fakeAgent(t)
	w := call(t, a, "GET", "/containers/nextcloud/logs?format=ndjson&tail=all&since=yesterday", "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "since") {
		t.Fatalf("Docker's 400 must come through, not an empty 200: %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); strings.Contains(ct, "ndjson") {
		t.Fatalf("an error is not a log stream: %s", ct)
	}

	w = call(t, a, "GET", "/containers/nextcloud/logs?format=ndjson&tail=2", "")
	if w.Code != 200 || strings.Count(w.Body.String(), "\n") != 2 || w.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("logs: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
}
