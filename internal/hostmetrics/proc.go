// Package hostmetrics samples whole-machine CPU, memory, network and disk free and
// keeps the history the dashboard charts in memory: 5-second samples for the last
// hour and 1-minute averages for the last day. History resets when Docklet restarts.
//
// Docker's API has no host totals, so the figures come from /proc and statfs. Inside a
// container /proc/stat and /proc/meminfo already describe the whole machine, but
// /proc/net/dev only covers the container's own network namespace, and Docker's data
// folder isn't visible. Docklet reads the host's network counters from a read-only
// mount of the host's /proc (PID 1's namespace) and disk free from a read-only mount
// of Docker's root folder.
package hostmetrics

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
)

// CPUTimes are the jiffies from the first line of /proc/stat.
type CPUTimes struct {
	Busy, Total uint64
}

// ParseStat reads the aggregate CPU line and counts the CPUs in /proc/stat.
func ParseStat(r io.Reader) (CPUTimes, int, error) {
	var t CPUTimes
	n := 0
	found := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		if f[0] != "cpu" {
			n++
			continue
		}
		// user nice system idle iowait irq softirq steal guest guest_nice. guest and
		// guest_nice are already counted in user and nice.
		var v [8]uint64
		for i := 0; i < 8 && i+1 < len(f); i++ {
			v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
		}
		idle := v[3] + v[4]
		for _, x := range v {
			t.Total += x
		}
		t.Busy = t.Total - idle
		found = true
	}
	if !found {
		return t, 0, errors.New("no cpu line in /proc/stat")
	}
	return t, n, sc.Err()
}

// ParseMeminfo returns MemTotal and MemAvailable in bytes.
func ParseMeminfo(r io.Reader) (total, available uint64, err error) {
	sc := bufio.NewScanner(r)
	got := 0
	for sc.Scan() && got < 2 {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseUint(f[0], 10, 64)
		switch k {
		case "MemTotal":
			total = n * 1024
			got++
		case "MemAvailable":
			available = n * 1024
			got++
		}
	}
	if total == 0 {
		return 0, 0, errors.New("no MemTotal in /proc/meminfo")
	}
	return total, available, sc.Err()
}

// skipIface leaves out loopback and the virtual interfaces container traffic also
// crosses, so a byte to the internet isn't counted once per hop.
func skipIface(name string) bool {
	if name == "lo" {
		return true
	}
	for _, p := range []string{"veth", "docker", "br-", "virbr", "cni", "flannel", "cali", "vxlan", "tunl", "weave", "kube-", "cilium", "lxc"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// ParseNetDev sums received and sent bytes over the machine's real interfaces.
func ParseNetDev(r io.Reader) (rx, tx uint64, err error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if skipIface(name) {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx, sc.Err()
}
