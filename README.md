# Docklet

A lightweight, self-hosted web panel for managing Docker on your machine. It runs as a single container with no database.

- **Dashboard:** CPU, memory, network and disk use, the top consumers, recent events, things that need attention, and reclaimable space you can prune.
- **Containers:** start, stop, restart, pause and remove them, with live logs, stats and a command console.
- **Images, volumes and networks:** browse them, pull images and remove what you no longer need.
- **Files:** browse and edit host folders, volumes and container filesystems. Upload, download, move and archive files, and back up volumes.
- **Sign-in:** a single admin account with optional two-factor codes. There's no default password.

Docklet is in early development. It manages one machine for now; managing several machines from one panel is planned.

## Install

You need a Linux machine (amd64 or arm64) with Docker and Docker Compose.

Docker installed as a snap, which Ubuntu Server's installer offers, doesn't work. Its sandbox blocks Docklet's mounts, so `docker compose up` fails with `mkdir /var/lib/docker: read-only file system`. To check, run `snap list docker`. If it lists docker, replace it with Docker Engine from [Docker's own repository](https://docs.docker.com/engine/install/ubuntu/). `sudo snap remove --purge docker` deletes the snap's containers, images and volumes, so back up anything you need first.

```bash
mkdir docklet && cd docklet
curl -fsSLO https://raw.githubusercontent.com/dandylake/docklet/main/docker-compose.yml
docker compose up -d
docker logs docklet 2>&1 | grep -A3 "Setup code"
```

Open `http://<your machine>:9000`, enter the setup code from the logs, then create the admin account and turn on two-factor sign-in.

To skip the setup screen, set `DOCKLET_EMAIL` and `DOCKLET_PASSWORD` in `docker-compose.yml` before the first start.

> Docklet has full control of Docker through its socket, which amounts to root on the machine. Don't expose port 9000 to the internet: use [HTTPS](#https) or keep it on a private network.

## Upgrade

```bash
docker compose pull && docker compose up -d
```

Docklet never updates itself. Your account and settings are kept in the `docklet_state` volume.

Once a day Docklet asks GitHub whether a newer release exists, and Settings → General shows the answer. It's a single request to GitHub's releases API with the user agent `Docklet`: no version, no install ID, nothing else. Turn off "Check daily for new releases" there and Docklet makes no outside requests of its own (image pulls are Docker's, when you ask for them).

The image tag in `docker-compose.yml` decides which version you get:

| Tag | Version |
| --- | --- |
| `latest` | The newest release (the default) |
| `0.3` | The newest 0.3.x, so you only get fixes |
| `0.3.1` | Exactly that version |
| `edge` | The development version, for testing only |

## HTTPS

This runs Caddy in front of Docklet and stops publishing port 9000. From the folder where `docker-compose.yml` is:

```bash
mkdir -p deploy
curl -fsSL -o deploy/compose.https.yml https://raw.githubusercontent.com/dandylake/docklet/main/deploy/compose.https.yml
curl -fsSL -o deploy/Caddyfile https://raw.githubusercontent.com/dandylake/docklet/main/deploy/Caddyfile

# A public domain with a Let's Encrypt certificate (ports 80 and 443 must be reachable):
DOCKLET_DOMAIN=docklet.example.com DOCKLET_TLS= \
  docker compose -f docker-compose.yml -f deploy/compose.https.yml up -d

# Or https://localhost with a certificate from Caddy's local CA:
docker compose -f docker-compose.yml -f deploy/compose.https.yml up -d
```

If you use your own reverse proxy or a tunnel such as `cloudflared`, set `DOCKLET_TRUSTED_PROXIES` to its address. Docklet then takes the visitor's IP address and HTTPS status from that proxy's headers, and from nowhere else.

## Configuration

### Mounts

These are already set in `docker-compose.yml`:

| Mount | Why |
| --- | --- |
| `/var/run/docker.sock` | Lets Docklet control Docker. Required. |
| `docklet_state:/state` | Keeps the admin account, sessions, keys and activity log. Required. |
| `/srv:/data` | The host folder shown in Files as `data`. Change `/srv` to the folder you want, or add more with `DOCKLET_ROOTS`. |
| `/srv/stacks:/srv/stacks` | The stacks folder, where projects from the Run dialog are saved. Shown in Files as `stacks`. Keep the same path on both sides: see below. |
| `/var/lib/docker/volumes` | Opens volumes in Files directly. Without it, Docklet reaches volumes through a short-lived helper container. |
| `/proc:/host/proc:ro` | Read-only, for the dashboard's network figures. |
| `/var/lib/docker:/host/docker-root:ro` | Read-only, for the dashboard's free disk space. |

If you remove either of the last two mounts, those figures show "—"; everything else keeps working.

#### Why the stacks folder has the same path inside and out

Docklet runs Docker's own CLI inside its container to deploy Compose projects. Compose turns a relative path such as `./data` into a full path as Docklet sees it, `/srv/stacks/<project>/data`, and then asks Docker for that path. Docker looks it up on the host, not inside Docklet's container. Both only agree when the folder is mounted at the same path on both sides.

To use another folder, change both sides and set `DOCKLET_STACKS` to match, for example `/opt/stacks:/opt/stacks` with `DOCKLET_STACKS: /opt/stacks`. If the paths differ anyway, the Run dialog warns about relative paths in a compose file before you deploy; named volumes and absolute paths still work.

On Docker Desktop on Windows, keep the stacks folder inside your WSL distribution (for example under your WSL home) and start Docklet from there. Relative paths then work the same way.

### Environment variables

| Variable | Default | Meaning |
| --- | --- | --- |
| `DOCKLET_ROOTS` | `files=/data` | Host folders shown in Files, as `name=/path` pairs separated by commas. Each path is inside the container, so mount the host folder there too. |
| `DOCKLET_EMAIL`, `DOCKLET_PASSWORD` | none | Creates the admin account and skips the setup screen. Set both or neither; the password needs 12 or more characters. |
| `DOCKLET_TRUSTED_PROXIES` | none | IP addresses or CIDR ranges of your reverse proxy, separated by commas |
| `DOCKLET_STACKS` | `/srv/stacks` | The stacks folder inside the container. Mount it at the same path. |
| `DOCKLET_MAX_EDIT_MB` | not set | Largest file the editor opens, in MB. When set, it overrides the choice in Settings → General (5 MB by default). |
| `DOCKLET_ADDR` | `:9000` | Address and port Docklet listens on inside the container |
| `DOCKLET_SECRET` | generated and kept in state | Key for signing cookies and encrypting the two-factor secret; at least 16 characters |
| `DOCKLET_STATE` | `/state` | State folder inside the container |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker endpoint (`unix://` or `tcp://`) |

After changing `docker-compose.yml`, apply it with `docker compose up -d`.

## Lost your authenticator and recovery codes?

On the machine running Docklet:

```bash
docker exec docklet docklet reset-2fa
```

This turns off two-factor sign-in. Sign in with your password, then set it up again in Settings · Security.

## Uninstall

```bash
docker compose down       # stops and removes Docklet; your account and settings are kept
docker compose down -v    # also deletes them
```

Your containers and their data are not touched.

## Contributing

To build Docklet from source or work on it, see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

Docklet is licensed under the [Apache License 2.0](LICENSE).
