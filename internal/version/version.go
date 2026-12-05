// Package version holds build information set by the linker.
package version

// Set with -ldflags "-X docklet/internal/version.Version=...". Commit and Date stay
// empty in a plain `go build`.
var (
	Version = "dev"
	Commit  = ""
	Date    = "" // the commit's date, YYYY-MM-DD
)
