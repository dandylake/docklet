package hostmetrics

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const stat = `cpu  100 0 50 800 50 0 0 0 0 0
cpu0 50 0 25 400 25 0 0 0 0 0
cpu1 50 0 25 400 25 0 0 0 0 0
intr 12345
ctxt 999
`

func TestParseStat(t *testing.T) {
	c, n, err := ParseStat(strings.NewReader(stat))
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || c.Total != 1000 || c.Busy != 150 {
		t.Fatalf("got n=%d %+v, want 2 CPUs, total 1000, busy 150 (idle and iowait aren't busy)", n, c)
	}
	if _, _, err := ParseStat(strings.NewReader("intr 1\n")); err == nil {
		t.Fatal("no cpu line should be an error")
	}
}

func TestParseMeminfo(t *testing.T) {
	total, avail, err := ParseMeminfo(strings.NewReader("MemTotal:       16000000 kB\nMemFree:         1000000 kB\nMemAvailable:    9000000 kB\n"))
	if err != nil || total != 16000000*1024 || avail != 9000000*1024 {
		t.Fatalf("got %d %d %v", total, avail, err)
	}
}

func TestParseNetDevSkipsVirtualInterfaces(t *testing.T) {
	in := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 5000      10    0    0    0     0          0         0     5000      10    0    0    0     0       0          0
  eth0: 1000      10    0    0    0     0          0         0      200       2    0    0    0     0       0          0
 wlan0:  300       3    0    0    0     0          0         0      100       1    0    0    0     0       0          0
docker0: 7777      7    0    0    0     0          0         0     7777       7    0    0    0     0       0          0
veth12ab: 8888     8    0    0    0     0          0         0     8888       8    0    0    0     0       0          0
br-5f2e: 9999      9    0    0    0     0          0         0     9999       9    0    0    0     0       0          0
`
	rx, tx, err := ParseNetDev(strings.NewReader(in))
	if err != nil || rx != 1300 || tx != 300 {
		t.Fatalf("got rx=%d tx=%d err=%v, want only eth0 and wlan0 (1300, 300)", rx, tx, err)
	}
}

// fakeHost writes /proc-like files the sampler reads, and a clock it controls.
type fakeHost struct {
	dir   string
	clock time.Time
	busy  uint64
	total uint64
	rx    uint64
	tx    uint64
}

func (f *fakeHost) write(t *testing.T) {
	t.Helper()
	idle := f.total - f.busy
	must(t, os.WriteFile(filepath.Join(f.dir, "stat"), []byte(fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0 0 0\ncpu0 1 0 0 1 0 0 0 0 0 0\ncpu1 1 0 0 1 0 0 0 0 0 0\n", f.busy, idle)), 0o600))
	must(t, os.WriteFile(filepath.Join(f.dir, "meminfo"), []byte("MemTotal: 1000 kB\nMemAvailable: 400 kB\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(f.dir, "netdev"), []byte(fmt.Sprintf("eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0\n", f.rx, f.tx)), 0o600))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newFake(t *testing.T) (*fakeHost, *Sampler) {
	f := &fakeHost{dir: t.TempDir(), clock: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC), total: 1000}
	f.write(t)
	s := New(Sources{Stat: filepath.Join(f.dir, "stat"), Meminfo: filepath.Join(f.dir, "meminfo"), NetDev: filepath.Join(f.dir, "netdev"),
		DiskPath: func() string { return f.dir }, DiskHint: "mount it"})
	s.now = func() time.Time { return f.clock }
	return f, s
}

// step advances 5 s with the given busy jiffies out of 100 and network bytes.
func (f *fakeHost) step(t *testing.T, s *Sampler, busy uint64, rx, tx uint64) {
	f.clock = f.clock.Add(Every)
	f.busy += busy
	f.total += 100
	f.rx += rx
	f.tx += tx
	f.write(t)
	s.Sample()
}

func TestSamplerComputesRates(t *testing.T) {
	f, s := newFake(t)
	s.Sample() // primes the counters
	if s.Latest() != nil {
		t.Fatal("the first sample only primes the counters")
	}
	f.step(t, s, 25, 5000, 1000)
	n := s.Latest()
	if n == nil || math.Abs(n.CPU-25) > 0.01 || n.NCPU != 2 {
		t.Fatalf("cpu: got %+v, want 25%% of 2 CPUs", n)
	}
	if n.Mem != 600*1024 || n.MemTotal != 1000*1024 {
		t.Fatalf("mem: got %d of %d", n.Mem, n.MemTotal)
	}
	if n.NetIn != 1000 || n.NetOut != 200 || !n.Net {
		t.Fatalf("net: got in %v out %v, want 1000 and 200 bytes/s", n.NetIn, n.NetOut)
	}
	if n.Disk == nil || n.Disk.Total == 0 {
		t.Fatalf("disk: got %+v", n.Disk)
	}
}

func TestSeriesRangesAndMinuteAverages(t *testing.T) {
	f, s := newFake(t)
	s.Sample()
	// 30 minutes of samples: the first 15 at 10% CPU, the last 15 at 50%.
	for i := 0; i < 360; i++ {
		busy := uint64(10)
		if i >= 180 {
			busy = 50
		}
		f.step(t, s, busy, 0, 0)
	}
	q := s.Series("15m")
	if q.Step != 5 || len(q.Points) < 179 || len(q.Points) > 181 {
		t.Fatalf("15m: step %d, %d points", q.Step, len(q.Points))
	}
	for _, p := range q.Points {
		if p[1] != 50 {
			t.Fatalf("15m should only hold the last 15 minutes, got cpu %v", p[1])
		}
	}
	h := s.Series("1h")
	if len(h.Points) != 360 {
		t.Fatalf("1h: got %d points, want all 360", len(h.Points))
	}
	d := s.Series("24h")
	if d.Step != 60 || len(d.Points) < 30 || len(d.Points) > 31 {
		t.Fatalf("24h: step %d, %d points, want about 30 one-minute points", d.Step, len(d.Points))
	}
	first, last := d.Points[0], d.Points[len(d.Points)-1]
	if math.Abs(first[1]-10) > 0.01 || math.Abs(last[1]-50) > 0.01 {
		t.Fatalf("24h averages: first %v last %v", first[1], last[1])
	}
	if s.Series("bogus").Range != "" {
		t.Fatal("unknown range should return only the latest reading")
	}
}

func TestFineRingKeepsAnHour(t *testing.T) {
	f, s := newFake(t)
	s.Sample()
	for i := 0; i < FineKeep+50; i++ {
		f.step(t, s, 10, 0, 0)
	}
	if len(s.fine) != FineKeep {
		t.Fatalf("fine ring holds %d, want %d", len(s.fine), FineKeep)
	}
}

func TestMissingSourcesGiveHints(t *testing.T) {
	f, s := newFake(t)
	s.src.NetDev = ""
	s.src.NetHint = "mount /proc"
	s.src.DiskPath = func() string { return "" }
	s.Sample()
	f.step(t, s, 10, 100, 100)
	q := s.Series("1h")
	if q.Now.Net || q.Now.NetIn != 0 || q.NetHint != "mount /proc" {
		t.Fatalf("net should be unavailable with a hint: %+v hint %q", q.Now, q.NetHint)
	}
	if q.Now.Disk != nil || q.DiskHint != "mount it" {
		t.Fatalf("disk should be unavailable with a hint: %+v hint %q", q.Now.Disk, q.DiskHint)
	}
}
