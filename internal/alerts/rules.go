// Package alerts turns what Docklet already sees (container notices, hosts going
// away, full disks, failed jobs, new sign-ins, image updates) into alerts, and
// sends them to push devices and channels, minding quiet hours, bundling,
// reminders and the daily digest.
package alerts

import "time"

// Priorities, from the rules table on the Notifications board.
const (
	Critical = "critical" // comes through quiet hours, reminded every hour
	Normal   = "normal"
	Digest   = "digest" // once a day at DigestHour
)

// Rule keys.
const (
	CrashLoop   = "crashloop"
	OOM         = "oom"
	Unhealthy   = "unhealthy"
	Stopped     = "stopped"
	HostOffline = "hostoffline"
	DiskFull    = "disk"
	Updates     = "updates"
	JobFailed   = "jobfailed"
	SignIn      = "signin"
)

// RuleInfo is a rule as Docklet defines it; whether it's on and where it sends are
// the person's (RuleConfig).
type RuleInfo struct {
	Key      string        `json:"key"`
	Title    string        `json:"title"`
	Hint     string        `json:"hint"`
	When     string        `json:"when"`
	Priority string        `json:"priority"`
	After    time.Duration `json:"-"` // how long the condition lasts before it alerts
	On       bool          `json:"-"` // on in a new install
	// Channels is whether a new channel is added to this rule's destinations.
	Channels bool `json:"-"`
}

// Thresholds the rules use.
const (
	DiskPercent = 85
	DigestHour  = 9
)

// Rules are the alert rules, in the board's order.
var Rules = []RuleInfo{
	{Key: CrashLoop, Title: "Crash loop", Hint: "A container restarts again and again", When: "3 restarts in 10 min", Priority: Critical, On: true, Channels: true},
	{Key: OOM, Title: "Out of memory", Hint: "The kernel killed a container at its limit", When: "right away", Priority: Critical, On: true, Channels: true},
	{Key: Unhealthy, Title: "Unhealthy", Hint: "A health check keeps failing", When: "for 2 min", Priority: Normal, After: 2 * time.Minute, On: true, Channels: true},
	{Key: Stopped, Title: "Stopped unexpectedly", Hint: "Exited with a code other than 0, not by you", When: "right away", Priority: Normal},
	{Key: HostOffline, Title: "Host offline", Hint: "An agent stops answering", When: "for 1 min", Priority: Critical, After: time.Minute, On: true, Channels: true},
	{Key: DiskFull, Title: "Disk almost full", Hint: "On any host", When: "over 85%", Priority: Critical, On: true, Channels: true},
	{Key: Updates, Title: "Image updates", Hint: "New builds and versions found by the daily check", When: "daily at 09:00", Priority: Digest, On: true},
	{Key: JobFailed, Title: "A job failed", Hint: "Deploy, prune, pull or backup", When: "right away", Priority: Normal, On: true},
	{Key: SignIn, Title: "New sign-in", Hint: "From a browser that hasn't signed in before", When: "right away", Priority: Normal, On: true, Channels: true},
}

// Info returns a rule's definition.
func Info(key string) (RuleInfo, bool) {
	for _, r := range Rules {
		if r.Key == key {
			return r, true
		}
	}
	return RuleInfo{}, false
}
