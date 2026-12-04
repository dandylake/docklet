package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Event is a Docker engine event.
type Event struct {
	Type   string `json:"Type"`   // container, image, volume, network, ...
	Action string `json:"Action"` // start, die, health_status: healthy, ...
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	Time     int64 `json:"time"`
	TimeNano int64 `json:"timeNano"`
}

// Events streams engine events to fn until ctx ends or the connection drops.
func (c *Client) Events(ctx context.Context, fn func(Event)) error {
	return c.EventsSince(ctx, time.Time{}, fn)
}

// EventsSince is Events, first replaying what Docker still remembers since t (the
// daemon keeps its recent events in memory).
func (c *Client) EventsSince(ctx context.Context, t time.Time, fn func(Event)) error {
	filters, _ := json.Marshal(map[string][]string{"type": {"container", "image", "volume", "network"}})
	q := url.Values{"filters": {string(filters)}}
	if !t.IsZero() {
		q.Set("since", fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond()))
	}
	res, err := c.Do(ctx, http.MethodGet, "/events", q, nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	go func() { <-ctx.Done(); res.Body.Close() }()
	dec := json.NewDecoder(res.Body)
	for {
		var ev Event
		if err := dec.Decode(&ev); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		fn(ev)
	}
}
