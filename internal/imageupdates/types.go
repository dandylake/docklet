package imageupdates

// Check is what an agent's update check found on its host.
type Check struct {
	At         int64        `json:"at"` // unix ms
	Updates    []Update     `json:"updates"`
	NotChecked []NotChecked `json:"notChecked"`
	UpToDate   int          `json:"upToDate"`
	// Backups is where database dumps go before an update; empty when there's none.
	Backups string `json:"backups,omitempty"`
}

// Update is a newer image for one container.
type Update struct {
	Container string `json:"container"` // name
	ID        string `json:"id"`
	Image     string `json:"image"` // the reference it runs: grafana/grafana:11.2
	Project   string `json:"project,omitempty"`
	Service   string `json:"service,omitempty"`
	// File is the Compose file it came from, when Docklet can reach it.
	File string `json:"file,omitempty"`
	Kind string `json:"kind"` // build, version or major
	// To is the reference to run instead: the same for a build, a new tag otherwise.
	To       string `json:"to"`
	ToTag    string `json:"toTag"`
	Current  string `json:"current"`   // 11.2.0: the version label, or the tag
	Avail    string `json:"available"` // 11.3.1
	CurDig   string `json:"currentDigest,omitempty"`
	NewDig   string `json:"availableDigest,omitempty"`
	Released int64  `json:"released,omitempty"` // unix ms
	Source   string `json:"source,omitempty"`   // org.opencontainers.image.source
	// DB is postgres, mysql or mariadb when the image is one of those.
	DB string `json:"db,omitempty"`
	// Health is whether it has a health check (otherwise "still running" counts).
	Health bool `json:"health"`
	// Diff is the compose.yaml line a New version or Major changes.
	Diff *Diff `json:"diff,omitempty"`
	// Blocked says why it can't be updated from Docklet.
	Blocked string `json:"blocked,omitempty"`
}

// NotChecked is a container whose image wasn't checked, and why.
type NotChecked struct {
	Container string `json:"container"`
	ID        string `json:"id"`
	Image     string `json:"image"`
	Project   string `json:"project,omitempty"`
	// Reason is pinned, local, login, failed or docklet (Docklet's own container,
	// updated on its host); the panel adds skipped.
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	// SkippedTo and SkippedAt say which version was skipped, and when.
	SkippedTo string `json:"skippedTo,omitempty"`
	SkippedAt int64  `json:"skippedAt,omitempty"`
}

// Diff is the one line of a Compose file an update changes.
type Diff struct {
	File string `json:"file"` // as shown: monitoring/compose.yaml
	Line int    `json:"line"`
	Old  string `json:"old"`
	New  string `json:"new"`
}
