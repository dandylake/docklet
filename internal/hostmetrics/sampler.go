package hostmetrics

import (
	"context"
	"math"
	"os"
	"sync"
	"time"
)

// History sizes: 5-second samples for an hour, 1-minute averages for a day.
const (
	Every      = 5 * time.Second
	FineKeep   = 720
	CoarseKeep = 1440
)

// Sources says where to read each figure. An empty path means "not available here";
// the hint then tells people how to make it available.
type Sources struct {
	Stat     string // /proc/stat
	Meminfo  string // /proc/meminfo
	NetDev   string // the host's net/dev
	NetHint  string
	DiskPath func() string // a folder on the disk Docker keeps its data on
	DiskHint string
}

// Point is one sample. Network figures are bytes per second.
type Point struct {
	T      int64   // unix milliseconds
	CPU    float64 // percent of the whole machine
	Mem    uint64  // bytes in use (total minus available)
	NetIn  float64
	NetOut float64
}

// Disk is free and total bytes on Docker's disk.
type Disk struct {
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
}

// Now is the latest reading.
type Now struct {
	T        int64   `json:"t"`
	CPU      float64 `json:"cpu"`
	NCPU     int     `json:"ncpu"`
	Mem      uint64  `json:"mem"`
	MemTotal uint64  `json:"memTotal"`
	NetIn    float64 `json:"netIn"`
	NetOut   float64 `json:"netOut"`
	Net      bool    `json:"net"` // network figures are real
	Disk     *Disk   `json:"disk"`
}

// Series is what GET /metrics returns: the latest reading, what's missing and why, and
// the points for a range as [t, cpu, mem, netIn, netOut].
type Series struct {
	Range    string       `json:"range"`
	Step     int          `json:"step"`  // seconds between points
	Since    int64        `json:"since"` // when sampling started (history resets on restart)
	Now      *Now         `json:"now"`
	NetHint  string       `json:"netHint,omitempty"`
	DiskHint string       `json:"diskHint,omitempty"`
	Points   [][5]float64 `json:"points"`
}

// Ranges are the chart's ranges.
var Ranges = map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "24h": 24 * time.Hour}

// Sampler reads Sources every 5 seconds and keeps the history.
type Sampler struct {
	src Sources
	now func() time.Time

	mu      sync.Mutex
	started time.Time
	fine    []Point
	coarse  []Point
	bucket  bucket
	latest  *Now
	prevCPU CPUTimes
	prevRx  uint64
	prevTx  uint64
	prevT   time.Time
	primed  bool
	netOK   bool
}

// New returns a sampler; call Run to start it.
func New(src Sources) *Sampler {
	return &Sampler{src: src, now: time.Now}
}

// Run samples until ctx ends.
func (s *Sampler) Run(ctx context.Context) {
	s.mu.Lock()
	s.started = s.now()
	s.mu.Unlock()
	s.Sample()
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sample()
		}
	}
}

func readFile(path string, parse func(*os.File) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return parse(f)
}

// Sample takes one reading. The first one only primes the CPU and network counters.
func (s *Sampler) Sample() {
	at := s.now()
	var cpu CPUTimes
	var ncpu int
	cpuErr := readFile(s.src.Stat, func(f *os.File) (err error) { cpu, ncpu, err = ParseStat(f); return })
	var memTotal, memAvail uint64
	memErr := readFile(s.src.Meminfo, func(f *os.File) (err error) { memTotal, memAvail, err = ParseMeminfo(f); return })
	var rx, tx uint64
	netErr := os.ErrNotExist
	if s.src.NetDev != "" {
		netErr = readFile(s.src.NetDev, func(f *os.File) (err error) { rx, tx, err = ParseNetDev(f); return })
	}
	var disk *Disk
	if s.src.DiskPath != nil {
		if p := s.src.DiskPath(); p != "" {
			if free, total, err := statfs(p); err == nil && total > 0 {
				disk = &Disk{Free: free, Total: total}
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started.IsZero() {
		s.started = at
	}
	defer func() { s.prevCPU, s.prevRx, s.prevTx, s.prevT, s.primed = cpu, rx, tx, at, cpuErr == nil }()
	if !s.primed || cpuErr != nil || memErr != nil {
		return
	}
	dt := at.Sub(s.prevT).Seconds()
	if dt <= 0 {
		return
	}
	p := Point{T: at.UnixMilli(), Mem: memTotal - min(memAvail, memTotal)}
	if d := cpu.Total - s.prevCPU.Total; cpu.Total > s.prevCPU.Total && d > 0 {
		p.CPU = math.Min(100, float64(cpu.Busy-min(s.prevCPU.Busy, cpu.Busy))/float64(d)*100)
	}
	s.netOK = netErr == nil
	if s.netOK && rx >= s.prevRx && tx >= s.prevTx {
		p.NetIn = float64(rx-s.prevRx) / dt
		p.NetOut = float64(tx-s.prevTx) / dt
	}
	s.latest = &Now{T: p.T, CPU: p.CPU, NCPU: ncpu, Mem: p.Mem, MemTotal: memTotal, NetIn: p.NetIn, NetOut: p.NetOut, Net: s.netOK, Disk: disk}
	s.fine = push(s.fine, p, FineKeep)
	s.addToBucket(p)
}

func push(ring []Point, p Point, keep int) []Point {
	if len(ring) >= keep {
		copy(ring, ring[len(ring)-keep+1:])
		ring = ring[:keep-1]
	}
	return append(ring, p)
}

const minute = int64(60_000)

// addToBucket averages samples per minute; a finished minute goes into the day ring.
func (s *Sampler) addToBucket(p Point) {
	start := p.T - p.T%minute
	b := &s.bucket
	if b.n > 0 && start != b.start {
		s.coarse = push(s.coarse, b.avg(), CoarseKeep)
		b.n = 0
	}
	if b.n == 0 {
		b.start, b.sum = start, Point{}
	}
	b.n++
	b.sum.CPU += p.CPU
	b.sum.Mem += p.Mem
	b.sum.NetIn += p.NetIn
	b.sum.NetOut += p.NetOut
}

// bucket sums the samples of the minute in progress.
type bucket struct {
	start int64
	n     int
	sum   Point
}

func (b *bucket) avg() Point {
	n := float64(b.n)
	return Point{T: b.start, CPU: b.sum.CPU / n, Mem: b.sum.Mem / uint64(b.n), NetIn: b.sum.NetIn / n, NetOut: b.sum.NetOut / n}
}

// Latest returns the newest reading, or nil before the second sample.
func (s *Sampler) Latest() *Now {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest == nil {
		return nil
	}
	n := *s.latest
	return &n
}

// Series returns the points for a range ("15m", "1h" or "24h"); any other value
// returns just the latest reading.
func (s *Sampler) Series(rng string) Series {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Series{Range: rng, Since: s.started.UnixMilli(), Points: [][5]float64{}}
	if s.latest != nil {
		n := *s.latest
		out.Now = &n
	}
	if !s.netOK {
		out.NetHint = s.src.NetHint
	}
	if out.Now == nil || out.Now.Disk == nil {
		out.DiskHint = s.src.DiskHint
	}
	span, ok := Ranges[rng]
	if !ok {
		out.Range = ""
		return out
	}
	src := s.fine
	out.Step = int(Every / time.Second)
	if rng == "24h" {
		out.Step = 60
		src = s.coarse
		if s.bucket.n > 0 {
			src = append(append([]Point{}, s.coarse...), s.bucket.avg())
		}
	}
	cut := s.now().Add(-span).UnixMilli()
	for _, p := range src {
		if p.T > cut {
			out.Points = append(out.Points, [5]float64{float64(p.T), round(p.CPU, 2), float64(p.Mem), math.Round(p.NetIn), math.Round(p.NetOut)})
		}
	}
	return out
}

func round(v float64, d int) float64 {
	m := math.Pow(10, float64(d))
	return math.Round(v*m) / m
}
