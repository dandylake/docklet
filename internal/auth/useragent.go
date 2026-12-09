package auth

import (
	"regexp"
	"strings"
)

var (
	reEdge    = regexp.MustCompile(`Edg/(\d+)`)
	reFirefox = regexp.MustCompile(`Firefox/(\d+)`)
	reChrome  = regexp.MustCompile(`(?:Chrome|CriOS)/(\d+)`)
	reSafari  = regexp.MustCompile(`Version/(\d+)[\d.]* .*Safari/`)
)

// Device describes a browser for the sessions list.
type Device struct {
	Browser string `json:"browser"` // "Firefox 133"
	OS      string `json:"os"`      // "macOS"
	Kind    string `json:"kind"`    // "laptop" or "phone"
}

// parseUserAgent extracts enough to tell sessions apart. It's deliberately small:
// unknown agents show as "Browser".
func parseUserAgent(ua string) Device {
	d := Device{Browser: "Browser", OS: "Unknown OS", Kind: "laptop"}
	switch {
	case strings.Contains(ua, "iPhone"):
		d.OS, d.Kind = "iPhone", "phone"
	case strings.Contains(ua, "iPad"):
		d.OS, d.Kind = "iPad", "phone"
	case strings.Contains(ua, "Android"):
		d.OS, d.Kind = "Android", "phone"
	case strings.Contains(ua, "Mac OS X") || strings.Contains(ua, "Macintosh"):
		d.OS = "macOS"
	case strings.Contains(ua, "Windows"):
		d.OS = "Windows"
	case strings.Contains(ua, "CrOS"):
		d.OS = "ChromeOS"
	case strings.Contains(ua, "Linux"):
		d.OS = "Linux"
	}
	if strings.HasPrefix(ua, "curl/") {
		d.Browser = "curl"
		return d
	}
	for _, b := range []struct {
		name string
		re   *regexp.Regexp
	}{{"Edge", reEdge}, {"Firefox", reFirefox}, {"Chrome", reChrome}, {"Safari", reSafari}} {
		if m := b.re.FindStringSubmatch(ua); m != nil {
			d.Browser = b.name + " " + m[1]
			if b.name == "Safari" {
				d.Browser = "Safari"
			}
			break
		}
	}
	return d
}

// Describe names a browser from its user agent: "Chrome on Windows".
func Describe(ua string) string {
	d := parseUserAgent(ua)
	return d.Browser + " on " + d.OS
}
