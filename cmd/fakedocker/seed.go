package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// seedFiles fills dir with the Files board's sample tree (www/site-v2 and its
// neighbours) the first time, so the explorer looks like the board in development.
// An existing dir is left alone: changes made while trying things out stay.
func seedFiles(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	now := time.Now()
	day := 24 * time.Hour
	at := func(d time.Duration, hour, min int) time.Time {
		t := now.Add(-d)
		return time.Date(t.Year(), t.Month(), t.Day(), hour, min, 0, 0, t.Location())
	}
	site := filepath.Join(dir, "www", "site-v2")
	page := "<!doctype html>\n<html lang=\"en\">\n<head><meta charset=\"utf-8\"><title>Site v2</title>\n<link rel=\"stylesheet\" href=\"css/site.css\"></head>\n<body>\n<h1>Hello from site v2</h1>\n<script src=\"js/app.js\"></script>\n</body>\n</html>\n"
	files := []struct {
		name string
		body string
		mode os.FileMode
		mod  time.Time
	}{
		{".git/HEAD", "ref: refs/heads/main\n", 0o644, now.Add(-2 * time.Hour)},
		{".git/config", "[core]\n\trepositoryformatversion = 0\n\tbare = false\n", 0o644, now.Add(-2 * time.Hour)},
		{"assets/fonts/README.txt", "Fonts go here.\n", 0o644, at(day, 21, 40)},
		{"css/site.css", "body { font-family: system-ui, sans-serif; margin: 2rem; }\nh1 { color: #4C82FB; }\n", 0o644, at(day, 21, 40)},
		{"js/app.js", "document.querySelector('h1').addEventListener('click', () => alert('hi'));\n", 0o644, at(day, 21, 40)},
		{".env", "DATABASE_URL=postgres://app:example@db:5432/app\nSECRET_KEY=change-me\n", 0o600, at(6*day, 9, 12)},
		{"compose.yaml", "services:\n  web:\n    image: nginx:1.27\n    ports:\n      - \"8080:80\"\n    volumes:\n      - ./:/usr/share/nginx/html:ro\n      - ./nginx.conf:/etc/nginx/conf.d/default.conf:ro\n    restart: unless-stopped\n", 0o644, at(0, 5, 22)},
		{"index.html", page, 0o644, at(day, 21, 40)},
		{"logo.png", string(png1x1), 0o644, at(22*day, 10, 3)},
		{"nginx.conf", "server {\n    listen 80;\n    server_name _;\n    root /usr/share/nginx/html;\n    location / {\n        try_files $uri $uri/ /index.html;\n    }\n}\n", 0o644, at(3*day, 14, 50)},
		{"README.md", "# Site v2\n\nThe new site. `docker compose up -d` serves it on port 8080.\n", 0o644, at(22*day, 10, 0)},
	}
	for _, f := range files {
		p := filepath.Join(site, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(f.body), f.mode); err != nil {
			return err
		}
		_ = os.Chtimes(p, f.mod, f.mod)
	}

	// The archives hold the site itself, so Extract has something real to unpack.
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	var tb bytes.Buffer
	gz := gzip.NewWriter(&tb)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		if strings.HasPrefix(f.name, ".") {
			continue
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: "site-v2/" + f.name, Method: zip.Deflate, Modified: f.mod})
		if err != nil {
			return err
		}
		w.Write([]byte(f.body))
		tw.WriteHeader(&tar.Header{Name: "www/site-v2/" + f.name, Mode: int64(f.mode), Size: int64(len(f.body)), ModTime: f.mod, Typeflag: tar.TypeReg})
		tw.Write([]byte(f.body))
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	for name, a := range map[string]struct {
		b   []byte
		mod time.Time
	}{
		"site-v2.zip":              {zb.Bytes(), at(day, 21, 12)},
		"backup-2026-11-30.tar.gz": {tb.Bytes(), at(4*day, 3, 0)},
	} {
		p := filepath.Join(site, name)
		if err := os.WriteFile(p, a.b, 0o644); err != nil {
			return err
		}
		_ = os.Chtimes(p, a.mod, a.mod)
	}

	// Folders get their times last: writing into them moved them to now.
	for _, d := range []struct {
		name string
		mod  time.Time
	}{{".git", now.Add(-2 * time.Hour)}, {"assets/fonts", at(day, 21, 40)}, {"assets", at(day, 21, 40)}, {"css", at(day, 21, 40)}, {"js", at(day, 21, 40)}} {
		_ = os.Chtimes(filepath.Join(site, d.name), d.mod, d.mod)
	}
	for _, d := range []string{"www/archive", "media", "backups"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return err
		}
	}
	fmt.Printf("seeded the Files sample tree in %s\n", dir)
	return nil
}

// png1x1 is a one-pixel PNG, so logo.png previews.
var png1x1 = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x60, 0xa8, 0xf8, 0xff,
	0x1f, 0x00, 0x04, 0x45, 0x02, 0x17, 0x34, 0x8e, 0x23, 0x3b, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45,
	0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

// sampleStacks are the Compose files of the sample's projects, so the stacks
// folder holds what the fake engine's Compose containers came from. Each service
// names its container, as the sample's containers are named.
var sampleStacks = map[string]string{
	"cloud": `services:
  app:
    container_name: nextcloud
    image: nextcloud:29-apache
    ports:
      - "8080:80"
    restart: unless-stopped
  db:
    container_name: postgres
    image: postgres:16
    restart: unless-stopped
  cache:
    container_name: redis
    image: redis:7-alpine
    restart: unless-stopped
`,
	"monitoring": `services:
  grafana:
    container_name: grafana
    image: grafana/grafana:11.2
    ports:
      - "3000:3000"
    restart: unless-stopped
  prometheus:
    container_name: prometheus
    image: prom/prometheus:v2.54
    restart: unless-stopped
  kuma:
    container_name: uptime-kuma
    image: louislam/uptime-kuma:1
    restart: unless-stopped
`,
	"edge": `services:
  traefik:
    container_name: traefik
    image: traefik:v3.1
    ports:
      - "80:80"
      - "443:443"
    restart: unless-stopped
  nginx:
    container_name: nginx-proxy
    image: nginx:1.27-alpine
    restart: unless-stopped
`,
	"media": `services:
  worker:
    container_name: worker
    image: acme/worker:2.3
    restart: always
  imgproxy:
    container_name: imgproxy
    image: darthsim/imgproxy:v3
    restart: on-failure
`,
}

// seedStacks writes the sample projects' Compose files into dir, leaving any
// project folder that's already there alone.
func seedStacks(dir string) error {
	for project, yaml := range sampleStacks {
		p := filepath.Join(dir, project)
		if _, err := os.Stat(p); err == nil {
			continue
		}
		if err := os.MkdirAll(p, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(p, "compose.yaml"), []byte(yaml), 0o644); err != nil {
			return err
		}
	}
	return nil
}
