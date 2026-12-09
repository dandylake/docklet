package imageupdates

import (
	"strings"
	"testing"
)

const sampleCompose = `# monitoring stack
services:
  grafana:
    image: grafana/grafana:11.2  # pinned on purpose
    environment:
      image: not-this
    ports:
      - "3000:3000"
  prometheus:
    image: "prom/prometheus:v2.54"
x-defaults: &defaults
  image: nope
volumes:
  grafana_data: {}
`

func TestFindAndReplaceImage(t *testing.T) {
	il, err := FindImageLine([]byte(sampleCompose), "grafana")
	if err != nil || il.N != 4 || il.Value != "grafana/grafana:11.2" {
		t.Fatalf("grafana: %+v %v", il, err)
	}
	if got := il.NewLine("grafana/grafana:11.3.1"); got != "    image: grafana/grafana:11.3.1  # pinned on purpose" {
		t.Fatalf("new line %q", got)
	}
	out, _, err := ReplaceImage([]byte(sampleCompose), "prometheus", "prom/prometheus:v2.55")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(sampleCompose, `"prom/prometheus:v2.54"`, `"prom/prometheus:v2.55"`, 1)
	if string(out) != want {
		t.Fatalf("every other byte stays:\n%s", out)
	}
	crlf := strings.ReplaceAll(sampleCompose, "\n", "\r\n")
	out, _, err = ReplaceImage([]byte(crlf), "grafana", "grafana/grafana:11.3.1")
	if err != nil || string(out) != strings.Replace(crlf, "grafana:11.2 ", "grafana:11.3.1 ", 1) {
		t.Fatalf("CRLF: %q %v", out, err)
	}
}

func TestImageLinesDockletWontTouch(t *testing.T) {
	for name, y := range map[string]string{
		"variable": "services:\n  app:\n    image: ${IMAGE}\n",
		"missing":  "services:\n  app:\n    build: .\n",
		"anchor":   "services:\n  app:\n    <<: *defaults\n",
	} {
		if _, err := FindImageLine([]byte(y), "app"); err == nil {
			t.Errorf("%s: should give up", name)
		}
	}
}
