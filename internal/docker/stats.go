package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func jsonBody(v any) io.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

// RawStats is the part of a /containers/{id}/stats sample Docklet uses.
type RawStats struct {
	Read     string `json:"read"`
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs  int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
	BlkioStats struct {
		IOServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value uint64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

// Sample is a computed stats sample.
type Sample struct {
	CPU      float64 `json:"cpu"`      // percent of the whole machine (all cores = 100)
	Mem      uint64  `json:"mem"`      // bytes, excluding page cache, like `docker stats`
	MemLimit uint64  `json:"memLimit"` // bytes; the machine's memory when no limit is set
	NetRx    uint64  `json:"netRx"`    // cumulative bytes
	NetTx    uint64  `json:"netTx"`
	BlkRead  uint64  `json:"blkRead"`
	BlkWrite uint64  `json:"blkWrite"`
}

// Compute turns a raw sample into a Sample. CPU is a share of the whole machine, as
// the spec decides; `docker stats` multiplies this by the number of CPUs.
func (s RawStats) Compute() Sample {
	var out Sample
	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	if cpuDelta > 0 && sysDelta > 0 {
		out.CPU = cpuDelta / sysDelta * 100
	}
	cache := s.MemoryStats.Stats["inactive_file"] // cgroup v2
	if v, ok := s.MemoryStats.Stats["total_inactive_file"]; ok && cache == 0 {
		cache = v // cgroup v1
	}
	out.Mem = s.MemoryStats.Usage
	if cache < out.Mem {
		out.Mem -= cache
	}
	out.MemLimit = s.MemoryStats.Limit
	for _, n := range s.Networks {
		out.NetRx += n.RxBytes
		out.NetTx += n.TxBytes
	}
	for _, b := range s.BlkioStats.IOServiceBytesRecursive {
		switch strings.ToLower(b.Op) {
		case "read":
			out.BlkRead += b.Value
		case "write":
			out.BlkWrite += b.Value
		}
	}
	return out
}

// Stats streams samples for a container (about one a second) until ctx ends.
func (c *Client) Stats(ctx context.Context, id string, fn func(Sample)) error {
	q := url.Values{"stream": {"1"}}
	res, err := c.Do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/stats", q, nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	go func() { <-ctx.Done(); res.Body.Close() }()
	dec := json.NewDecoder(res.Body)
	for {
		var raw RawStats
		if err := dec.Decode(&raw); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		fn(raw.Compute())
	}
}
