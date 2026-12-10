# Docklet

A lightweight, self-hosted web panel for managing Docker on your machine. It runs as a single container with no database.

- **Dashboard:** CPU, memory, network and disk use, the top consumers, recent events, things that need attention, and reclaimable space you can prune.
- **Containers:** start, stop, restart, pause and remove them, with live logs, stats and a command console.
- **Images, volumes and networks:** browse them, pull images and remove what you no longer need.
- **Files:** browse and edit host folders, volumes and container filesystems. Upload, download, move and archive files, and back up volumes.
- **Sign-in:** a single admin account with optional two-factor codes. There's no default password.
- **More machines:** add other machines from Settings → Hosts and manage them all from one panel, with a dashboard and container list that cover every host.

Docklet is in early development.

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

Or press **Update Docklet** in Settings → General → Updates. It pulls the newest image on every host and restarts Docklet on it, one host at a time: the agents on your other machines first, then the panel. An agent on an exact release tag (the join command's `ghcr.io/dandylake/docklet:0.4.0`) moves to the newest release's tag; a tag that follows a line (`latest`, `0.4`) is pulled again. Each container is swapped by a short-lived helper container, `<name>-update`, started from the image Docklet runs now with only the Docker socket. It keeps the container's settings, mounts and anonymous volumes, waits for Docker's health check, and puts the old container back if the new one isn't healthy. The panel is unreachable for a minute or so while it restarts, and the page reloads once it's back. Docklet must reach Docker through its mounted socket for this; when it can't (a TCP `DOCKER_HOST`, or Docklet run straight on the host), update on the host as above. Agents from before Update Docklet need one update on the host first. If `compose.yaml` names an exact release, change it too, or the next `docker compose up` goes back to that release.

Your account and settings are kept in the `docklet_state` volume.

Apart from Update Docklet, the panel won't stop, remove or update Docklet's own containers, so it can't cut itself off: the panel's or an agent's, and the rest of their Compose project, such as Caddy from `deploy/compose.https.yml`. It won't change their files or the state volume either. Do those on the host with `docker compose`. Restarting from the panel is fine.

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

### Install as an app

On HTTPS, Docklet can be installed as an app: in Chrome or Edge, choose Install from the address bar or the menu; on an iPhone or iPad, choose Share › Add to Home Screen in Safari. It opens in its own window, and shows a "Can't reach Docklet" page when the server is down. Browsers only offer Install over HTTPS (or on `localhost`), so over plain `http://` on a LAN address you get a home-screen shortcut at most.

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
| `DOCKLET_LOCAL_AGENT` | `on` | `off` leaves out the panel's own machine, for a panel that only manages other machines |
| `DOCKLET_AGENT_IMAGE` | the panel's own image | The image Settings → Hosts puts in the command for new machines |
| `DOCKLET_SECRET` | generated and kept in state | Key for signing cookies and encrypting the two-factor secret; at least 16 characters |
| `DOCKLET_STATE` | `/state` | State folder inside the container |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker endpoint (`unix://` or `tcp://`) |

After changing `docker-compose.yml`, apply it with `docker compose up -d`.

## Add more machines

Docklet manages the machine it runs on. To manage another machine from the same panel, run Docklet's agent there. The agent connects out to the panel, so the new machine opens no port. It needs Docker and a way to reach the panel's address.

1. In Settings → Hosts, choose **Add host**, give the machine a name and tick what the agent may see (the mounts below).
2. Copy the `docker run` command it shows and run it on the new machine. The token in it works once and expires after 30 minutes.
3. The machine appears in Settings → Hosts within a few seconds. The host name at the top of each page now switches between machines, and the dashboard and Containers can show all of them at once.

The command uses the address in your browser to reach the panel. If the panel sits behind a domain or a reverse proxy, set **Public URL** in Settings → General first, so the command uses that instead. Another machine can't reach an address such as `localhost` or `127.0.0.1`; Add host warns when the command would use one.

The panel's own machine is already a host, through Docklet's built-in agent, so it can't join a second time.

### What the agent may see

| Mount | Why |
| --- | --- |
| `/var/run/docker.sock` | Lets the agent control Docker. Required. |
| `/var/lib/docker/volumes` | Opens volumes in Files directly. Without it, the agent reaches volumes through a short-lived helper container. |
| `/srv` | Shown in Files as `srv`, and holds the stacks folder, `/srv/stacks`. |
| `/proc`, `/var/lib/docker` | Read-only, for the dashboard's network and free disk figures. |
| `docklet-agent:/state` | Keeps the agent's credential. Always included. |

### Keeping the agent connected

- The agent keeps its credential in the `docklet-agent` volume, so a recreated agent container reconnects without a new token.
- If the link drops, the host shows as reconnecting, then offline after 5 minutes. Its pages keep the last lists they showed, dimmed, and actions wait until it's back. The agent reconnects on its own. If it doesn't, check that `docker ps` on that machine lists `docklet-agent`, and read `docker logs docklet-agent`.
- **Revoke…** in Settings → Hosts disconnects a machine and deletes its credential. Its containers keep running. To add it again, use a new token.
- A panel on HTTPS with a certificate from a private CA (Caddy's local one, for example): mount the CA certificate into the agent and point `DOCKLET_PANEL_CA` at it, for example `-v /path/to/root.crt:/panel-ca.crt:ro -e DOCKLET_PANEL_CA=/panel-ca.crt`. With the HTTPS setup above, `docker compose -f docker-compose.yml -f deploy/compose.https.yml cp caddy:/data/caddy/pki/authorities/local/root.crt .` copies out Caddy's CA certificate.
- An agent only sends its credential to the address it joined. If you move the panel to a new address (putting it behind HTTPS, say), set the new Public URL, then add each machine again.

### Upgrading an agent

The command runs the panel's own version of the image, for example `ghcr.io/dandylake/docklet:0.5.0`. After you upgrade the panel, Settings → Hosts shows "Update available" next to older agents. On each of those machines, remove the agent and start it again with the same command, changing only the image tag to the panel's new version and leaving out `--token`:

```bash
docker rm -f docklet-agent
docker run -d --name docklet-agent ...   # as before, with the new tag and without --token
```

The credential in the `docklet-agent` volume reconnects it.

### A panel that only manages other machines

Set `DOCKLET_LOCAL_AGENT=off` and the panel leaves out its own machine. You can then also remove the Docker socket and the other machine mounts from its `docker-compose.yml`.

## Lost your authenticator and recovery codes?

On the machine running Docklet:

```bash
docker exec docklet docklet reset-2fa
```

This turns off two-factor sign-in. Sign in with your password, then set it up again in Settings · Security.

## Forgot the password?

On the machine running Docklet:

```bash
docker exec docklet docklet reset-password
```

This clears the password, signs out every session and prints a one-time reset code that lasts an hour. Open Docklet, enter the code and choose a new password. Two-factor sign-in stays as it was. If the password comes from `DOCKLET_PASSWORD`, change it there and restart Docklet instead.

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
