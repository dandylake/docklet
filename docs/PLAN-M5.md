# Docklet: milestone 5 plan

Scope: milestone 5 ("Multi-host") from the spec's Handoff section: agent mode, join tokens, the Hosts page, the host switcher and the All hosts view. Boards: Settings · Hosts (14), plus the parts of Dialogs (17, Revoke host), States (18, Remote host offline), Files (08, remote hosts in Locations) and Activity log (15, Hosts entries) that wait for it. The switcher and All hosts have no board (the spec says "switcher still to design").

Status: built, 6 Dec 2026, with the defaults in section 7. All 12 steps are committed; see "Run of the done criteria" at the end of section 6.

**Done when** (from the spec): a second machine joins with the generated command, and its files can be browsed.

**Already built.** M1 laid the path this milestone needs:
- **Every host request goes through the registry.** The panel reaches a host through an `http.RoundTripper` and never touches Docker itself. The local host's transport calls the agent in-process. A remote host only needs a second transport.
- **The agent is complete for one machine.** Docker passthrough, logs, exec, stats, events, metrics, needs attention, disk usage, prune, Files, uploads, downloads, the Run dialog's CLI and the stacks folder all live in `internal/agent`. A remote machine runs the same code.
- **Host ids run through everything:**
  - API routes: `/api/hosts/{host}/…`;
  - jobs, live topics (`host/{id}`, stats, logs) and notices;
  - activity entries, which already have a Host column and an "All hosts" filter.
- **`docklet agent`** exists as a command that says "arrives in a later release".

**What's left:**
- **The agent link:** a WebSocket the agent dials out on, carrying many concurrent requests and streams with flow control (spec: one multiplexed WebSocket per agent).
- **Joining:** single-use join tokens, a long-lived credential per agent, revoking.
- **Agent mode:** `docklet agent --panel <url> --token <t> --name <n>`, which reconnects on its own.
- **Hosts in state:** hosts are added and removed while the panel runs. Today the registry is filled once at start.
- **Settings · Hosts (board 14):** the table, Add host with the generated command, Rename, and Revoke….
- **Host status:** Online, Reconnecting and Offline, latency, last seen, and the Remote host offline banner over the last known lists.
- **The host switcher and All hosts** (no board, question 3).
- **Files across hosts:** remote hosts in the Locations panel, and copy and move between hosts (spec: "source and destination may be different locations or hosts").
- **A full run of the done criteria** with a second Docker engine.

**What it switches on:** Hosts in the Settings menu, dimmed since M1, and the switcher once a second host exists.

## 1. Repo layout

New and changed parts only.

```
internal/
├── tunnel/                 the agent link: WebSocket framing, HTTP/2 over it, both ends
│   ├── ws.go               RFC 6455 client and server handshake, frames, ping, close; a net.Conn
│   ├── panel.go            panel end: an http.RoundTripper over the agent's connection
│   └── agent.go            agent end: dial, hello, serve the agent handler, back off and redial
├── hosts/
│   ├── hosts.go            Registry gains Remove, Rename and change notifications
│   ├── store.go            host records and join tokens in state.json
│   └── remote.go           a remote host: its tunnel, status, latency, last known lists
├── state/                  State gains Hosts and Joins
├── server/agents.go        GET /api/agent/connect: the agent's WebSocket (token or credential)
├── server/host_admin.go    POST /api/hosts, PATCH and DELETE /api/hosts/{id}, joins
├── server/transfers.go     copy and move between hosts: tar out of one, into the other
└── agent/tarin.go          POST /fs/untar: a tar stream written into a folder
cmd/docklet/agent.go        agent mode: flags and env, credential file, Files and Run setup
web/src/
├── lib/hosts.ts            switcher state, ?host= in links, statuses from the stream
├── components/HostSwitcher.tsx, OfflineBanner.tsx
├── pages/settings/Hosts.tsx, AddHost.tsx, RevokeHost.tsx
└── pages/dashboard/AllHosts.tsx
```

**Third-party code.** None added (question 1). Go's standard library speaks HTTP/2 without TLS since Go 1.24 (`Protocols.SetUnencryptedHTTP2`). The WebSocket framing is about 300 lines.

## 2. How the pieces fit

**The agent link (question 1).**
- **The agent dials** `wss://<panel>/api/agent/connect`, or `ws://` for a plain-HTTP panel. It's an ordinary WebSocket, so Caddy, nginx, Traefik and Cloudflare Tunnel pass it through.
- **Over that one connection runs HTTP/2, the panel as client and the agent as server.**
  - HTTP/2 brings what the spec asks for: many requests and streams at once, each with its own flow control, so a slow browser can't stall the rest.
  - The panel's side is an `http.Transport` whose dialer returns the agent's connection. The agent's side serves its existing handler on that connection. Nothing in `internal/agent` changes.
- **Keep-alive and latency:**
  - WebSocket pings go out every 20 seconds, so proxies don't close an idle link.
  - The panel times a `GET /status` every 20 seconds for latency, and for the Containers and CPU · Mem columns.
- **When the link drops,** requests to that host fail at once with `agent_offline`, and the agent redials with backoff: 1 s, doubling to 60 s, with jitter.
- **Large transfers** (chunked uploads, downloads, volume backups) are ordinary requests that the panel forwards over the link. HTTP/2 flow control keeps them from crowding out the rest.

**Joining.**
- **Add host creates a join token,** `djt_` plus 22 random characters. It's single use, expires after 30 minutes, and is tied to the name and mounts chosen. state.json stores only its SHA-256.
- **The agent's first connection** sends the token, its name, versions, and Docker's engine ID. The panel then:
  - checks the token, and burns it;
  - refuses a machine that's already a host, matched by Docker's engine ID (question 10);
  - creates a host record and a credential, `dac_<host id>.<32 random bytes>`, storing only its hash;
  - sends the credential back as the first message.
- **The agent saves the credential** in `/state/agent.json` (mode 0600) and uses it on every later connection (question 2). A restarted agent needs no token.
- **"Waiting for nas-02 to connect…"** turns into the new row through the `hosts` live topic.
- **Joins and revokes go in the activity log** (type Hosts): "Added host" with the name, "Revoked host", and "Renamed host".

**Revoking.**
- **Revoke… opens the board's Revoke dialog, then Confirm it's you** (question 12).
- **The panel deletes the record and closes the link,** and the credential stops working.
- **A revoked agent** logs "This agent was revoked from the panel" and retries every 30 minutes. That way a `--restart unless-stopped` container doesn't spin.
- **Containers on that machine keep running.**

**Host status.**
- **Online:** connected.
- **Reconnecting:** the link dropped less than 5 minutes ago.
- **Offline:** 5 minutes or more. Docklet writes a system activity entry "Agent offline: pi-garage (no heartbeat for 5 min)" and sends a warning notification. "Agent back online" follows when it returns. The 5 minutes come from the Activity log board (question 5).
- **The local host is always Online, or Docker unreachable,** as today.

**Last known state (States board, question 4).**
- **While a remote host is online,** the panel keeps its last successful answer to a few list reads:
  - containers, images, volumes, networks;
  - `/status`, `/attention`.
- **When it's offline,** those reads return the kept answer with `Docklet-Offline-Since`. Pages show the amber banner ("pi-garage is offline. Last seen 3 days ago. Showing its last known state; actions are paused.", with Troubleshoot) over the list, dimmed, with actions disabled.
- **Anything else** answers `agent_offline`.
- **The cache is memory only.** After a panel restart, an offline host shows the banner with no list.

**Agent mode.**
- **Command:** `docklet agent --panel <url> [--token <t>] [--name <n>]`, or `DOCKLET_PANEL`, `DOCKLET_TOKEN` and `DOCKLET_NAME`.
- **The same image and binary as the panel.** Remote agents get every agent feature: Files, Run, metrics and notices.
- **Its settings come from its own mounts:**
  - `/srv` mounted: a host folder `srv` and the stacks folder `/srv/stacks`. `DOCKLET_ROOTS` and `DOCKLET_STACKS` override them.
  - `/var/lib/docker/volumes`: volume browsing.
  - `/proc` at `/host/proc` and `/var/lib/docker` at `/host/docker-root`: machine figures, as in M4.
- **No listening port, no UI, no state beyond the credential.**
- **The agent sends its version on connect.** The panel refuses one with an older protocol, with a message saying which image to pull.

**The join command (board 14).**
- **The panel address** is General's Public URL when it's set. Otherwise it's the address the browser is using. When that's `localhost` or `127.0.0.1`, an amber note says another machine can't reach it and links to General.
- **The image** is `ghcr.io/dandylake/docklet:<panel version>`, so agent and panel match; `:latest` for a development build. `DOCKLET_AGENT_IMAGE` overrides it for your own registry (question 7).
- **Mounts:** the board's three (docker.sock required, volumes, `/srv`), plus "machine figures" (question 6). A volume `docklet-agent:/state` for the credential is always added (question 2).
- **The command updates as you type the name or change a mount,** with Copy, and the token's countdown. Cancel invalidates the token.

**Names.**
- **A host's id** is random (`h7k2m9xq`) and appears in URLs, so renaming breaks no links.
- **Its name** is what you typed at Add host. The local host's name is Docker's host name until you rename it.
- **Renaming the local host doesn't change General's display name.** That one names the panel (question 13).

**Files across hosts (question 9).**
- **The Locations panel** lists the current host's locations. Other hosts sit below as rows ("nas-01 · Remote · 6 locations ›") that open their locations, as on board 08.
- **Copy and paste, and Move to…, work between hosts.**
  - The panel runs these as a job. It reads a tar from the source agent (`GET /fs/download?format=tar`) and streams it into the target agent (`POST /fs/untar`), with the same conflict rules (Ask, Skip, Overwrite). A move then deletes the source.
  - Progress and the activity entry are as for copies on one host.
- **The clipboard** remembers the host along with the location.

**Watching hosts that come and go.**
- **The registry notifies** when hosts are added, removed or change status.
- **Notices** (needs attention, "unhealthy", "OOM") start and stop following each host as it connects and drops, resuming from the last one seen.
- **Live topics** for a host that drops send `resync`, as Docker-unreachable does today.

## 3. API routes for milestone 5

All on the panel. Browser routes need sign-in, and state-changing ones need the `X-Docklet` header as before.

| Route | Method | Purpose |
| --- | --- | --- |
| `/api/hosts` | GET | Gains status (online, reconnecting, offline), connected since, latency, last seen, joined, versions, update available, containers, CPU and memory |
| `/api/hosts` | POST | Create a join token: `{name, mounts}` → token, expiry, command |
| `/api/hosts/joins/{id}` | DELETE | Cancel a waiting join |
| `/api/hosts/{id}` | PATCH | Rename `{name}` |
| `/api/hosts/{id}` | DELETE | Revoke; needs a fresh password check (Confirm it's you) |
| `/api/agent/connect` | GET (WebSocket) | The agent link. Authenticated by join token or agent credential, not a cookie. Failures count toward the sign-in throttle |
| `/api/hosts/{host}/fs/transfer` | POST | Copy or move to another host: `{t, dir, names, to: {host, t, dir}, conflict, move}` → a job |

The agent gains `POST /fs/untar`, a tar stream written into a folder with the conflict rules.

Live topic `hosts` carries added, removed, renamed and status changes.

## 4. Screens and components

**Settings · Hosts (board 14).**
- **Header:** "Machines this panel manages. Remote machines run a small agent that connects out to <panel address>.", with Add host, which reads Cancel while the panel is open.
- **The Add host panel:**
  - the host name;
  - the mounts, with docker.sock ticked and fixed;
  - "Run this on the new machine" with the command and Copy;
  - "Single-use token · expires in 29:41";
  - the waiting line, turning green with "nas-02 joined" when the agent connects.
- **The table:** Host (name, and "This machine · built-in agent" or "Remote agent · joined 18 Nov"), Status, Connection ("Local", "Connected 6d · 18 ms" or "Last seen 3 days ago"), Docker, Agent (with "Update available" when older than the panel), Containers, CPU · Mem, then Rename and Revoke….
- **Rename** edits the name in the row.
- **The three facts** along the bottom, as on the board.

**Revoke host (Dialogs board).** As designed: "Revoke pi-garage?" with the board's text, Cancel and a red Revoke. Confirm it's you follows.

**Host switcher (no board, question 3).**
- **One host:** the plain label, as today (spec decision).
- **Two or more:** the host name on the dashboard strip, and on each page's subtitle, opens a menu. The menu lists:
  - each host with its status dot, Local or Remote, and container count;
  - All hosts, on the dashboard and Containers.
- **The choice is global and remembered per browser.**
- **Links carry `?host=<id>`,** so a container's page or a Files location opens on the right host from anywhere, notifications included.

**All hosts (no board, question 3).**
- **Dashboard:** one compact host strip per host (running, needs attention, stopped, CPU, memory, disk free), with offline hosts dimmed and their last-seen time. Below it, Needs attention merged across hosts with a Host column. Each strip opens that host's dashboard.
- **Containers:** grouped by host, then by Compose project.
- **Images, Volumes, Networks and Files** stay one host at a time.

**Remote host offline (States board).** The amber banner over the dimmed last known list, on every host-scoped page. Troubleshoot opens a short note:
- the agent reconnects on its own;
- if it doesn't, check the machine is on, and that `docker ps` shows `docklet-agent` running;
- `docker logs docklet-agent` says why.

**Elsewhere:**
- the Settings menu enables Hosts;
- About's Hosts row counts them all, as today;
- the Activity log's Hosts filter gets entries;
- the Run dialog says which host it runs on when there's more than one.

## 5. Build order

Each step ends with tests passing and a conventional commit.

1. `feat(tunnel): websocket and http/2 agent link`. `internal/tunnel` with both ends. Tests:
   - framing, masking, ping and close against a reference handshake;
   - 100 concurrent requests and a slow reader that doesn't stall a fast one;
   - a 1 GB stream;
   - the link dropping mid-request.
2. `feat(hosts): host records and join tokens`. The state, the registry gaining Remove, Rename and notifications. Tests:
   - tokens single use, expiring at 30 minutes, stored hashed;
   - credentials hashed;
   - revoke removes everything.
3. `feat(server): agent connect and remote hosts`. `/api/agent/connect`, statuses, latency, offline after 5 minutes with its activity entry and notification, the `hosts` topic, notices following hosts as they come and go. Tests:
   - join with a good, used, expired and wrong token;
   - the same engine refused twice;
   - reconnect with the credential;
   - revoke closing the link;
   - Reconnecting then Offline on a fake clock.
4. `feat(agent): agent mode`. `docklet agent`, flags and env, the credential file, backoff, the revoked state, roots and stacks from the mounts. Tests: a panel and an agent in one test, joining, then serving `/status`, Files and logs through the link.
5. `feat(server): hosts admin and last known state`. The hosts routes and the kept list answers for offline hosts. Tests: rename and revoke in the activity log, revoke needing the password, a kept list served with `Docklet-Offline-Since`.
6. `feat(web): settings hosts`. Board 14, Add host, Rename, Revoke host and Confirm it's you. Check against board 14.
7. `feat(web): host switcher`. The switcher, `?host=` in links and notifications, per-host pages.
8. `feat(web): remote host offline`. The banner, dimmed lists and paused actions. Check against the States board.
9. `feat(web): all hosts`. The All hosts dashboard and Containers.
10. `feat(files): files across hosts`. Remote hosts in Locations, `/fs/untar`, the transfer job, the clipboard across hosts. Tests: copy and move between two agents, conflicts, a move deleting only after the copy finished.
11. `docs: adding hosts`. README: adding a host, what the agent can do, upgrading agents, revoking, running the panel behind HTTPS for remote agents.
12. `test: a full run of the done criteria` (section 6), recording differences in `docs/design-diff.md`.

## 6. Checking the done criteria

On your Docker, with the `docklet:m5` image and throwaway `docklet-test-*` names. The second machine is a Docker-in-Docker engine (`docklet-test-nas`), so it has its own containers, volumes and disk, and nothing touches yours.

1. **Join:** on Settings · Hosts, add `docklet-test-nas`, copy the command, and run it against the second engine with the panel's address. The row appears Online within seconds, with its Docker version, agent version and containers.
2. **Browse its files** (the done criterion):
   - list `/srv` and a volume;
   - open and save a file in the editor;
   - upload 200 MB;
   - download a folder.
3. **Use it like the local host:**
   - its containers, logs, console and stats;
   - its dashboard against `docker stats` on that engine;
   - Run a Compose file there;
   - prune there.
4. **Across hosts:** copy a folder from the local host to the remote one and back, and move a file between them.
5. **Switcher and All hosts:** both hosts on the All hosts dashboard and Containers. Links from notifications and the activity log open the right host.
6. **Offline:**
   - stop the agent: Reconnecting, then Offline after 5 minutes, with the activity entry and notification, the banner and the last known lists;
   - start it again: Online, and "Agent back online";
   - restart the panel: the agent reconnects by itself.
7. **Behind HTTPS:** with `deploy/compose.https.yml`, the agent connects over `wss://` through Caddy. Logs and an upload still stream.
8. **Revoke:** Revoke… with the password. The row goes, the agent logs that it was revoked, and its containers keep running. The old token doesn't work again.
9. Clean up every `docklet-test-*` container, volume, network and image, and the Docker-in-Docker image.

**Run of the done criteria, 5–6 Dec 2026**, on Docker Desktop (Engine 29.4) with the `docklet:m5` image. The panel ran as `docklet-test-panel`. The second machine was `docklet-test-nas`, a `docker:29-dind` engine (29.10) with its own containers, a Compose project and a volume.
- **Join:** the command from Add host, run on the second engine, joined in 0.6 s. The row showed Online with Docker 29.10.1, the agent's version and 5 containers.
  - The first try used `127.0.0.1` because Public URL wasn't set. Add host had warned, as designed.
  - The agent container showed unhealthy: the image's health check asked for `/api/health`, which an agent doesn't serve. Fixed in 7b08e49, with a heartbeat file while connected.
  - Once the host had joined, the name field said "There's already a host called docklet-test-nas". Fixed in ad982a1.
- **Files** (the done criterion): listed `/srv` and the volume, edited and saved a file, uploaded 200 MB with a matching checksum, and downloaded a folder as .tar.
- **Using the host:** logs, a console, stats, a Compose deploy and a prune all worked there. Its dashboard matched `docker stats` on that engine.
- **Across hosts:**
  - Copied a folder from the local host to the remote one and back. Copying again asked about the names already there (409), and Replace overwrote them.
  - Moved a file each way, and copied from a remote volume into a local folder.
- **All hosts:** both hosts on the dashboard and Containers. A notification's View logs opened the remote container with `?host=`.
  - Host notices had View logs and "On nas-02.", and "back online" was a warning. Fixed in ead7769 and 23ab717: offline offers Troubleshoot, and back online is a success.
  - The Activity log has no links (see design-diff), so there was nothing to follow there.
- **Offline:**
  - Stopped the agent: reconnecting after 1 s, offline at 5 min 9 s, with "Agent offline" ("No heartbeat for 5 min.") in the activity log, the notification, the banner, dimmed lists, and 503 for actions.
  - Started it again: online in 1 s, with "Agent back online".
  - Restarted the panel: the agent was back in about 3 s.
  - Recreated the agent without `--token`: it reconnected with its saved credential and showed healthy.
- **Behind HTTPS:** Caddy with the repository's `deploy/Caddyfile` and `tls internal`, `DOCKLET_TRUSTED_PROXIES` set to Caddy, and Public URL `https://panel.docklet.test`.
  - The agent connected over `wss://` with Caddy's root certificate in `DOCKLET_PANEL_CA`. It joined in 0.6 s, and the panel logged it as joined from the second machine's own address, passed on by the trusted proxy.
  - Through Caddy, a container's logs followed live (tick 10 to tick 14 in 4 s), and a 200 MB upload arrived with a matching checksum.
  - An agent only sends its credential to the address it joined, so moving the panel means adding each host again. The README now says so, and how to copy out Caddy's CA certificate (4f6f985).
- **Revoke:**
  - A wrong password was refused, both in the dialog and on the API (401). The right one removed the row. The agent logged "This agent was revoked from the panel", and the second engine's containers kept running.
  - The saved credential, put back, was refused as revoked. The join token, tried again, was refused as not valid.
  - The failed password check was logged as "unknown"; it's now `admin` (996cbf0).
  - A revoked agent that restarted said it had never joined and exited over and over; with the join command's spent token it blamed the token. It now says it was revoked and waits (7185e7b).
  - A clean close from the panel had logged `err=<nil>` (83506d8).
- Cleanup: every `docklet-test-*` container and volume (with the containers' anonymous ones), the network and the `docker:29-dind` image were removed. `docklet:m5` stays, like the earlier milestones' images, and so does `caddy:2-alpine`, which was there before the run.

## 7. Open questions

Each has the default I'll build unless you say otherwise.

1. **How to build the agent link.** The spec settles on one multiplexed WebSocket per agent, but not what runs inside it.
   - **Default:** HTTP/2 over a small hand-written WebSocket, both from Go's standard library. HTTP/2 already has multiplexing, flow control and streaming, and the agent keeps serving its existing handler unchanged.
   - The alternatives are `golang.org/x/net` for the WebSocket and HTTP/2 pieces (one new dependency, same design), or a custom stream protocol (more code and more to get wrong).
2. **Where the agent keeps its credential.** The board's command mounts no state. A recreated agent container (to upgrade it, say) would lose its credential and need a new join.
   - **Default:** the command adds `-v docklet-agent:/state`. Upgrading is then pull and recreate with the same command minus `--token`.
   - The alternative is to re-join on every recreate.
3. **The switcher and All hosts have no design.**
   - **Default:** section 4. The host name you already see becomes the menu once there are two hosts. All hosts covers the dashboard and Containers only.
   - Draw them first if you'd rather. Steps 7 and 9 would wait for the boards.
4. **"A dimmed last-known list"** (States board) needs the panel to keep each remote host's lists.
   - **Default:** kept in memory for containers, images, volumes, networks, status and needs attention. They're gone after a panel restart.
   - The alternative is to write them to the state folder, the same open question the spec has for metrics and events.
5. **When Reconnecting becomes Offline.**
   - **Default:** 5 minutes without the link, as in the Activity log board's "no heartbeat for 5 min". The activity entry and notification come then, not on every brief drop.
6. **Mounts in the command.** The board offers docker.sock, Docker's volumes folder and `/srv`. M4's dashboard figures need `/proc` and `/var/lib/docker` read-only too.
   - **Default:** a fourth row, "/proc, /var/lib/docker (read-only): machine CPU, network and disk figures", ticked.
7. **The image in the command.**
   - **Default:** the panel's own version tag, so agent and panel always match; `latest` for development builds. `DOCKLET_AGENT_IMAGE` overrides it.
   - An agent older than the panel shows "Update available" (board 14). Docklet never updates agents itself, just as it never updates itself.
8. **A panel without Docker** (spec: "the panel can also run without the socket on a separate small server").
   - **Default:** `DOCKLET_LOCAL_AGENT=off` leaves out the built-in agent, so a panel with only remote hosts shows no "Can't reach Docker" for itself. Unset, the local host stays, as today.
9. **Copy and move across hosts.** The spec lists it; M2 built it for one host.
   - **Default:** in M5, as section 2 describes.
   - It could also wait for a later step. Each host's Files would work, but nothing would move between them.
10. **The same machine joined twice** (say, an agent on the panel's own machine).
    - **Default:** refused, by Docker's engine ID, with "This machine is already a host: homelab-01."
11. **A panel on self-signed HTTPS** (Caddy's `tls internal`). The agent checks the certificate like any client, so it would refuse.
    - **Default:** `DOCKLET_PANEL_CA=/path/to/ca.pem` adds a trusted certificate. There's no "skip checks" switch, since the link carries root on every host.
12. **Revoking needs the password** (spec: Confirm it's you before revoking a host). The board's Revoke dialog has no password field.
    - **Default:** the board's dialog first, then Confirm it's you, as with turning 2FA off.
13. **Renaming the local host vs. General's display name.**
    - **Default:** separate. The display name names the panel (tab title, sign-in page). Host names name machines.

## 8. Assumptions

- **One admin and one set of settings,** as before. Every host is managed by whoever signs in to the panel.
- **The panel is the only thing that needs to be reachable.** Agents dial out, and the browser never talks to an agent.
- **Anyone who can sign in has root on every connected machine** (spec's security model). The Hosts page and README say so where agents are added.
- **Header search stays disabled.** No milestone in the spec's table includes it. It's its own step after M5.
- **The spec's remaining open questions stay out:**
  - metrics and events kept across restarts;
  - notifications outside the app;
  - image update checks.
- **Agents keep their own metrics and events** in memory, like the built-in one, so a restarted agent starts its history over.
- **Docker Desktop.** The second machine in section 6 is Docker-in-Docker on the same computer. A real second machine works the same way: the panel only sees the agent's link.
- **Design differences** go in `docs/design-diff.md` as before.
