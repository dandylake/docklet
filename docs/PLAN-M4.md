# Docklet: milestone 4 plan

Scope: milestone 4 ("Dashboard and settings") from the spec's Handoff section: the metrics ring buffer, filtered events, needs attention, reclaimable space and prune, all settings pages, and the problem and empty states. Boards: Dashboard (01), Settings · Security (12), General (13) and About (16), Dialogs (17) and States (18).

Status: built, 5 Dec 2026, with the defaults in section 7. All 10 steps are committed; see "Run of the done criteria" at the end of section 6.

**Done when** (from the spec): the dashboard's figures match `docker stats` and `docker system df`, and the Docker-unreachable state appears when the socket is missing.

**Already built.** Most of this milestone's boards were pulled forward, so it's smaller than its scope line:
- **Dashboard (01), built 3 Dec 2026:**
  - the host strip and the metrics ring buffer (5-second samples for an hour, 1-minute averages for a day);
  - the usage chart, Top consumers, the collapsed event log and Needs attention;
  - Reclaimable space with Review and prune as a background job.
- **States (18):**
  - Docker unreachable on every page, with the checklist and the retry countdown;
  - Container can't be browsed, Drop to upload and the editor's limits, from M2;
  - empty and loading states, and notifications.
  - Remote host offline waits for M5.
- **Dialogs (17):** all built except Revoke host, which is M5's.

**What's left:**
- **Settings · General (13).** Nothing is built yet: no settings store, no `/api/settings`.
- **Settings · About (16):** versions, system facts, diagnostics, help links and licenses.
- **Settings · Security (12) leftovers:** "How you're connected" and "Recent sign-in activity" with Unlock IP.
- **The exposure warning bar** from the spec's security model. It isn't on any board.
- **Prune unused…** on the Images, Volumes and Networks pages, disabled since M1.
- **Settings applied everywhere:** Docklet's time zone and time format in every time shown; the display name; the Files and editor defaults.
- **A full run of the done criteria** on real Docker.

**What it switches on:** General and About in the Settings menu, and the three Prune unused… buttons. These are all disabled today with "Coming in a later milestone". Hosts stays dimmed until M5 (question 9).

## 1. Repo layout

New and changed parts only.

```
internal/
├── settings/               the General settings: defaults, validation, stored in state.json
├── state/                  State gains Settings
├── updates/                the daily release check against GitHub (question 1)
├── logring/                the last 1,000 log lines in memory, for diagnostics
├── server/settings.go      GET and PUT /api/settings
├── server/about.go         GET /api/about, GET /api/about/diagnostics, GET and POST /api/updates
├── server/connection.go    GET /api/connection: the "How you're connected" checks
├── server/lockouts.go      GET /api/lockouts, DELETE /api/lockouts/{ip}
└── version/                gains Commit and Date, set at build time
web/src/
├── lib/settings.ts         the settings signal, loaded after sign-in
├── lib/format.ts           every time through Docklet's time zone and time format
├── pages/settings/General.tsx, About.tsx
├── pages/settings/Connection.tsx, SignIns.tsx   the two new Security sections
└── components/ExposureBar.tsx
```

**Third-party code.** None added. The About page's license list covers what already ships (question 13).

## 2. How the pieces fit

**Settings store.**
- Settings live in `state.json` next to the admin account, under `settings`. They use the same file lock and the same atomic writes, and stay in one file to back up.
- A missing field means its default, so older state files read fine and new settings need no migration.
- `PUT /api/settings` takes the whole object. It validates every field and writes all of them or none, then logs "Changed settings" (type Settings) with the names of the fields that changed, never their values.
- Only the panel reads settings. Agents don't need them: the editor limit travels with each request (below), and times are formatted in the browser. So M5's remote agents need nothing pushed to them.

**The fields (board 13).**

| Field | Default | Used by |
| --- | --- | --- |
| Display name | the local Docker's name (`homelab-01`) | browser tab title, sign-in page (question 8) |
| Public URL | empty | agent join commands in M5; About and diagnostics |
| Time zone | the browser's own | every time shown (question 2) |
| Time format | 24-hour | every time shown |
| Show hidden files | off | Files' starting view (question 4) |
| Open text files in the editor | on | double-click in Files |
| Confirm before overwriting | on | uploads, paste and extract (question 5) |
| Largest file the editor opens | 5 MB, or `DOCKLET_MAX_EDIT_MB` | the editor (question 3) |
| Folder download format | zip | folder and multi-file downloads |
| Check daily for new releases | on | the update check (question 1) |

**Times.**
- `lib/format.ts` formats every time with `Intl.DateTimeFormat`, in the chosen zone and format. That covers logs, the event list, the activity log, sessions, file times and the editor's status bar.
- "Today" and "Yesterday" are worked out in that zone too, so a browser in another zone sees the same day boundaries as the server's admin.
- With "browser's own" selected, nothing changes from today.

**The editor limit.**
- The browser adds `max=<bytes>` to `/fs/read`. The agent uses the smaller of that and a hard cap of 50 MB, the largest choice on the board.
- `DOCKLET_MAX_EDIT_MB` stays as it is (question 3).
- The States board's too-large message then reads "change in Settings → General", as designed.

**Update check (question 1).**
- Once a day, and when you press Check now, the panel asks GitHub's releases API for the latest release of `dandylake/docklet`.
- It compares that with its own version. A development build (`v0.2.0-3-gabc123-dirty`) compares by its last tag and says it's a development build.
- The result is kept in memory with the time it was checked: Up to date, Update available (with the version and a link to its release notes), or Couldn't check (with the reason).
- Nothing else is sent. With the check turned off, Docklet makes no outside requests of its own; image pulls are Docker's, when you ask for them.
- Docklet never updates itself: the Updates line says so, as on the board.

**Version facts.** `internal/version` gains `Commit` and `Date`, set by the Makefile, the Dockerfile and the release workflow. About then shows "build a1c9e04 · released 1 Dec 2026". A build without them shows "development build".

**About (board 16).**
- **System:**
  - panel uptime;
  - Docker Engine and API version, from the local agent's `/version`;
  - the bundled Docker CLI and Compose versions, from `docker version --format` and `docker compose version --short` through `internal/cli`;
  - Go runtime and platform;
  - the state folder and its size;
  - file roots, the stacks folder, and the number of hosts with how many are online.
- **Copy system info** copies those rows as plain text.
- **Download diagnostics (question 6)** is one plain-text file, so you can read everything before attaching it to an issue. It contains:
  - the system rows and the update status;
  - the settings;
  - the names of the `DOCKLET_*` and `DOCKER_HOST` variables that are set, without their values;
  - the last 1,000 lines of Docklet's own log, from `internal/logring`.

  It never includes the password hash, the TOTP secret, recovery codes, session tokens, the cookie key or any environment value. A test builds a state with known secrets and checks that none of them appear in the file.
- **Help links** go to GitHub:
  - Exposure guide: the README's HTTPS section;
  - Upgrading: the README's Upgrade section;
  - Report a problem: a new issue;
  - Source code: the repository;
  - Release notes: this version's release;
  - Documentation: the README.
- **Licenses** list what ships (question 13). The board's "[YOUR LICENSE]" reads Apache-2.0.

**How you're connected (board 12).** `GET /api/connection` answers for the request it was asked in.
- The headline: the URL as the browser reached it, the client IP, and "via trusted proxy <ip>" when one forwarded it.
- **Four checks, each with a one-line fix:**
  - **HTTPS:** green when the request arrived over HTTPS (directly or through a trusted proxy). Otherwise amber, and red when the client IP is public.
  - **Trusted proxy:** green when the request came through one in `DOCKLET_TRUSTED_PROXIES`. Info ("Not used") when there's no proxy. Amber when forwarding headers came from an untrusted address, since they're being ignored.
  - **Two-factor:** green when on, amber when off.
  - **Port published:**
    - Docklet inspects its own container's port bindings.
    - Amber when its port is published on all interfaces while you're reaching it through a proxy (the board's "Port 9000 is published").
    - Green when it's bound to 127.0.0.1 or not published.
    - "Can't tell" when Docklet isn't in a container.

**Recent sign-in activity (board 12).**
- The last 5 Sign-in entries from the activity log: Signed in (green), Failed (amber), Locked (red), with time, IP and detail. "Full activity log →" opens the log filtered to Sign-in.
- **Unlock IP** shows on Locked entries whose IP is still locked. It calls `DELETE /api/lockouts/{ip}` (the throttle already has `Unlock`) and logs "Unlocked IP" (type Settings).
- The note under the list, "After 5 failed attempts an IP is slowed down; after 10 it's locked for 15 minutes.", matches the throttle's real numbers.

**Exposure warning bar (question 7).** The spec asks for a dismissible warning when Docklet is reached over plain HTTP on a non-local address, or without 2FA from a public IP. There's no design, so it reuses the amber banner from the States board's Remote host offline.
- **Public** means not loopback, not private (RFC 1918, `fc00::/7`), not link-local, and not CGNAT (`100.64.0.0/10`, which Tailscale uses).
- **The two cases:**
  - plain HTTP from a public IP: "You're reaching Docklet over plain HTTP from the internet. Anyone on the way can read your session.";
  - 2FA off from a public IP: "Two-factor sign-in is off and Docklet is reachable from the internet."
- Each links to the exposure guide and to Settings · Security.
- Dismissing it hides it for 30 days in that browser.

**Prune unused… on the pages (question 12).**
- Each opens the dashboard's Review and prune dialog with only that page's categories:
  - Images: dangling ticked, unused tagged unticked;
  - Volumes: unused volumes ticked, with the dialog's red warning;
  - Networks: unused networks ticked.
- When no disk usage has been calculated yet, the dialog calculates it first, with the same "can take a while" note.
- It runs as the same prune job, with the same activity entry.

**History and storage (board 13).** These are facts, not settings:
- metrics: 24 hours in memory;
- events: the last 1,000 in memory, up from 500 today (question 10);
- the activity log: its size against the 50 MB cap, and its path.

The board's "Host and container CPU, memory and network" reads "Host CPU, memory and network": container history isn't kept (question 11).

## 3. API routes for milestone 4

All on the panel, behind sign-in. State-changing ones need the `X-Docklet` header as before.

| Route | Method | Purpose |
| --- | --- | --- |
| `/api/settings` | GET | Settings, which fields the environment fixes, and the History and storage facts |
| `/api/settings` | PUT | Save all settings; 400 with the field and reason when one is invalid |
| `/api/about` | GET | Version, build, system rows, update status |
| `/api/about/diagnostics` | GET | The diagnostics file |
| `/api/updates` | GET, POST | The last check's result; POST checks now |
| `/api/connection` | GET | The "How you're connected" headline and checks for this request |
| `/api/lockouts` | GET | IPs locked now, with until when |
| `/api/lockouts/{ip}` | DELETE | Unlock one IP |
| `/api/session` | GET | Gains the display name, also before sign-in (question 8) |

The agent's `/fs/read` gains `max` (bytes).

## 4. Screens and components

**Settings · General (board 13).**
- **Instance:** display name, public URL, time zone (a searchable list of zones, with "Browser's time zone (Europe/Warsaw)" first), time format.
- **Files and editor:** three switches and two segmented controls. When `DOCKLET_MAX_EDIT_MB` is set, the editor limit is fixed and says so.
- **History and storage:** three rows of facts.
- **Updates:** the status pill, "Docklet 0.4.0 · checked today 04:00. Updating means pulling a new image; Docklet never updates itself.", the daily switch and Check now. With an update available, the pill reads "0.5.0 available" with Release notes.
- **Unsaved changes:**
  - After any edit, a sticky bar at the bottom reads "Unsaved changes" with Discard and Save.
  - Leaving the page with unsaved changes asks first.
  - Save shows errors next to their fields.
- A new switch component: none exists yet. The board's switches are 36×20, blue when on.

**Settings · About (board 16).** As on the board: the logo, version and status pill, Release notes and Documentation; System with Copy system info and Download diagnostics; Help; Licenses.

**Settings · Security (board 12).** The two sections above, around the existing three:
- How you're connected goes at the top;
- Recent sign-in activity goes at the bottom.

**Applied settings:**
- the tab title becomes "<display name> · Docklet", and the sign-in page heading uses the display name;
- Files starts with hidden files shown or not. The toolbar toggle lasts for that tab (question 4);
- double-click on a text file opens the editor, or downloads it;
- conflicts ask, or replace (question 5);
- folder downloads use the chosen format.

**Images, Volumes, Networks.** Prune unused… is switched on.

## 5. Build order

Each step ends with tests passing and a conventional commit.

1. `feat(settings): settings store and API`. State gains Settings; `/api/settings`; "Changed settings" entries. Tests: defaults for missing fields, validation of each field, all-or-nothing writes, field names but no values in the log.
2. `feat(server): update check and build facts`. `internal/updates`, `/api/updates`, `version.Commit` and `Date` in the Makefile, Dockerfile and release workflow. Tests: newer, same, older and development versions against a stand-in GitHub; no request when the check is off; a failed check keeps the last good answer.
3. `feat(web): settings general`. Board 13, the unsaved-changes bar, the switch component. Check against board 13.
4. `feat(web): apply settings`. Time zone and format in `lib/format.ts`, display name, Files defaults, the editor limit with `max`, download format. Tests: each formatter in two zones and both formats, across midnight; the agent's cap.
5. `feat(server): about and diagnostics`. `/api/about`, `internal/logring`, the diagnostics file, events kept at 1,000. Tests: every secret absent from diagnostics, the CLI and Compose versions read from a stand-in CLI.
6. `feat(web): settings about`. Board 16. Check against board 16.
7. `feat(server): connection checks and lockouts`. `/api/connection`, `/api/lockouts`. Tests: each check's outcomes (HTTPS directly and through a proxy, an untrusted forwarder, 2FA, port bindings), public and private addresses, Unlock IP and its activity entry.
8. `feat(web): security connection and sign-in activity`. Board 12's two sections and the exposure bar. Check against board 12.
9. `feat(web): prune unused on images, volumes and networks`. The three buttons with the preset dialog.
10. `test: a full run of the done criteria` (section 6), recording differences in `docs/design-diff.md`.

## 6. Checking the done criteria

On your Docker, with the `docklet:m4` image and throwaway `docklet-test-*` names:

1. Start Docklet with the compose file's mounts, including `/proc:/host/proc:ro` and `/var/lib/docker:/host/docker-root:ro`.
2. **Dashboard against Docker:**
   - Running, Stopped and Needs attention against `docker ps -a`;
   - Top consumers' CPU and memory against `docker stats --no-stream`, allowing for the moment between them. Docklet shows CPU as a share of the whole machine, so divide `docker stats` by the number of cores;
   - Reclaimable space after Calculate against `docker system df`: images, build cache, containers and volumes.
3. **Docker unreachable:** start a second Docklet without the socket mount.
   - Every page shows "Can't reach Docker" with the checklist and the countdown, and Files' host folders still work.
   - Start it again with the socket, press Retry now, and check it recovers.
4. **Settings:**
   - Set a time zone other than the browser's, 12-hour time, Show hidden files, the 1 MB editor limit and tar.gz.
   - Check times on the dashboard, a container's logs and the activity log, Files' starting view, a 2 MB file refused by the editor, and a folder download as `.tar.gz`.
   - Restart the container and check the settings are kept.
5. **About:**
   - The versions match `docker version` and `docker compose version`.
   - Download diagnostics and search it for the admin password, a session cookie and an environment value: none appear.
6. **Security:**
   - Over plain HTTP from the LAN, How you're connected shows HTTPS amber and no exposure bar.
   - Behind `deploy/compose.https.yml`, HTTPS and Trusted proxy are green. The port check is green too, since that file removes Docklet's `ports:`. It's amber when the port is still published alongside the proxy.
   - Lock an IP with 10 wrong passwords, check the Locked row, press Unlock IP, and check its activity entry.
7. **Prune:** create a dangling image, an unused volume and an unused network. Prune each from its own page.
8. Clean up the `docklet-test-*` containers, volumes, networks and images.

**Run of the done criteria, 5 Dec 2026**, on Docker Desktop (Engine 29.4, containerd image store) with the `docklet:m4` image and throwaway `docklet-test-*` containers:
- **Dashboard:** Running 3, Needs attention 2 and Stopped 3 added up to `docker ps -a`'s 8. A busy loop showed 6.7% CPU against `docker stats`' 106.9% ÷ 16 cores. Memory read 13 MB / 64 MB against 13.4 MiB / 64 MiB.
- **Reclaimable space** matched `docker system df` for build cache (21.6 GB) and volumes (41.86 GB, 11 unused). Images first read 20.8 GB against Docker's 2.8 GB: with the containerd store, LayersSize counts more than layers. Fixed by using the engine's `ImageUsage.Reclaimable` (ede4380). Stopped containers leave out crashes on purpose; those stay in Needs attention.
- **Docker unreachable:** every Docker page showed the checklist and countdown. Files lost its host folders, fixed in 86d163b. After the container was recreated with the socket, the open page recovered when the live connection came back.
- **Settings:** with Asia/Tokyo, 12-hour time, hidden files, a 1 MB editor limit and tar.gz:
  - times on the dashboard, in container logs and in the activity log followed the setting;
  - `.hidden-file` showed at the start;
  - a 2 MB file was refused with the link to Settings;
  - a folder downloaded as `docs.tar.gz`;
  - all of it survived recreating the container.
  - Event times and log timestamps wrapped with 12-hour times, fixed in 402785e.
- **About:** the Engine and API matched `docker version`. CLI 29.4.3 and Compose 5.1.3 are the bundled ones, matching `docker exec … docker version` (the host has 29.4.0 and 5.1.1). Diagnostics held no password, session token or email.
- **Security:**
  - Over LAN HTTP: HTTPS amber and no exposure bar.
  - Behind Caddy: HTTPS and Trusted proxy green. Port green, or amber with 9200 still published.
  - Ten wrong passwords locked the IP. The Locked row showed the end in Tokyo time, and Unlock IP cleared it and logged "Unlocked IP". The lock message had used the container's UTC, fixed in 143de08.
- **Prune:** run against a throwaway Docker-in-Docker engine, since Prune unused… on Volumes would have removed every unused volume on this machine. Each page's dialog had only its own rows:
  - Images removed the dangling image and kept the unticked tagged one;
  - Volumes removed `docklet-test-vol` and kept a volume in use;
  - Networks removed `docklet-test-net`.
  - Each wrote "Pruned unused data". A networks-only prune now reads "1 network." rather than "Freed 0 B" (accdbb5).
- Cleanup: every `docklet-test-*` container, volume and network was removed, and so was the `docker:29-dind` image.

## 7. Open questions

Each has the default I'll build unless you say otherwise.

1. **The update check calls GitHub.** The board shows "Check daily for new releases" turned on. That's an outside request every day, from a tool people often run privately.
   - **Default:** on, as on the board. It's one GET to GitHub's releases API with a plain `Docklet` user agent: no version, no install ID, nothing else. The README says so. Turned off, Docklet makes no outside requests of its own.
2. **Whose time zone.** Settings apply to every browser, but people may sign in from more than one zone.
   - **Default:** "Browser's time zone" first in the list and selected, so nothing changes until you pick one. A chosen zone applies everywhere. Time format defaults to 24-hour, as on the board.
3. **`DOCKLET_MAX_EDIT_MB` and the editor-limit setting.** Both would set the same thing.
   - **Default:** when the variable is set, it wins: the control is disabled and reads "Set with DOCKLET_MAX_EDIT_MB (8 MB)". When it isn't set, the setting decides. That keeps a compose file the single source of truth for people who use one.
4. **Files defaults and today's per-browser toggles.** Show hidden files and the New file dialog's "Open in editor" are remembered per browser today, which would make the settings meaningless.
   - **Default:** the settings are the starting state everywhere. The toolbar's Hidden files toggle lasts until the tab closes. The New file dialog's tick starts from "Open text files in the editor".
5. **"Confirm before overwriting" off.** Turning it off replaces files without asking, and every other destructive action in Docklet goes through a dialog.
   - **Default:** build it as on the board, on by default. Off skips the "Replace?" question for uploads, paste and extract only; deletes always ask. The finished notification says how many files were replaced, and the activity log records them.
   - The alternative is to leave the switch out.
6. **What diagnostics contain.**
   - **Default:** one plain-text file you can read before sharing. It holds the system rows, settings, the names of the variables that are set (no values), and Docklet's last 1,000 log lines. It never holds secrets, session data or the activity log.
7. **The exposure warning bar** has no design.
   - **Default:** the amber banner style, shown only when the client IP is public (rules in section 2): over plain HTTP, or with 2FA off. It links to the exposure guide and Security, and dismissing it hides it for 30 days in that browser.
8. **The display name before sign-in.** The board shows it on the sign-in page, so anyone who can reach the page sees it.
   - **Default:** show it, as designed. It defaults to the Docker host's name, which the TLS certificate or URL often shows anyway. The header keeps the Docklet logo, as on every board, and the tab title shows the name.
9. **Settings · Hosts.** The spec's M4 row says "Settings (all)", but board 14 is about adding machines, which is M5.
   - **Default:** Hosts stays dimmed until M5.
10. **Events kept.** The board says "last 1,000"; the agent keeps 500.
    - **Default:** keep 1,000. That's a few hundred kilobytes.
11. **Container history.** The board says metrics history covers containers. Docklet keeps host history only; container stats are live.
    - **Default:** the row reads "Host CPU, memory and network, 1-minute resolution". Container history would be a new feature.
12. **Prune unused… on Images, Volumes and Networks** has no dialog of its own.
    - **Default:** the dashboard's Review and prune dialog, with only that page's categories (section 2).
13. **Licenses.** The board lists Monaco, Docker CLI, Docker Compose, Inter and JetBrains Mono. Docklet also ships Preact and Preact Signals (MIT), Go's runtime and `golang.org/x/crypto` and `x/sys` (BSD-3-Clause), `rsc.io/qr` (BSD-3-Clause), and the Alpine base image.
    - **Default:** list them all. A test fails when `package.json` or `go.mod` gains a dependency the list doesn't name.

## 8. Assumptions

- **Settings are panel-wide.** One admin, one set of settings; no per-browser preferences beyond today's editor word-wrap and last Files location.
- **Public URL is stored and checked, not used yet.** M5's join commands use it. Until then it shows on About and in diagnostics. The "Open http://…" links in the Run dialog keep using the address you reached Docklet at.
- **Header search stays disabled.** It's its own step (M2's decision 3), not part of M4.
- **Image update checks stay out** (the spec's open question). The update check covers Docklet itself.
- **Notifications outside the app** (email, ntfy, webhooks) stay out (the spec's open question).
- **Events and metrics stay in memory.** The board's History and storage section says so, which answers the spec's open question about keeping them across restarts: not in v1.
- **Docker Desktop.** Disk free and the network chart read Docker Desktop's VM, not Windows. Step 6's comparison with `docker stats` and `docker system df` still holds, since those read the same VM.
- **Design differences** go in `docs/design-diff.md` as before.
