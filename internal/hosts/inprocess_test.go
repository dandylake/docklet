package hosts

import (
	"io"
	"net/http"
	"testing"
	"time"
)

func TestAbortedResponseEndsWithAnError(t *testing.T) {
	rt := InProcess(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("part of a download"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	req, _ := http.NewRequest("GET", "http://agent/x", nil)
	res, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(res.Body)
		done <- err
	}()
	select {
	case err := <-done:
		if err != io.ErrUnexpectedEOF {
			t.Fatalf("read: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the reader hung")
	}
}
