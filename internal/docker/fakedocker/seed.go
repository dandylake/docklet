package fakedocker

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

func fakeID(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

const mb = 1 << 20

type ctr struct {
	ID, Name, Image, Project, Service string
	ImageID                           string // set when made; see Engine.imageFor
	Kind                              string // running, unhealthy, restarting, oom, exited
	CPU                               float64
	MemMB, LimitMB                    int64
	Ports                             [][2]int // host, container
	Up                                time.Duration
	Restarts                          int
	ExitCode                          int
	Mounts                            []mnt
	Nets                              map[string]string // network → IP
	User, WorkDir                     string
	Cmd, Entrypoint                   []string
	Env                               []string
	Policy                            string
	Health                            *healthSpec
	NoShell                           bool
	Labels                            map[string]string // given at create
	files                             *memFS
}

type mnt struct{ Type, Name, Source, Dest string }

type healthSpec struct {
	Test     []string
	Interval time.Duration
	Log      [][3]string // result, ago, output
}

type img struct {
	ID, Repo, Tag string
	// Digest is the registry digest it was pulled at; empty makes one up from the ID.
	Digest string
	// Local images were built here: they have no registry digest.
	Local  bool
	Labels map[string]string
	// Pulled is the repository it was pulled from: its RepoDigests keep naming it
	// after the tag moves on, as Docker's do. Empty means Repo.
	Pulled string
	// Extra are more repo:tag names for the same image (docker tag).
	Extra      []string
	SizeMB     int64
	Age        time.Duration
	Layers     [][2]any // cmd, size MB (float64)
	Entrypoint []string
	Cmd        []string
	Exposed    []string
}

type vol struct {
	Name, Project string
	SizeMB        int64
	Created       time.Time
	Labels, Opts  map[string]string // from Create
}

type netw struct {
	ID, Name, Driver, Subnet, Gateway, Origin string
	Internal, Docklet                         bool
}

const day = 24 * time.Hour

func seed(now time.Time) ([]*ctr, []*img, []*vol, []*netw) {
	containers := []*ctr{
		{Name: "nextcloud", Image: "nextcloud:29-apache", Project: "cloud", Service: "app", Kind: "unhealthy", CPU: 1.5, MemMB: 1230, LimitMB: 1536,
			Ports: [][2]int{{8080, 80}}, Up: 3*time.Hour + 12*time.Minute, Policy: "unless-stopped", User: "root", WorkDir: "/var/www/html",
			Cmd: []string{"apache2-foreground"}, Entrypoint: []string{"/entrypoint.sh"},
			Env:    []string{"POSTGRES_HOST=postgres", "POSTGRES_DB=nextcloud", "POSTGRES_USER=nextcloud", "POSTGRES_PASSWORD=s3cret-sample", "REDIS_HOST=redis", "NEXTCLOUD_TRUSTED_DOMAINS=cloud.example.com"},
			Mounts: []mnt{{"volume", "nextcloud_data", "", "/var/www/html"}, {"bind", "", "/srv/nextcloud/config", "/var/www/html/config"}},
			Nets:   map[string]string{"cloud_default": "172.18.0.3", "proxy": "172.20.0.7"},
			Health: &healthSpec{Test: []string{"CMD-SHELL", "curl -f http://localhost/status.php"}, Interval: 30 * time.Second,
				Log: [][3]string{{"ok", "120s", "HTTP 200"}, {"fail", "90s", "HTTP 500 from /status.php"}, {"fail", "60s", "HTTP 500 from /status.php"}, {"fail", "30s", "HTTP 500 from /status.php"}}}},
		{Name: "postgres", Image: "postgres:16", Project: "cloud", Service: "db", Kind: "running", CPU: 0.3, MemMB: 412, Ports: [][2]int{{5432, 5432}}, Up: 12 * day,
			Policy: "unless-stopped", User: "postgres", WorkDir: "/", Cmd: []string{"postgres"}, Entrypoint: []string{"docker-entrypoint.sh"},
			Mounts: []mnt{{"volume", "pg_data", "", "/var/lib/postgresql/data"}}, Nets: map[string]string{"cloud_default": "172.18.0.2"}},
		{Name: "redis", Image: "redis:7-alpine", Project: "cloud", Service: "cache", Kind: "running", CPU: 0.1, MemMB: 9, LimitMB: 64, Up: 12 * day,
			Policy: "unless-stopped", WorkDir: "/data", Cmd: []string{"redis-server"}, Nets: map[string]string{"cloud_default": "172.18.0.4"}},
		{Name: "worker", Image: "acme/worker:2.3", Project: "media", Service: "worker", Kind: "restarting", Restarts: 4, ExitCode: 1, Policy: "always",
			WorkDir: "/app", Cmd: []string{"node", "worker.js"}, Nets: map[string]string{"media_default": ""}},
		{Name: "imgproxy", Image: "darthsim/imgproxy:v3", Project: "media", Service: "imgproxy", Kind: "oom", LimitMB: 512, Ports: [][2]int{{8081, 8080}}, Restarts: 1, ExitCode: 137,
			Policy: "on-failure", Cmd: []string{"imgproxy"}, Nets: map[string]string{"media_default": ""}, NoShell: true},
		{Name: "grafana", Image: "grafana/grafana:11.2", Project: "monitoring", Service: "grafana", Kind: "running", CPU: 0.1, MemMB: 96, LimitMB: 512, Ports: [][2]int{{3000, 3000}},
			Up: 13 * time.Minute, Restarts: 1, Policy: "unless-stopped", User: "472", WorkDir: "/usr/share/grafana",
			Mounts: []mnt{{"volume", "grafana_data", "", "/var/lib/grafana"}}, Nets: map[string]string{"monitoring_default": "172.19.0.2", "proxy": "172.20.0.9"}},
		{Name: "prometheus", Image: "prom/prometheus:v2.54", Project: "monitoring", Service: "prometheus", Kind: "running", CPU: 0.1, MemMB: 210, Ports: [][2]int{{9090, 9090}},
			Up: 12 * day, Policy: "unless-stopped", User: "nobody", WorkDir: "/prometheus",
			Mounts: []mnt{{"volume", "prometheus_data", "", "/prometheus"}}, Nets: map[string]string{"monitoring_default": "172.19.0.3"}},
		{Name: "uptime-kuma", Image: "louislam/uptime-kuma:1", Project: "monitoring", Service: "kuma", Kind: "running", CPU: 0.1, MemMB: 88, Ports: [][2]int{{3001, 3001}},
			Up: 12 * day, Policy: "unless-stopped", WorkDir: "/app",
			Mounts: []mnt{{"volume", "uptime-kuma_data", "", "/app/data"}}, Nets: map[string]string{"monitoring_default": "172.19.0.4", "proxy": "172.20.0.10"}},
		{Name: "traefik", Image: "traefik:v3.1", Project: "edge", Service: "traefik", Kind: "running", CPU: 0.1, MemMB: 41, Ports: [][2]int{{80, 80}, {443, 443}},
			Up: 12 * day, Policy: "unless-stopped", Nets: map[string]string{"proxy": "172.20.0.2"}},
		{Name: "nginx-proxy", Image: "nginx:1.27-alpine", Project: "edge", Service: "nginx", Kind: "running", CPU: 0.1, MemMB: 18, Ports: [][2]int{{8443, 443}},
			Up: 12 * day, Policy: "unless-stopped", Nets: map[string]string{"proxy": "172.20.0.3"}},
		{Name: "homeassistant", Image: "ghcr.io/home-assistant/home-assistant:2024.11", Kind: "running", CPU: 0.6, MemMB: 340, Ports: [][2]int{{8123, 8123}},
			Up: 6 * day, Policy: "unless-stopped", WorkDir: "/config", Nets: map[string]string{"host": ""}},
		{Name: "pihole", Image: "pihole/pihole:2024.07", Kind: "running", CPU: 0.1, MemMB: 64, Ports: [][2]int{{53, 53}, {8053, 80}},
			Up: 12 * day, Policy: "unless-stopped", Mounts: []mnt{{"volume", "pihole_etc", "", "/etc/pihole"}}, Nets: map[string]string{"host": ""}},
		{Name: "mosquitto", Image: "eclipse-mosquitto:2", Kind: "running", CPU: 0.1, MemMB: 6, Ports: [][2]int{{1883, 1883}},
			Up: 12 * day, Policy: "unless-stopped", Mounts: []mnt{{"volume", "mosquitto_data", "", "/mosquitto/data"}}, Nets: map[string]string{"bridge": "172.17.0.2"}},
		{Name: "backup-job", Image: "restic/restic:0.17", Kind: "exited", Policy: "no", Nets: map[string]string{"bridge": ""}},
	}
	for _, c := range containers {
		c.ID = fakeID("ctr:" + c.Name)
	}

	ncLayers := [][2]any{{"FROM debian:bookworm-slim", 74.0}, {"RUN apt-get install … php8.2 apache2", 512.0}, {"RUN docker-php-ext-install …", 186.0},
		{"COPY nextcloud/ /usr/src/nextcloud", 438.0}, {"COPY entrypoint.sh /", 0.012}, {"EXPOSE 80", 0.0}, {`CMD ["apache2-foreground"]`, 0.0}}
	images := []*img{
		{Repo: "ghcr.io/home-assistant/home-assistant", Tag: "2024.11", ID: "8e21c4a07f93", SizeMB: 1950, Age: 21 * day},
		{Repo: "nextcloud", Tag: "29-apache", ID: "a91f3c02be4d", SizeMB: 1310, Age: 6 * day, Layers: ncLayers, Entrypoint: []string{"/entrypoint.sh"}, Cmd: []string{"apache2-foreground"}, Exposed: []string{"80/tcp"}},
		{Repo: "nextcloud", Tag: "28-apache", ID: "5c7d19e8a2f0", SizeMB: 1280, Age: 120 * day, Layers: ncLayers},
		{Repo: "grafana/grafana", Tag: "11.2", ID: "f02c7d1e9b33", SizeMB: 488, Age: 21 * day},
		{Repo: "postgres", Tag: "16", ID: "3c2b9f81d0e7", SizeMB: 432, Age: time.Hour},
		{Repo: "postgres", Tag: "15", ID: "9a04e6b2c5d1", SizeMB: 418, Age: 210 * day},
		{Repo: "louislam/uptime-kuma", Tag: "1", ID: "6b8f0c3d2e41", SizeMB: 412, Age: 60 * day},
		{Repo: "acme/worker", Tag: "2.3", ID: "2f6a8d0b7c14", SizeMB: 296, Age: 5 * day},
		{Repo: "prom/prometheus", Tag: "v2.54", ID: "d41b7e0a96c2", SizeMB: 274, Age: 60 * day},
		{Repo: "node", Tag: "20-alpine", ID: "7e3a52c0f1b8", SizeMB: 133, Age: 60 * day},
		{Repo: "traefik", Tag: "v3.1", ID: "b5c09e7d3a26", SizeMB: 178, Age: 30 * day},
		{Repo: "darthsim/imgproxy", Tag: "v3", ID: "c8e2f41a7d05", SizeMB: 162, Age: 21 * day},
		{Repo: "restic/restic", Tag: "0.17", ID: "1d9e4b7a3c60", SizeMB: 49, Age: 60 * day},
		{Repo: "nginx", Tag: "1.27-alpine", ID: "7d1a0e4c55f2", SizeMB: 48, Age: 30 * day},
		{Repo: "redis", Tag: "7-alpine", ID: "0e5b3c8a1d72", SizeMB: 41, Age: 30 * day},
		{Repo: "pihole/pihole", Tag: "2024.07", ID: "e6a1d0f4b289", SizeMB: 98, Age: 120 * day},
		{Repo: "eclipse-mosquitto", Tag: "2", ID: "4c0f8b2e7a19", SizeMB: 12, Age: 90 * day},
		{Repo: "traefik", Tag: "v3.0", ID: "93be7c1f04d5", SizeMB: 171, Age: 180 * day},
		{Repo: "python", Tag: "3.12-slim", ID: "a2d5c8e01b74", SizeMB: 128, Age: 60 * day},
		{ID: "e4b0c8a7d219", SizeMB: 412, Age: 60 * day},
		{ID: "0b7f3e6c9a28", SizeMB: 288, Age: 60 * day},
		{ID: "c3a91d5e7f02", SizeMB: 196, Age: 90 * day},
		{ID: "58e2b0f7d4c1", SizeMB: 104, Age: 90 * day},
	}
	for _, im := range images {
		im.ID = im.ID + fakeID("img:" + im.ID)[:52]
	}

	y := now.Year()
	date := func(m time.Month, d int) time.Time { return time.Date(y, m, d, 18, 4, 0, 0, time.UTC) }
	volumes := []*vol{
		{"nextcloud_data", "cloud", 2460, date(11, 21), nil, nil},
		{"pg_data", "cloud", 1640, date(11, 21), nil, nil},
		{"old_cache", "", 640, date(8, 2), nil, nil},
		{"grafana_data", "monitoring", 210, date(10, 3), nil, nil},
		{"prometheus_data", "monitoring", 140, date(10, 3), nil, nil},
		{"uptime-kuma_data", "monitoring", 88, date(10, 3), nil, nil},
		{"pihole_etc", "", 24, date(9, 14), nil, nil},
		{fakeID("anon-volume"), "", 12, date(9, 9), nil, nil},
		{"mosquitto_data", "", 6, date(9, 14), nil, nil},
	}

	networks := []*netw{
		{Name: "proxy", Driver: "bridge", Subnet: "172.20.0.0/16", Gateway: "172.20.0.1", Docklet: true},
		{Name: "cloud_default", Driver: "bridge", Subnet: "172.18.0.0/16", Gateway: "172.18.0.1", Origin: "cloud"},
		{Name: "monitoring_default", Driver: "bridge", Subnet: "172.19.0.0/16", Gateway: "172.19.0.1", Origin: "monitoring"},
		{Name: "media_default", Driver: "bridge", Subnet: "172.21.0.0/16", Gateway: "172.21.0.1", Origin: "media", Internal: true},
		{Name: "old_test", Driver: "bridge", Subnet: "172.22.0.0/16", Gateway: "172.22.0.1"},
		{Name: "bridge", Driver: "bridge", Subnet: "172.17.0.0/16", Gateway: "172.17.0.1"},
		{Name: "host", Driver: "host"},
		{Name: "none", Driver: "null"},
	}
	for _, n := range networks {
		n.ID = fakeID("net:" + n.Name)
	}
	return containers, images, volumes, networks
}
