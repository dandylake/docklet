# Docklet: milestone 1 plan

Scope: milestone 1 ("Core") from the spec's Handoff section. Boards: Setup, Sign in, Containers, Container detail, Images, Volumes, Networks, plus the parts of Dialogs, States and Settings · Security that these screens use.

Status: approved 3 Dec 2026. Section 7 records the answers to the open questions.

## 1. Repo layout

```
docklet/
├── cmd/docklet/            main.go: `docklet` (panel), `docklet reset-2fa`, `docklet agent` (stub until M5)
├── internal/
│   ├── config/             env parsing and validation (DOCKLET_*, DOCKER_HOST; DOCKLET_EMAIL added for preset installs)
│   ├── state/              JSON state file in DOCKLET_STATE: atomic write, file lock, reload on change
│   ├── secretbox/          AES-256-GCM with keys derived from DOCKLET_SECRET (HKDF): TOTP secrets, cookie signing
│   ├── clientip/           trusted proxies: client IP and scheme from X-Forwarded-For, CF-Connecting-IP, X-Forwarded-Proto
│   ├── auth/               setup code, Argon2id passwords, sessions, signed cookies, TOTP, recovery codes,
│   │                       remembered devices, login throttle
│   ├── activity/           capped JSON-lines writer (M1 writes auth events only; the viewer is M3)
│   ├── docker/             minimal Engine API client over the Unix socket, log demuxer, event stream
│   │   └── fakedocker/     fake Engine API on a Unix socket, seeded with the boards' sample data (tests and dev)
│   ├── agent/              the agent API as an http.Handler: passthrough, container summaries, logs, exec, stats, events
│   ├── hosts/              host registry: host id → http.RoundTripper to that host's agent ("local" is in-process)
│   ├── stream/             SSE hub: per-tab streams, topics, event ids, replay buffer, keep-alive
│   ├── live/               topic producers: container changes, stats, logs, host status (ref-counted by subscribers)
│   └── server/             routes, middleware (auth, X-Docklet check, security headers), handlers
├── web/
│   ├── embed.go            //go:embed dist → served by the Go binary
│   ├── index.html, vite.config.ts, package.json, tsconfig.json
│   ├── public/             favicon (fonts come from @fontsource packages, bundled by Vite)
│   └── src/
│       ├── main.tsx, app.tsx, router.ts
│       ├── lib/            api.ts (fetch + X-Docklet + 401 handling), stream.ts (SSE client), format.ts, store.ts
│       ├── styles/         tokens.css, base.css (shell, scrollbars, checkboxes, focus), components.css
│       ├── components/     shared components (section 4)
│       └── pages/          setup/, signin/, containers/, container/, images/, volumes/, networks/, settings/
├── deploy/                 Caddyfile and compose override for testing behind HTTPS
├── docs/                   SPEC.md, PLAN.md, design/, design-diff.md
├── Dockerfile, docker-compose.yml, Makefile
```

**Third-party code.** Go: `golang.org/x/crypto/argon2` for Argon2id and `rsc.io/qr` for the 2FA QR code; everything else is the standard library. Frontend: `preact`, `@preact/signals`, `vite`, `@preact/preset-vite`, `typescript`, and `vitest` for tests. Fonts are self-hosted (`@fontsource/inter`, `@fontsource/jetbrains-mono`, bundled into the build) so a LAN-only install works offline.

## 2. How the pieces fit

**The local host is just another agent.** The agent API is a plain `http.Handler`. The panel reaches every host through an `http.RoundTripper` from the host registry. For `local` that transport calls the handler in-process; in M5 a second transport carries the same requests over the agent's WebSocket. Panel handlers never touch the Docker client directly, so single-host and multi-host share one path from day one.

```
browser ── /api/hosts/{host}/… ──► server ──► hosts.Transport(host) ──► agent.Handler ──► docker (unix socket)
browser ◄── /api/stream (SSE) ◄── stream hub ◄── live producers ──► hosts.Transport(host) (stats, logs, events)
```

**Auth.**
- Setup code: 8 characters from an unambiguous alphabet, printed once as `Setup code: K7QP-3MZD`, valid for 1 hour or until setup finishes. Code checks count toward the login throttle.
- Passwords: Argon2id with per-password salt; 12 characters minimum.
- Sessions: random id in a cookie signed with HMAC-SHA256; HttpOnly, SameSite=Strict, Secure when the request came over HTTPS directly or through a trusted proxy. Server-side session list in the state file. Sessions expire after 7 days without use, as the Settings board says.
- 2FA: TOTP (SHA-1, 6 digits, 30 s, ±1 step, no code reuse). The secret is encrypted with a key derived from DOCKLET_SECRET. 10 recovery codes, stored as hashes, each usable once.
- Remember this device: a separate signed cookie for 30 days, listed per session and revoked when 2FA or the password changes.
- Throttle per client IP: 5 free failures, then a doubling wait (1 s, 2 s, 4 s …) returned as 429 with Retry-After; the 10th failure locks the IP for 15 minutes. Password, 2FA code, recovery code and setup code failures all count. A success resets the count.
- Every state-changing request needs the `X-Docklet` header. Failed and successful sign-ins, lockouts and `reset-2fa` go to the activity log.
- Secrets never reach logs: request logging omits bodies, and the Authorization and Cookie headers are dropped.

**SSE.** One `EventSource` per tab on `/api/stream`. The first event carries the stream id. Event ids are `<stream>.<seq>`, so a reconnect's `Last-Event-ID` names both the stream and the last event seen. The hub keeps a disconnected stream, its subscriptions and its last 1,000 events for 2 minutes. A reconnect inside that window replays what was missed; after it, the client gets a `reset` event, then resubscribes and refetches. A keep-alive comment goes out every 20 s. Responses set `Cache-Control: no-cache, no-transform` and `X-Accel-Buffering: no`, and are never compressed.

## 3. API routes for milestone 1

Public:

| Route | Method | Purpose |
| --- | --- | --- |
| `/api/setup` | GET | `{needsSetup, hostName}` for the setup and sign-in screens |
| `/api/setup` | POST | `{code}` checks the code (step 1); `{code, email, password}` creates the admin and signs in (step 2) |
| `/api/login` | POST | `{email, password}` → `ok`, or `2fa` with a 5-minute pending-login cookie |
| `/api/2fa/verify` | POST | `{code}` or `{recoveryCode}`, plus `remember` → completes sign-in |
| `/api/logout` | POST | Ends this session |
| `/api/session` | GET | Signed-in state, email, 2FA on or off |

Signed in:

| Route | Method | Purpose |
| --- | --- | --- |
| `/api/2fa/setup` | POST | Starts enrolment: secret, `otpauth://` URL, QR as SVG |
| `/api/2fa/setup/confirm` | POST | `{code}` → turns 2FA on, returns 10 recovery codes (not in the spec's table; added) |
| `/api/2fa/disable` | POST | `{password}` |
| `/api/2fa/recovery` | POST | `{password}` → 10 new codes |
| `/api/password` | POST | `{current, new}`; signs out other sessions (only if Settings · Security is in M1, see Q3) |
| `/api/sessions` | GET, DELETE | List; sign out all others |
| `/api/sessions/{id}` | DELETE | Sign out one |
| `/api/hosts` | GET | Read-only in M1: `local` with name, status and Docker version |
| `/api/stream` | GET | SSE stream |
| `/api/stream/subscriptions` | POST | `{stream, add: [topics], remove: [topics]}` |

Host-scoped, under `/api/hosts/{host}`:

| Route | Method | Purpose |
| --- | --- | --- |
| `/docker/*` | any | Engine API passthrough; upgrade and hijack requests are refused |
| `/containers` | GET | Container list joined with the inspect fields the list needs: restart count, OOM-killed, exit code, health, memory limit, restart policy (not in the spec's table; added) |
| `/containers/{id}/logs` | GET | Plain-text demultiplexed logs: `tail`, `follow`, `timestamps`, `stdout`, `stderr`, `download` |
| `/containers/{id}/exec` | POST | `{cmd, user, dir}`; runs `sh -c cmd`, 2-minute limit. The response streams NDJSON (output chunks, keep-alives, then `{exit}`), so a proxy that cuts silent responses doesn't kill a slow command |
| `/containers/{id}/stats` | GET | NDJSON stream of computed samples: CPU as share of the machine, memory and limit, network and block I/O |

Start, stop, restart, remove, and the image, volume and network actions go through the passthrough.

SSE topics:

| Topic | Carries | Producer runs while |
| --- | --- | --- |
| `host/{host}` | Docker reachable or not, error text, version | always |
| `events/{host}` | Docker events for containers, images, volumes and networks (`{type, action, id, name}`); each page refetches its list, debounced | subscribed |
| `stats/{host}` | CPU and memory for every running container, every 2 s | subscribed |
| `stats/{host}/{id}` | one container's full sample, every 2 s | subscribed |
| `logs/{host}/{id}?tail=500&n=…` | log lines with stream and timestamp; follows the container across restarts (`ended`, `resumed`). `n` is a per-viewer nonce so each viewer gets its own initial tail | subscribed |

## 4. Shared components

Built once in `web/src/components/` and used by every page:

- **AppShell and Header**: fixed header with logo, page tabs, search, Run…, settings; content area scrolls; the page itself never scrolls.
- **Button**: secondary (32 px, `#26282D`), row (26–28 px outlined), primary (blue, dialog confirms only), danger (red), link-style, disabled.
- **Form fields**: TextInput, PasswordInput, Select, Textarea, Checkbox (custom 16 px), Field wrapper with label, hint and inline error; CodeInput (6 boxes, paste fills all); StrengthMeter.
- **SegmentedControl**: with optional counts (state filters, Project/None, stdout/stderr).
- **FilterBox**: the search-shaped filter input.
- **Table**: pinned header, row hover, selection with select-all, group rows (collapsible), horizontal scroll on narrow screens, skeleton rows only after 300 ms, empty and no-match states.
- **SelectionBar**: "N selected", actions, Clear selection.
- **SidePanel**: the Inspect panel (title, subtitle, close, fact rows, sections).
- **Dialog** and **ConfirmDialog**: title, optional status pill, body, footer; red confirm for destructive actions; Esc and focus trap.
- **Toasts**: bottom right, newest on top, at most 4 then "N more"; success and info close after 5 s, errors and warnings stay; optional progress bar and action.
- **Tabs**: text with 2 px blue underline.
- **Status**: StatusDot plus word, Pill, container Chip (dimmed when stopped).
- **Menu**: the ⋯ row menu.
- **EmptyState** and **ProblemState**: icon, title, text, action; Docker unreachable with checklist and retry countdown.
- **Sparkline chart**: the SVG area chart on the Stats tab, with an optional limit line.
- **Logo** and **icons**: the "Prompt" icon and the boards' inline SVG icons.

## 5. Build order

Each step ends with tests passing and a conventional commit.

1. `chore: scaffold repo` — git init, Go module, Vite + Preact + TS skeleton, embed, Makefile, this plan.
2. `feat(config): env config and HTTP server` — config, static serving, security headers, request logging without secrets, `clientip` with trusted proxies. Tests: proxy headers honoured only from trusted CIDRs.
3. `feat(state): state file and secret box` — atomic JSON, random DOCKLET_SECRET when unset, AES-GCM.
4. `feat(auth): setup code, passwords, sessions, throttle` — tests: code expiry and single use, wrong code throttled, lockout after 10, backoff after 5, Secure flag via trusted proxy only, X-Docklet required.
5. (committed together with step 4) `feat(auth): TOTP 2FA, recovery codes, remembered devices, reset-2fa` — tests: RFC 6238 vectors, window and replay, recovery single use, remember cookie skips the code, 2FA change revokes remembered devices and other sessions, secret encrypted at rest.
6. `feat(stream): SSE hub` — tests: keep-alive, topic filtering, reconnect with Last-Event-ID replays missed events, expired stream gets `reset`.
7. `feat(docker): Unix socket client and fake engine` — tests against the fake: list, inspect, log demux, events.
8. `feat(agent): local agent and host registry` — passthrough, container summaries, logs, exec, stats, events; live producers for the topics.
9. `feat(web): tokens, base styles, app shell, router, api and stream clients`.
10. `feat(web): shared components`.
11. `feat(web): setup and sign-in`, then a check against boards 10 and 11.
12. `feat(web): containers list`, then a check against board 02.
13. `feat(web): container detail` (logs, console, stats, details, sidebar), then a check against board 03.
14. `feat(web): images`, `feat(web): volumes`, `feat(web): networks`, each with a check against its board.
15. `feat(web): settings security` (only if Q3 is yes).
16. `build: Dockerfile, compose, proxy example` and a full run of the done criteria.

**Status, 3 Dec 2026:** all 16 steps are committed. The done criteria were run on Docker Engine 29.4 with the `docklet:m1` image and throwaway `docklet-test-*` containers:
- a fresh `docker compose up` printed the setup code;
- claiming, 2FA, sign-out and 2FA sign-in worked;
- the containers were listed; stop, start and restart worked;
- live logs followed, and console commands returned their output and exit codes;
- Images, Volumes and Networks listed;
- behind Caddy over HTTPS:
  - cookies were Secure, HttpOnly and SameSite=Strict;
  - the client IP came from the trusted proxy, and a spoofed header from an untrusted peer was ignored;
  - live logs streamed over SSE.

**Dashboard, 3 Dec 2026** (asked for after M1, ahead of M4): board 01 is built with host metrics, the event log, needs attention, disk usage and prune. Answers given: two read-only mounts for host figures; unused images split into dangling and tagged in the prune dialog; background jobs pulled forward from M3, with prune as the first job; Docker's events collapsed to one row per change. Known issue 1 (Top consumers columns) is fixed. Pulls (the Pull dialog and Pull newer) run as jobs too. Prune unused… on the Images and Volumes pages stays disabled.

Milestone 2 (Files) has its own plan: [PLAN-M2.md](PLAN-M2.md). Milestone 3 (Run and jobs): [PLAN-M3.md](PLAN-M3.md). Milestone 4 (Dashboard and settings): [PLAN-M4.md](PLAN-M4.md). Milestone 5 (Multi-host): [PLAN-M5.md](PLAN-M5.md). Milestone 6 (Run page and templates): [PLAN-M6.md](PLAN-M6.md). Milestone 7 (Phone layouts): [PLAN-M7.md](PLAN-M7.md). Search, its own step: [PLAN-SEARCH.md](PLAN-SEARCH.md).

After each screen I record the differences I kept in `docs/design-diff.md`, compared against a screenshot taken with the fake engine serving the boards' sample data.

## 6. Tooling and deployment

- **Makefile**: `make dev` runs the Go server with `go run` on :9000 and Vite on :5173, proxying `/api` (SSE included) to Go. `make build` builds the frontend, then a static Go binary. `make test` runs `go test ./...` and `vitest run`. `make dev-fake` points DOCKER_HOST at the fake engine.
- **Dockerfile**: Node stage builds `web/dist`, Go stage builds with `CGO_ENABLED=0`, final stage is Alpine with the binary as `/usr/local/bin/docklet`. Runs as root so it can reach the socket. The Docker CLI and Compose plugin join in M3, with the Run dialog.
- **docker-compose.yml**: the spec's example with `build: .` added. See Q8 about DOCKLET_PASSWORD.
- **Behind a proxy**: `deploy/` holds a Caddyfile and a compose override that puts Caddy with a local CA in front of Docklet, with DOCKLET_TRUSTED_PROXIES set to the compose network. I'll use it to check sign-in, Secure cookies, client IP and SSE over HTTPS.
- **Known issues in the mockups**: both are on boards outside M1 (Dashboard's Top consumers is M4, Files' Move to dialog is M2). I'll carry them into those milestones' plans; nothing in M1 copies them.

## 7. Decisions on open questions

Answered 3 Dec 2026: question 1 as below, the rest use the defaults.

1. **Email instead of username.** The Setup and Sign in boards' Username field becomes Email, and Security shows "Account <email>". Emails compare case-insensitively. DOCKLET_PASSWORD now needs DOCKLET_EMAIL too; Docklet refuses to start with one and not the other. The wrong-password message reads "Wrong email or password."
2. **Header items outside M1.** The header has Dashboard, Files, search and Run…, which come in later milestones. Default: show them as designed but disabled, with a "Coming in a later milestone" tooltip. After sign-in and setup, land on Containers; the last setup button reads "Go to containers".
3. **Settings · Security in M1.** Your list doesn't include it, but the README marks it "1 (sessions, 2FA)". Without it, 2FA can only be turned on during setup. Default: build the Settings shell with Password, Two-factor and Active sessions; connection checks and sign-in activity wait for M4. The Location column shows "—" since there's no GeoIP.
4. **Undesigned confirmations.** Removing an image, a volume or a network, and bulk-removing containers, have no dialog on the Dialogs board. Default: use the Remove container layout for all of them, with a sentence saying exactly what goes. Volumes add "Deletes its data permanently" in red. Bulk remove lists the containers and their volumes.
5. **The ⋯ menus.** Their contents aren't designed. Default for a container row: Restart, Details, Remove…. For the detail page: Remove…, Copy ID, Download logs.
6. **Actions whose backend comes later.** Default: Files and Browse (M2), Run… (M3), Download backup(s) (M2) and Prune unused… (M4) show disabled with a tooltip. Pull image works in M1 with live per-layer progress while the tab is open; "keeps going if closed" arrives with background jobs in M3. Volume sizes show "—" until you press Recalculate, which calls `/system/df` directly.
7. **Stats tab history.** The board shows the last hour, but per-container history isn't specified and the spec says to poll stats only while a view is open. Default: the charts fill from when you open the tab and keep up to an hour while it stays open, labelled "since opened". The alternative is an agent-side 1-hour ring per container, which means always polling.
8. **DOCKLET_PASSWORD in the compose example.** The spec's compose sets `DOCKLET_PASSWORD: change-me`, which skips setup and is shorter than the 12-character minimum. Your done criteria expect a setup code. Default: our compose leaves it commented out, and Docklet refuses to start if DOCKLET_PASSWORD is under 12 characters.
9. **"Usable from Compose projects"** on Create network has no clear Docker setting behind it, since Compose can use any existing network as external. Default: set `attachable` and add the `docklet.created` label, and nothing else.
10. **SPEC.md location.** It's at the repo root, but your brief and the spec's handoff say `docs/SPEC.md`. Default: move it to `docs/SPEC.md` in the first commit.

## 8. Assumptions

I'll go with these unless you say otherwise.

- **Testing against Docker.** Docker Engine 29.4 is reachable here. Unit tests use the fake engine so they run anywhere. I check each screen and the done criteria against the real engine, using throwaway containers named `docklet-test-*`. I won't touch your other containers.
- **States.** "Crash loop" is Docker's `restarting` state. "OOM killed" is an exited container with OOMKilled set. "Exited (N)" with N ≠ 0 is red and counts as needs attention. "Exited (0)" and "Created" count as Stopped. Paused counts as Running and shows "Paused" in amber.
- **Ports.** A published port links to the browser's current hostname on that port. Ports bound only to 127.0.0.1 show without a link.
- **Logs.** The "Last 500 lines" button opens a menu: 100, 500, 1,000, 5,000. The browser keeps at most 10,000 lines. Scrolling up pauses following; new lines wait until you resume.
- **Console.** The user picker defaults to the container's configured user, else root; the folder defaults to its working directory. Images without `sh` get a clear error.
- **Docker unreachable.** The States board's "Docker unreachable" panel replaces page content in M1, because every M1 page depends on Docker.
- **Copy.** Group rows say "1 needs attention", not the board's "1 need attention". The sign-in board's "Show wrong-password state" link is a canvas toggle and isn't built.
- **Serving path.** Docklet is served at the root of its host name, not under a sub-path.
- **Network origin.** Networks created in Docklet get a `docklet.created=true` label so the list can say "Created in Docklet".
