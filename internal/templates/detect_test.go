package templates

import (
	"reflect"
	"strings"
	"testing"
)

// plainMedia is the design's media stack before it became a template.
const plainMedia = `services:
  jellyfin:
    image: jellyfin/jellyfin:10.10
    restart: unless-stopped
    ports:
      - "8096:8096"
      - 127.0.0.1:7359:7359/udp
    volumes:
      - jellyfin_config:/config
      - /srv/media:/media:ro
  jellyseerr:
    image: fallenbagel/jellyseerr:2.1
    environment:
      - TZ=America/Toronto
      - API_KEY=s3cr3t # from the setup page
      - LOG_LEVEL=debug
    ports:
    - "5055:5055"
volumes:
  jellyfin_config:
`

func TestDetect(t *testing.T) {
	type row struct {
		Value, Where, Name, Label string
		Secret, On                bool
	}
	var got []row
	for _, c := range Detect(plainMedia) {
		got = append(got, row{c.Value, c.Where, c.Name, c.Label, c.Secret, c.On})
	}
	want := []row{
		{"10.10", "jellyfin · image tag", "JELLYFIN_TAG", "Jellyfin image tag", false, false},
		{"8096", "jellyfin · ports", "JELLYFIN_PORT", "Jellyfin port", false, true},
		{"7359", "jellyfin · ports", "JELLYFIN_PORT_2", "Jellyfin port 2", false, true},
		{"/srv/media", "jellyfin · volumes", "MEDIA_DIR", "Media folder", false, true},
		{"2.1", "jellyseerr · image tag", "JELLYSEERR_TAG", "Jellyseerr image tag", false, false},
		{"America/Toronto", "jellyseerr · TZ", "TZ", "Time zone", false, true},
		{"s3cr3t", "jellyseerr · API_KEY", "API_KEY", "API key", true, true},
		{"debug", "jellyseerr · LOG_LEVEL", "LOG_LEVEL", "Log level", false, false},
		{"5055", "jellyseerr · ports", "JELLYSEERR_PORT", "Jellyseerr port", false, true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Detect =\n%+v\nwant\n%+v", got, want)
	}
}

func TestDetectLongSyntaxAndMaps(t *testing.T) {
	y := `services:
  db:
    image: postgres:16
    environment:
      POSTGRES_DB: billing
      POSTGRES_PASSWORD: "hunter2"
    ports:
      - target: 5432
        published: 5433
    volumes:
      - type: bind
        source: ./data
        target: /var/lib/postgresql/data
`
	var got []string
	for _, c := range Detect(y) {
		got = append(got, c.Name+"="+c.Value)
	}
	want := []string{"DB_TAG=16", "POSTGRES_DB=billing", "POSTGRES_PASSWORD=hunter2", "DB_PORT=5433", "DATA_DIR=./data"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Detect = %v, want %v", got, want)
	}
}

func TestDetectSkips(t *testing.T) {
	y := `services:
  app:
    image: nginx:latest
    ports:
      - "80"
      - "${PORT:-8080}:80"
    volumes:
      - named:/data
    environment:
      - EMPTY=
      - DONE=${DONE:-x}
    command: ["--port", "80"]
volumes:
  named:
`
	if c := Detect(y); len(c) != 0 {
		t.Fatalf("Detect = %+v, want none", c)
	}
}

func TestApply(t *testing.T) {
	cands := Detect(plainMedia)
	id := map[string]string{}
	for _, c := range cands {
		id[c.Name] = c.ID
	}
	out, meta, err := Apply(plainMedia, []Choice{
		{ID: id["JELLYFIN_PORT"], Name: "JELLYFIN_PORT"},
		{ID: id["MEDIA_DIR"], Name: "MEDIA_DIR"},
		{ID: id["TZ"], Name: "TZ"},
		{ID: id["API_KEY"], Name: "SEERR_API_KEY", Secret: true},
		{ID: id["JELLYSEERR_PORT"], Name: "SEERR_PORT"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`- "${JELLYFIN_PORT:-8096}:8096"`,
		`- 127.0.0.1:7359:7359/udp`,
		`- ${MEDIA_DIR:-/srv/media}:/media:ro`,
		`- TZ=${TZ:-America/Toronto}`,
		`- API_KEY=${SEERR_API_KEY} # from the setup page`,
		`- "${SEERR_PORT:-5055}:5055"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("template lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "s3cr3t") {
		t.Error("the secret's value was kept")
	}
	if m := meta["SEERR_API_KEY"]; !m.Secret || m.Label != "API key" {
		t.Errorf("meta = %+v", meta)
	}
	if meta["MEDIA_DIR"].Label != "Media folder" {
		t.Errorf("meta = %+v", meta)
	}

	// Filling it with the old values gives the file back.
	back, err := Fill(out, map[string]string{"SEERR_API_KEY": "s3cr3t"})
	if err != nil || back != plainMedia {
		t.Errorf("Fill(Apply) = %v\n%s", err, back)
	}
}

func TestApplyRefuses(t *testing.T) {
	cands := Detect(plainMedia)
	for _, c := range []struct {
		chosen []Choice
		want   string
	}{
		{[]Choice{{ID: "c99", Name: "X"}}, "changed since"},
		{[]Choice{{ID: cands[1].ID, Name: "1X"}}, "can't be a fill-in name"},
		{[]Choice{{ID: cands[1].ID, Name: "P"}, {ID: cands[2].ID, Name: "P"}}, "two different values"},
	} {
		if _, _, err := Apply(plainMedia, c.chosen); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Apply(%+v) error = %v, want %q", c.chosen, err, c.want)
		}
	}
}

func TestServices(t *testing.T) {
	if got := Services(plainMedia); !reflect.DeepEqual(got, []string{"jellyfin", "jellyseerr"}) {
		t.Errorf("Services = %v", got)
	}
	if got := Services("version: '3'\nservices:\n    web:\n        image: x\n    db: {image: y}\n"); !reflect.DeepEqual(got, []string{"web", "db"}) {
		t.Errorf("Services = %v", got)
	}
}
