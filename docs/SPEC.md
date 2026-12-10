# Docklet — Product & Technical Spec

Dec 3, 2026 · @David

Docklet is a lightweight, self-hosted Docker manager: one small Go binary that runs as a panel or as an agent, with a full file explorer and editor built in. This is a living draft. **Designed so far: dashboard, containers (list, detail, Run dialog), files (explorer, editor), setup, sign-in and settings. Images, Volumes and Networks are designed too; so are dialogs and problem, empty and notification states, image updates and alerts; only multi-host views remain.** Design canvas: [Docklet designs](https://claude.ai/artifact/TzaPFGSJZVunTYurkSmKSD).

## Overview

Docklet replaces Portainer for home labs and small teams that want fewer moving parts. It manages Docker on one or more machines and treats files (host folders, volumes, and the inside of containers) as a first-class part of the job.

**Goals**

- One binary, standard library only where practical, image around 80 to 90 MB including Docker's command-line tools, no database.
- Answer "is anything wrong, and what needs me?" on the dashboard at a glance.
- A file explorer good enough to replace SSH plus vim for everyday edits: browse, edit, upload, download, move, copy, zip and unzip, chmod.
- Start with one machine; add more later by installing an agent, without changing how the panel works.

**Non-goals (for now)**

- User accounts and roles (one password protects the panel).
- Docker Swarm, Kubernetes, or a visual Compose editor (Compose files are edited as text in the file editor).
- Long-term metrics storage (history lives in memory).
- A fully interactive terminal in v1 (decided: one-shot command console in v1; a full terminal may come later).

## Architecture

Docklet is one Go program with two modes. **Panel mode** serves the web UI and API and keeps the list of hosts; with the Docker socket mounted it also runs a built-in local agent for its own machine. **Agent mode** (`docklet agent --panel <url> --token <t>`) has no UI: it handles Docker and file requests for its machine and keeps one outbound connection open to the panel.

&#91;embedded content: Docklet architecture · panel, built-in agent, remote agents\]

The panel treats its own machine as just another agent, connected in-process, so single-host and multi-host share one code path. Agents never listen on a port; only the panel needs to be reachable. If the panel goes down, containers keep running and agents reconnect on their own.

- **Frontend:** Preact with signals, built by Vite into static files embedded in the binary (no Node at runtime); plain CSS from the design tokens; Monaco loaded from a CDN on first use.
- **Backend:** Go standard library; Docker over its Unix socket; no database. A small JSON state file holds hosts and agent credentials.
- **History:** each agent keeps metrics (24 hours at 1-minute resolution) and filtered events in memory.

**Real-time updates**

- **Browser ↔ panel: Server-Sent Events.** One SSE connection per browser tab at `/api/stream` carries every topic (stats, log lines, Docker events, job progress, notifications, host status). Pages subscribe and unsubscribe with `POST /api/stream/subscriptions`. Events carry ids so a reconnect resumes with `Last-Event-ID`. A keep-alive comment goes out every 20 seconds and responses are never buffered or compressed, so proxies and Cloudflare Tunnel don't cut or hold them. User actions are ordinary HTTP requests.
- **Agent ↔ panel: one WebSocket per agent.** The agent dials out to `/api/agent/connect` and keeps one WebSocket open. Requests and responses are multiplexed over it with stream ids, including long streams (logs, stats, file transfers, job output), with flow control so a slow browser can't stall other streams. Pings every 20 seconds; the agent reconnects with backoff.
- **Large transfers stay plain HTTP:** chunked uploads and streamed downloads use normal requests; for remote hosts the panel relays them over the agent's WebSocket.
- **Future full terminal:** would add a browser WebSocket for that feature only.

## Features by area

v1 covers every area below for a single machine; multi-host works through the same code path from day one.

| Area | v1 scope | Design status |
| --- | --- | --- |
| Dashboard | Host strip, usage chart, top consumers, events, needs attention, reclaimable space | Designed |
| Containers | List with filters and Compose project grouping; start, stop, restart, remove, bulk actions; detail with overview, logs, stats, command console, files shortcut | Designed (list, detail, Run page and templates) |
| Images | List, pull with progress, remove, prune unused; "used by" count | Designed |
| Volumes | List, create, remove, prune; Browse opens the file explorer at the volume | Designed |
| Networks | List, create, remove (not bridge, host, none) | Designed |
| Files | Explorer for host folders, volumes and container filesystems; editor; upload, download, archives | Designed (explorer and editor) |
| Hosts | List of machines with status, version, last seen; add host with join command and token; revoke | Designed (Settings → Hosts) |
| Search | One box across containers, images, volumes and files on every online host; `/` focuses it. Files can also search below the open folder | Designed (header box); the results dropdown and Files' Subfolders switch are not |
| Auth | Admin password + optional TOTP 2FA, first-run setup code, sessions, activity log | Setup, sign-in and Settings → Security designed |
| Image updates | Daily registry check of each container's image without pulling; update with the compose.yaml line changed, a health wait and automatic Roll back; skip, unpin | Designed (Image updates, phone Updates) |
| Alerts | Rules over notices, hosts, disks, jobs, sign-ins and image updates; Web Push to browsers and Home Screen apps; ntfy, Discord, email, webhook; quiet hours, bundling, reminders, digest | Designed (Settings → Notifications, phone Notifications and push) |

**Running containers.** A Run… button in every page header opens the Run page, which has two tabs, Run and Templates. On Run, **Compose project** takes a project name and a `compose.yaml`, saved to `/srv/stacks/<project>/compose.yaml` on the host; **docker run** takes a pasted `docker run …` line. Both show a preview (image, name, ports, volumes, restart policy) and pre-flight checks (port free, bind path exists, name unused, risky flags such as `--privileged` or mounting `/`), then stream the CLI output and link to the new container or project. Compose files can be edited later in the file editor and redeployed. There is no custom container form.

**Compose templates.** A template is a normal `compose.yaml` kept on the panel (in `DOCKLET_STATE/templates`) whose values to fill in use Compose's own syntax with a default, such as `${MEDIA_DIR:-/srv/media}`. On Run, Compose mode can start from a template: each fill-in gets a field (secrets get a password field and Generate), and the panel writes the values into the file before it reaches the host, so the project's saved `compose.yaml` holds plain values. Save as template turns the file on the page into a template: Docklet suggests the values that usually change between installs (published ports, host folders, the time zone, image tags, secret-looking environment values), and secrets never keep a default. The Templates tab lists templates with their services, values to fill in, how often each was used and when it changed, with Use, Edit (in the file editor), Duplicate, Delete, Import and New template. Deleting a template never touches projects deployed from it.

**Search.** The header box searches every online host, case ignored, from two characters. Containers match on name, image, Compose project and short ID; images on repo:tag and short ID; volumes on name and Compose project; files and folders on their name only, in each host's host folders and the volumes its agent reaches directly (not container filesystems). Results drop down grouped by kind, five per kind and eight files, with the arrow keys, Enter and Esc; a file opens its folder in Files with the file selected. File search stops early at 50 matches, 3 seconds or 200,000 entries per host and says so. Hidden names are skipped unless the query starts with a dot, and links are never followed. In Files, the Subfolders switch turns the filter box into a search below the open folder, in any location, containers included (one `find`, killed when the search ends), stopping at 500 matches or 10 seconds.

**Containers page (designed).** Filter by All, Running, Needs attention, Stopped; filter box for name, image or port; group by Compose project (collapsible, with Restart all and Stop all) or flat; bulk select with Start, Stop, Restart, Remove. Columns: name and image, state, CPU, memory with limit, ports, uptime, restarts, actions (Logs, Files, Start or Stop, more). **Container detail (designed):** summary strip, tabs for Logs, Console, Stats, Details, and a sidebar with health check results, ports, mounts (Browse), networks and labels.

**Images page (designed).** Header line with count, total size and how many are not in use. Filter by All, In use, Unused, Dangling (untagged `<none>` images) with counts; filter box; Pull image… and Prune unused… buttons. Table: repository and tag, short ID, size, created, used by (container chips linking to the container, or "unused" / "dangling"), and Run…, Inspect and Remove… per row (Remove is dimmed for images in use). Bulk select offers Pull newer and Remove…, noting how many selected images are in use and will be skipped. Inspect opens a side panel with ID, size, created, platform, ports, entrypoint, command and the layer list with sizes. Pull image opens a dialog: image name (Docker Hub by default, full names for other registries), platform, a link to add registry credentials, then per-layer progress; it keeps going in the background if closed.

**Volumes page (designed).** Header line with count, total size and unused count. Filter by All, In use, Unused; filter box; Create volume… and Prune unused…. Table: name with its Compose project (or Standalone / Anonymous volume), driver, size, created, used by (container chips), and Browse (opens the file explorer at the volume), Inspect and Remove… (dimmed while in use). Sizes are calculated on demand, with the time shown and Recalculate. Bulk select offers Download backups and Remove…. Inspect opens a side panel with Browse files and Download backup (a .tar.gz stream; the panel warns to stop databases or use their dump tool first), driver, mountpoint, created, scope, labels, and each container that mounts it with its path and read-write or read-only mode. Create volume asks for a name and driver, with optional advanced driver options (for example a bind to a host path) and labels.

**Networks page (designed).** Header line with count, custom count and unused count. Filter by All, Custom, Built-in; filter box; Create network… and Prune unused…. Table: name with where it came from (Compose project, created in Docklet, Docker default) and built-in or internal tags, driver, subnet, gateway, connected containers as chips (dimmed when stopped), and Inspect and Remove…. Remove is disabled for bridge, host and none, and for networks that still have containers, with a tooltip saying why. Inspect opens a side panel with ID, driver, scope, subnet, gateway, internal, IPv6 and labels, plus each connected container with its IP, a Disconnect button and Connect container…. Create network asks for a name, driver (bridge, macvlan, ipvlan, each with a one-line hint), optional subnet and gateway, Internal (no internet), and usable from Compose projects.

**Image updates (designed, board 24).** Reached from Updates on the Images page (`/images/updates`). Every day at 04:00 in the panel's time zone, two minutes after the panel starts (so a check from before Docklet itself was updated doesn't linger), and on Check now, each host's agent asks the registries about the images its containers run, without pulling: a HEAD on the tag's manifest for its digest, the tag list, and the newer image's config for its date and labels. Registries are read anonymously; one that wants a login is listed as "Needs a registry login".

- **Kinds:** a New build (the same tag, a newer digest: pull and recreate), a New version (a newer tag in the same line, shaped like the current one: `11.2` → `11.3.1`, `7-alpine` only to `N-alpine`; changes the image line in compose.yaml) or a Major (a later line; for year.month versions, a new month). New builds start ticked.
- **The page:** updates grouped by Compose project with current → available (digests for new builds), the change pill and release date; All, Same tag and New version; Check now and "Update 4 selected…"; Update project on a project with more than one. The side panel lists what happens, with the compose.yaml line it changes, a note when Docklet dumps a database first, GitHub release notes for images whose source label points there, and "Roll back if it doesn't come up healthy" (on by default).
- **Updating** (one container at a time, as a job): dump postgres, mysql or mariadb into `DOCKLET_BACKUPS/<container>` (the last 3 kept; a failed dump stops the update), tag the old image `docklet-rollback/<container>:<time>`, pull, change the image line (every other byte of the file stays), recreate (Compose for that service; a standalone container from its own settings, the old one stopped and renamed until the new one runs), then wait for Docker's verdict on its health check (healthy, or unhealthy once the check has failed its retries after its start period, however long that takes, with a 30-minute backstop), or, without a health check, that it's still running after 10 s. When it isn't, and Roll back is ticked, the old file, image and container come back.
- **Afterwards:** a banner names the latest update with Roll back for 7 days; after that the kept image's tag is removed so prune can take it. Skipped versions, images pinned by digest (Unpin changes `name:tag@sha256:…` to `name:tag`) and images built locally are listed under Skipped and not checked.
- **On a phone:** the new builds in one card to update together, a card per project, and the update sheet.

**Alerts (designed, board 25).** Settings → Notifications says where alerts go and what sends one. The panel raises them from what it already sees, for every host:

| Rule | When | Priority |
| --- | --- | --- |
| Crash loop | 3 restarts in 10 min | Critical |
| Out of memory | right away | Critical |
| Unhealthy | for 2 min | Normal |
| Stopped unexpectedly (off by default) | non-zero exit not caused by the user | Normal |
| Host offline | for 1 min; "back online after N min" when it returns | Critical |
| Disk almost full | over 85% | Critical |
| Image updates | the daily check, sent at 09:00 | Digest |
| A job failed | right away | Normal |
| New sign-in | a browser that hasn't signed in before | Normal |

- **Where:** push to every device that turned it on (Web Push with the panel's own VAPID keys; no third-party service), and ntfy, Discord, email (SMTP) or a webhook (JSON). Each rule can be turned off and sends to the destinations its chips name; a channel set up for the first time joins the rules that send to channels. Thresholds are fixed in v1.
- **When:** critical alerts go out right away, even in quiet hours, and again every hour while they last (reminders on). Normal alerts wait for quiet hours to end, and those within 5 minutes of the last go as one. Each alert links to the container, host or page it's about, and tapping a push opens it. Push names devices iPhone, Android, or "Chrome on Windows".
- **Push on iPhone** needs Docklet on the Home Screen (iOS 16.4+): in Safari, Turn on push shows the steps. Browsers only allow push over HTTPS.
- **Recent alerts** keeps the last 100 in memory; every alert also goes to the activity log (type Alerts) with where it went.

**Dialogs (designed, Dialogs board).** Shared rules: safe defaults pre-selected, destructive buttons red, each dialog states exactly what will happen.

- **Review and prune:** a row per category (unused images, build cache, stopped containers, unused networks, unused volumes) with a checkbox that can be all, some or none, its size and how much is selected; each opens to list its items with a checkbox, a one-line reason and a size. Ticked by default: untagged images, build cache not used in 7 days, and stopped containers that don't look scheduled. Unticked: tagged images, recent build cache, stopped containers that look scheduled (the row says why), unused networks and unused volumes. A summary shows the selected size of the reclaimable total, a bar split by category, and the disk afterwards. Volume rows have Browse and Download backup; ticking one turns the category, bar and button red ("Delete and prune 2.9 GB"), and the button waits for "I understand the ticked volumes and the data in them are deleted for good". While it runs, a line per category; closing leaves it running, with the result in Activity. When done: what was freed, how long it took, free space now, a line per category, and skipped items with the reason. On a phone it's a tall sheet with a card per category and the button pinned at the bottom.
- **Remove container:** stops and removes; named volumes are kept and listed; optional checkbox to delete anonymous volumes; notes when the container belongs to a Compose project.
- **Delete files:** lists what goes with sizes and file counts; says there is no trash; when more than 1,000 files are involved, the user must type the folder name before Delete enables.
- **Permissions:** read/write/run checkboxes for owner, group and others, live numeric (0755) and symbolic (rwxr-xr-x) readouts, owner and group fields.
- **Move to:** folder tree across folders and volumes (current folder disabled), New folder, destination path, Copy here or Move here.
- **New folder / new file:** name field with inline validation ("already exists"); new file can open straight in the editor.
- **Confirm it's you:** password prompt before turning 2FA off, generating recovery codes, trusting a proxy, or revoking a host.
- **Revoke host:** explains that the credential stops working immediately and containers keep running.

**States (designed, States board).**

- **Docker unreachable:** the error, a checklist (socket mounted, Docker running, rootless socket path), Retry now with an automatic retry countdown, and a note that host folders still work.
- **Remote host offline:** an amber banner (last seen, actions paused, Troubleshoot link) over a dimmed last-known list.
- **Container can't be browsed:** explains the missing shell, offers downloading the whole filesystem as .tar or opening its volumes.
- **Drop to upload:** dashed blue overlay naming the target folder.
- **Editor limits:** binary file (Download, Open as text anyway), too large (View last 1,000 lines, Download), save failed with permission denied (Save as a copy, Copy changes; edits stay in the editor).
- **Empty and loading:** no containers (Run…), no filter matches (Clear filters), skeleton rows shown only after 300 ms.
- **Notifications:** bottom right, newest on top, at most 4 visible. Success and info close after 5 seconds; errors and warnings stay. Long jobs show progress and keep running when dismissed. Problems Docklet notices on its own link to what's affected. Every notification is also written to the activity log.

## Dashboard

The dashboard answers one question: is anything wrong, and what needs me? Full lists live on their own pages. Layout, top to bottom: header, host strip, a row of three panels (usage, top consumers, events), then needs attention and reclaimable space.

| Element | Shows | Source | Rules |
| --- | --- | --- | --- |
| Header | Logo, page tabs, global search | n/a | No primary action button; Pull lives on Images |
| Host label | Name, online dot, Local or Remote, Docker version | Agent hello + `/version` | Plain label with one host; becomes a switcher with 2+ hosts |
| Running | Running / total containers | `/containers/json?all=1` |  |
| Needs attention | Count of problem containers | Same + inspect | Unhealthy, restarting, exited non-zero, OOM-killed |
| Stopped | Containers that exited with code 0 | Same | Clean exits only; crashes count as attention |
| CPU, Memory | Whole-machine usage | Agent reads `/proc` | Docker API has no host totals |
| Disk free | Free / total on the Docker root filesystem | Agent `statfs(DockerRootDir)` | Amber below 15% free, red below 5% |
| Usage chart | CPU, Memory or Network over 15M, 1H, 24H, with current, avg, peak | Agent samples, in-memory ring buffer | 24H at 1-minute resolution; resets on restart and says so |
| Top consumers | Up to 8 containers, sort by Memory (default) or CPU | Container stats | CPU as share of whole machine; memory shows limit when set; amber at 80% or more of limit |
| Events | Recent state changes with time, object, event | Docker `/events` stream, recorded by agent | Filtered (below) |
| Needs attention | Container, problem, plain-language detail, restart count, since, Logs + Restart or Stop | Inspect: `State`, `RestartCount`, `OOMKilled`, `ExitCode`, `Health` | Sorted by severity: crash loop, OOM, unhealthy |
| Reclaimable space | Unused images, build cache, stopped containers, unused volumes | `/system/df`, on demand, cached | Shows "calculated N min ago" + Recalculate; volumes excluded from the total and unticked by default |

**Event filtering**

- Show: start, stop, die (with exit code), oom, kill, destroy, health status changes, image pull, volume create and remove.
- Hide: `exec_start` / `exec_die` from health checks, and repeated `health_status` events with the same status.
- Collapse a die followed by start within a few seconds into "restarted"; repeated restarts become "restarted ×N".

**Performance**

- Poll container stats only while a dashboard or stats view is open.
- Never call `/system/df` automatically on page load; it can take seconds to minutes on busy hosts.

## File manager and editor (designed)

One explorer works across three kinds of location, grouped by host: configured host folders, Docker volumes, and the filesystems of running containers. Behaviour and layout are both designed (Files and File editor boards).

**Explorer layout.** Left: a Locations panel per host, grouped into Folders, Volumes (with size) and Containers; remote hosts listed below. Right: back, forward and up buttons, a path breadcrumb (click to edit as text), and a filter box; an action bar that shows New file, New folder, Upload and Paste with nothing selected, and switches to the selection's actions (Download, Extract… for an archive or Compress… otherwise, Copy, Cut, Move to…, Rename for one item, Permissions…, Delete… in red) when something is selected; a Hidden files switch. The table has a pinned header with checkbox, name with type icon (folders blue, archives amber, images green, text light blue, secrets amber lock), size, modified, permissions and owner, plus a ⋯ menu per row (Open, Edit, Download, Rename, Copy, Cut, Move to…, Extract…, Compress…, Permissions…, Delete… with keyboard hints). The status bar shows item count, selection size, path and free space. Uploads show in a floating panel (per-file progress, chunk count, resumable, waiting-to-overwrite state, Cancel all). Extract opens a dialog: into a new folder or here, what to do with existing files (Ask, Skip, Overwrite), and a note that unsafe paths are skipped.

**Editor layout.** Back to Files, the file's host and path, Find, Wrap and language controls, Save (blue with ⌘S while unsaved, gray "Saved" otherwise) and Save & redeploy for files in a Compose stack. Tabs for open files with an unsaved dot. Line numbers, current-line highlight, green gutter marks for changed lines, find matches highlighted, a minimap, and a Monaco-style find and replace box. Status bar: line and column, indentation, encoding, line endings, language, size, mode and owner. A conflict banner (Compare, Reload from disk, Overwrite) appears when the file changed on disk since it was opened.

**Locations and how they are reached**

| Location | Read and write | List, delete, move, chmod | Limits |
| --- | --- | --- | --- |
| Host folder | Direct filesystem access by the agent | Same | Confined to the configured roots; symlinks may not escape a root |
| Volume | Host folder access at the volume's mountpoint | Same | Needs the volumes directory mounted into the agent |
| Container | Docker archive API (tar in and out) | `exec` of `stat`, `rm`, `mv`, `mkdir`, `chmod`, arguments passed as a list, never a shell string | Needs `sh` and `stat` in the image; distroless images can only be downloaded whole |

**Operations**

- Browse: breadcrumbs plus an editable path bar, sort by name, size, modified; show or hide dotfiles; filter the current folder; search below it (Subfolders).
- Select: click, Ctrl or Cmd toggle, Shift range, select all; keyboard Enter, Backspace (up), Delete, F2 (rename), Ctrl+C / X / V.
- Create file or folder, rename, delete (with confirmation), chmod with octal input or checkboxes and an optional recursive flag.
- Move and copy by cut, copy, paste or by dragging onto a folder or breadcrumb. Copy and move work across locations and hosts (host to container, container to host).
- Upload: button or drag and drop of files and whole folders; progress with cancel; confirm before overwriting names that exist.
- Download: a single file streams with resume support; a folder or multi-selection downloads as zip (default), tar.gz or tar.
- Extract: zip, jar, tar, tar.gz / tgz, tar.bz2, gz, bz2, into a new folder (default) or the current one. Entries with absolute paths or `..` are dropped; symlinks pointing outside the root are skipped.
- Compress a selection to zip, tar.gz or tar.
- Preview images, video, audio and PDF inline; everything else served inline is sandboxed so it cannot run scripts in the app.

**Editor**

- Monaco (the VS Code editor) loaded on first use; plain textarea fallback when offline.
- Tabs for several open files, unsaved marker, Ctrl+S to save, find and replace, multi-cursor, word wrap toggle, language picker (auto-detected from the file name).
- Warns before saving over a file that changed on disk since it was opened (409 conflict).
- Opens files up to 5 MB (configurable); binary files are refused with a download option.
- Saving inside a container keeps the file's mode and owner; new files there are owned by root.

## Backend API outline

The browser only ever talks to the panel. Every host-scoped route carries a host id (`local` for the built-in agent); the panel forwards it to that host's agent over the agent connection. Paths below omit the `/api/hosts/{host}` prefix.

| Route | Method | Purpose |
| --- | --- | --- |
| `/api/login`, `/api/logout`, `/api/session` | POST, POST, GET | Password login, signed cookie |
| `/api/hosts` | GET, POST, DELETE | List hosts; create a join token; revoke a host |
| `/docker/*` | any | Passthrough to the Docker Engine API on that host |
| `/containers/{id}/logs` | GET | Plain-text log stream (demultiplexed), `tail`, `follow`, `timestamps`, `download` |
| `/containers/{id}/exec` | POST | One-shot command: `{cmd, user, dir}` returns stdout, stderr, exit code |
| `/metrics` | GET | Host CPU, memory, network, disk free + in-memory history for a range |
| `/events` | GET | Filtered, collapsed event list (and a live stream) |
| `/attention` | GET | Computed needs-attention list |
| `/fs/list`, `/fs/stat` | GET | Browse, stat |
| `/fs/search` | GET | Names below one folder of one location (`t`, `path`, `q`, `hidden`): `{path, matches, stopped}` |
| `/fs/find` | GET | Names in every host folder and directly reachable volume of the host (`q`): `{matches: [{t, path, type, …}], stopped}`, for the header search |
| `/fs/read` | GET | File text for the editor; 413 over size limit, 415 if binary |
| `/fs/write` | PUT | Save; optional expected mtime returns 409 on conflict |
| `/fs/mkdir`, `/fs/newfile`, `/fs/rename`, `/fs/delete`, `/fs/chmod` | POST | Single operations |
| `/fs/move`, `/fs/copy` | POST | Many paths to a folder; source and destination may be different locations or hosts |
| `/fs/upload` | POST | Multipart stream, relative paths kept for folder uploads |
| `/fs/download` | GET | One file (Range supported) or many paths as zip, tar.gz or tar |
| `/fs/extract`, `/fs/compress` | POST | Archive operations |

`POST /run` takes `{mode: "run" | "compose", command | project + yaml + pull}`, and for Compose optionally `values` (a fill-in's name to its value) and `template` (the id it came from); `POST /run/preview` takes the same and returns the parsed preview and pre-flight checks without running anything. The panel fills in the values before forwarding either to the host. A deploy runs as a background job whose output streams back line by line. `POST /stacks/{project}/redeploy` runs `docker compose up -d` again from the saved file.

Endpoints added by the later designs:

| Route | Method | Purpose |
| --- | --- | --- |
| `/api/setup` | GET, POST | First-run state; claim with setup code, create admin password |
| `/api/2fa/setup`, `/api/2fa/verify`, `/api/2fa/disable`, `/api/2fa/recovery` | POST | TOTP enrolment, sign-in code check, turn off, regenerate recovery codes (password re-check where marked) |
| `/api/sessions` | GET, DELETE | List sessions; sign out one or all others |
| `/api/activity` | GET | Activity log with type, host, date and text filters; CSV export |
| `/api/settings` | GET, PUT | General settings, trusted proxies |
| `/api/connection` | GET | The "How you're connected" checks (HTTPS, proxy, 2FA, published port) |
| `/api/jobs`, `/api/jobs/{id}/stream` | GET | Background jobs (pull, deploy, prune, compress, extract, disk usage) with streamed progress |
| `/fs/upload/{id}` | POST, PATCH, HEAD | Chunked, resumable uploads (create, send chunk, query offset) |
| `/volumes/{name}/backup` | GET | Stream a volume as .tar.gz |
| `/prune` | POST | Prune selected categories as one job |
| `/api/templates`, `/api/templates/{id}` | GET, POST, DELETE | List templates; get one with its YAML; save one with the chosen fill-ins `{name, description, yaml, fillIns}`; delete one |
| `/api/templates/detect` | POST | The values in a Compose file worth turning into fill-ins |
| `/api/templates/{id}/duplicate` | POST | Copy a template as "<name> copy" |
| `/updates/status` | GET | A host's last check: updates, skipped and not checked, the recent update, the next check |
| `/updates/check`, `/updates/apply`, `/updates/rollback` | POST | Check now; update `{items: [{container, rollback}]}` as one job; Roll back the latest update (7 days) |
| `/updates/skip`, `/updates/unskip`, `/updates/unpin` | POST | Skip a version, undo it; change a digest-pinned image line to its tag |
| `/updates/notes` | GET | GitHub release notes for a container's update |
| `/api/updates/summary` | GET | Updates per host |
| `/api/alerts`, `/api/alerts/recent` | GET, PUT; GET | Rules, quiet hours, bundling, reminders, channels, devices; recent alerts |
| `/api/alerts/channels/{kind}`, `…/test` | PUT, DELETE; POST | Set up or turn off ntfy, Discord, email, webhook; send a test |
| `/api/push/key`, `/api/push/devices`, `/api/push/devices/{id}`, `…/test` | GET; POST; DELETE; POST | The VAPID public key; turn push on in this browser; remove a device; send a test |

Images, volumes and networks lists, create, remove and inspect use the Docker passthrough directly; size figures come from the cached `/system/df` job.

Every `/fs/*` call takes a location `t`: `host:<root name>` or `ctr:<container id>`.

**Internal design notes**

- One file interface with two implementations (host folder, container). Each can read a set of paths out as a tar stream and write a tar stream in; copy, cross-location transfer, extract, compress and folder download are all built on those two operations.
- Docker is reached over its Unix socket with a minimal HTTP client; no Docker SDK.
- A partial Go prototype of the file layer and Docker client already exists from early exploration and can be used as a starting point or discarded.

## Security model

Anyone who can sign in to Docklet effectively has root on every connected machine. Docklet always does its own authentication (password plus optional 2FA) and is not tied to any provider; users choose how to expose it: LAN only, a VPN (Tailscale, WireGuard), a reverse proxy with TLS (Caddy, Traefik, nginx), or a tunnel (Cloudflare Tunnel or similar), optionally behind their own login wall such as Cloudflare Access, Authelia or Authentik.

- **First run:** no default password. On first start Docklet prints a one-time setup code to its logs; the first visit asks for that code, then the admin password (12+ characters, strength meter), then offers 2FA. `DOCKLET_PASSWORD` remains for automated installs and skips the setup screen.
- **Sign-in:** one admin account. Password, then a 6-digit TOTP code when 2FA is on (any authenticator app). 10 one-time recovery codes are shown once at 2FA setup and can be regenerated. "Remember this device for 30 days" skips the code step on that browser. If both the authenticator and recovery codes are lost, \`docker exec docklet docklet reset-2fa\` on the server turns 2FA off (and is written to the activity log). A forgotten password: \`docker exec docklet docklet reset-password\` clears it, signs out every session and prints a one-time code (1 hour); the sign-in screen asks for it and a new password. 2FA stays as it was, and the reset is written to the activity log.
- **Sessions:** HttpOnly, SameSite=Strict cookie signed with HMAC; `Secure` whenever the request arrived over HTTPS (directly or via a trusted proxy). Settings lists active sessions (device, IP, last seen) with Sign out and Sign out everywhere. Changing the password or 2FA signs out all other sessions.
- **Brute force:** after 5 failed attempts from an IP, each further attempt waits longer; after 10, that IP is locked out for 15 minutes. Failed attempts appear in the activity log.
- **Proxies:** `DOCKLET_TRUSTED_PROXIES` (IPs or CIDR ranges). Only requests from those addresses may set the client IP (`X-Forwarded-For`, `CF-Connecting-IP`) or protocol (`X-Forwarded-Proto`). Everything else uses the socket address.
- **Docklet doesn't stop or update itself:** each agent (the panel's built-in one included) knows its own container, read from the mounts Docker puts in every container, and refuses the panel's changes to it and to the other containers in its Compose project (Caddy from `deploy/compose.https.yml`: stopping it cuts the panel off just the same): stop, kill, pause, remove, rename, settings changes, console commands, changes to its files or to the volume at its state folder (reading is fine), taking it off a network, image updates and roll backs, and redeploying its Compose project. Start and restart go through: Docker brings it back. Pages mark them "Docklet" and don't offer those actions; Stop all, bulk Stop and bulk Remove leave them out; the Updates page lists them as not checked. Those changes are made on the host with docker compose. The panel can't lock itself out of a host this way: stopping an agent would cut the host off with no way back from the panel.
- **Exposure hints:** when Docklet is reached over plain HTTP on a non-local address, or without 2FA from a public IP, it shows a dismissible warning bar linking to the exposure guide.
- **Activity log:** sign-ins, failed sign-ins, and every state-changing action (who, what, when, from which IP), kept in a capped JSON-lines file.
- **Forged requests:** every state-changing request must carry an `X-Docklet` header, which other sites cannot add.
- **Agents:** each agent joins with a single-use token and then authenticates with its own long-lived credential, revocable from the Hosts page. Agents only connect out to the panel; they never listen on a port.
- **File roots:** every path is resolved and checked against its root, including through symlinks.
- **Archives:** extraction drops absolute paths and `..` entries and skips symlinks that point outside the root.
- **Container commands:** file operations pass arguments as a list, never through a shell string.
- **Served files:** inline previews carry a sandboxing Content-Security-Policy and `nosniff`.

**Working behind proxies and tunnels.** Cloudflare's Free and Pro plans cap request bodies at 100 MB and close responses that stay silent for about two minutes, and other proxies have similar limits. So uploads are chunked (about 50 MB per request) and resumable, and slow operations (image pulls, compose up, console commands, disk usage) run as background jobs whose progress streams to the page with keep-alives.

**Settings → Security (designed).** Reached from a gear button in the header. Sections, top to bottom:

1. **How you're connected:** the URL, client IP and proxy for the current request, with checks for HTTPS, trusted proxy configured, 2FA on, and whether Docklet's own port is published on the host (read from its container's port bindings), each with a one-line fix.
2. **Password:** last changed date; Change password opens current, new and confirm fields inline. Saving signs out other sessions.
3. **Two-factor:** On or Off; recovery codes remaining (shown as 10 small bars) with Generate new codes; Turn off. Both ask for the password again.
4. **Active sessions:** device, location, IP, signed in, last active, 2FA remembered until; Sign out per row and Sign out all other sessions.
5. **Recent sign-in activity:** successes, failures and lockouts with IP and reason; Unlock IP on locked entries; link to the full activity log.

**Other settings pages (designed).** All share the header and a side menu (icon, name, one-line description; selected item has a filled background and blue icon).

- **General:** display name, public URL (used in agent join commands), time zone, time format; file explorer defaults (show hidden files, open text files in the editor, confirm before overwriting, editor size limit 1/5/20/50 MB, folder download format zip/tar.gz/tar); history and storage figures (metrics 24 h in memory, last 1,000 events, activity log size against its 50 MB cap); update check (daily check toggle, Check now) and Update Docklet: one button that moves every Docklet container to its newest image, each online remote agent in turn and then the panel, each swapped by a helper container that puts the old one back if the new one isn't healthy. Progress shows per host, outlasts the panel's own restart (kept in the state folder) and is recorded in the activity log. A sticky "unsaved changes" bar with Discard and Save appears after any edit.
- **Notifications:** where alerts go (push devices with Send test and Remove, Turn on push here, and the ntfy, Discord, Email and Webhook cards with their set-up dialogs), what sends an alert (a switch, When, Sends to and Priority per rule), quiet hours with bundling and reminders, and recent alerts. See Alerts above.
- **Hosts:** table of machines with status (Online, Reconnecting, Offline), connection (local, connected for, latency, or last seen), Docker and agent versions with an "Update available" badge, container count, CPU and memory, Rename and Revoke… Add host opens an inline panel: name, which host paths to mount, the generated `docker run … docklet agent` command with Copy, a single-use token countdown (30 minutes), and a "Waiting for \<name> to connect…" state.
- **Activity log:** search, type filter (Sign-in, Containers, Files, Hosts, Settings), host and date filters, Export CSV. Columns: time, who (admin, system), type tag and action (failures in red), target, host, IP. Footer shows entry count, file location and size against the cap.
- **About:** version, build and update status; system facts (uptime, Docker Engine, CLI and Compose versions, Go runtime, state size, roots, stacks folder, host count); Copy system info and Download diagnostics (secrets removed); help links (exposure guide, upgrading, report a problem, source); open source licenses (Monaco Editor MIT, Docker CLI and Compose Apache-2.0, Inter and JetBrains Mono OFL-1.1). Docklet itself is Apache-2.0.

## Visual design

The look is a dense, dark trading-terminal style: flat gray panels on a near-black base, separated by 4px gaps, with no cards, shadows or gradients. Colour carries meaning only.

| Token | Value | Use |
| --- | --- | --- |
| Base | `#0A0B0D` | Page background, search field |
| Panel | `#141519` | Header, strip, every panel |
| Raised | `#1E2025` | Icon circles, row separators |
| Control | `#26282D` | Active segment, secondary buttons, panel dividers |
| Hover | `#1B1D22` | Table row hover |
| Border | `#2C2F36` | Outlined buttons |
| Text | `#E8EAED` / `#C4C8CF` / `#8A919E` | Primary / secondary / muted (muted is the floor for small text) |
| Blue | `#4C82FB` | Active tab underline, links, CPU series |
| Green | `#2EBD85` | Running, healthy, online |
| Amber | `#F5A524` | Needs attention, near limit, memory series |
| Red | `#F0616D` | Crash, OOM, failure |

**Type**

- Inter for interface text: 13px body, 12px secondary, 11px labels and column headers, 16px host name, 22px headline figures.
- JetBrains Mono for numbers, times, image names, ports and paths, with tabular figures.

**Components**

- Buttons: 32px tall, 6px radius, `#26282D` fill, no bright primary buttons; row actions are 26 to 28px outlined buttons.
- Segmented toggles: 4px radius, active segment `#26282D`.
- Tabs: text with a 2px blue underline when active.
- Status: coloured text or small tinted pills, always with a word, never colour alone.
- Tables: 38 to 44px rows, 1px `#1E2025` separators, hover highlight, horizontal scroll on narrow screens. Scrollbars: 10px, transparent track, \`#2C2F36\` pill thumb inset 3px, \`#4A4F59\` and slightly wider on hover; thin \`scrollbar-color\` fallback for Firefox. Layout is an app shell: the header is fixed and the content area below it scrolls, so the browser's own page scrollbar never appears; long tables keep their column headers pinned while scrolling.

* Checkboxes: custom 16px square, 4px radius, 1.5px `#4A4F59` border on `#0A0B0D`, lighter `#8A919E` border on hover; checked fills `#4C82FB` with a white check that scales in; blue focus ring only for keyboard focus.

**Phones**

Up to 640 px wide, every page has its own phone layout (`docs/design/png/mobile/`):
- **Bars:** a tab bar with Run raised. Home keeps the top bar with the host, search and the bell; other pages have their own header with a large title.
- **Lists:** grouped rounded cards with 56 to 64 px rows.
- **Actions:** sheets instead of menus and dialogs, and a select mode whose action bar takes the tab bar's place.
- **Editor:** full screen, with a key bar above the keyboard.

Targets are at least 44 px, inputs use 16 px text so iOS doesn't zoom, and the bars add the safe-area inset. The phone surfaces are tokens: sheet `#17181C`, tab bar `#101114`, selected row `#18233A`, code `#0E0F12`.

**Brand**

- Name: Docklet.
- Icon: "Prompt" (option 06): a blue `>` chevron, white cursor bar and small green container block on a near-black rounded square with a `#2C2F36` outline.

## Deployment and configuration

A single machine needs one container: the panel with the Docker socket mounted, which turns on the built-in local agent.

```yaml
services:
  docklet:
    image: docklet
    ports: ["9000:9000"]
    environment:
      DOCKLET_PASSWORD: change-me
      DOCKLET_ROOTS: data=/data
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - /srv:/data
      - /var/lib/docker/volumes:/var/lib/docker/volumes
      - docklet_state:/state
```

An extra machine runs the agent with the command the Hosts page generates:

```bash
docker run -d --name docklet-agent --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v /var/lib/docker/volumes:/var/lib/docker/volumes \
  docklet agent --panel https://panel.example:9000 --token <join token>
```

| Setting | Default | Meaning |
| --- | --- | --- |
| `DOCKLET_ADDR` | `:9000` | Panel listen address |
| `DOCKLET_PASSWORD` | none | Optional preset admin password; skips the first-run setup screen |
| `DOCKLET_SECRET` | random, saved in state | Cookie signing key |
| `DOCKLET_TRUSTED_PROXIES` | none | IPs or CIDR ranges allowed to set client IP and protocol headers (your reverse proxy or `cloudflared`) |
| `DOCKLET_ROOTS` | `files=/data` | Host folders shown in the explorer, `name=path` comma-separated |
| `DOCKLET_STACKS` | `/srv/stacks` | Where Compose projects are saved |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker endpoint for the local agent |
| `DOCKLET_MAX_EDIT_MB` | `5` | Largest file the editor opens |
| `DOCKLET_BACKUPS` | `/srv/backups` | Where database dumps go before an image update; mount it from the host. Without it, no dump is made |
| `DOCKLET_STATE` | `/state` | Small state directory: admin credentials (password hash, 2FA secret), sessions, hosts, agent credentials, activity log, Compose templates |

The panel can also run without the socket on a separate small server; then every machine, including that one, runs an agent.

The agent image (and the panel, since it contains the built-in agent) bundles the official Docker CLI and Compose plugin, so pasted commands and Compose files run exactly as they would in a shell. This raises the image to roughly 80 to 90 MB. Stacks live under `DOCKLET_STACKS` (default `/srv/stacks`), which must be mounted from the host.

## Handoff to Claude Code

Build in five milestones, each shippable on its own. Every screen named below has a board on the [design canvas](https://claude.ai/artifact/TzaPFGSJZVunTYurkSmKSD); the sample data on the boards is illustrative.

| Milestone | Scope | Boards | Done when |
| --- | --- | --- | --- |
| 1. Core | Go binary, built-in local agent, Docker passthrough, first-run setup, sign-in with 2FA, sessions, app shell, Containers list and detail (logs, console, stats, details), Images, Volumes, Networks | Setup, Sign in, Containers, Container detail, Images, Volumes, Networks | A fresh install can be claimed from the setup code; containers start, stop, restart and show live logs |
| 2. Files | File API for host folders and containers, explorer, editor (Monaco), chunked resumable uploads, downloads, archives, file dialogs | Files, File editor, Dialogs | Edit a file inside a container and keep its mode and owner; upload 500 MB through a proxy with a 100 MB request cap |
| 3. Run and jobs | Bundled Docker CLI and Compose, Run dialog, stacks folder and redeploy, background jobs, notifications, activity log | Run dialog, States, Settings · Activity log | Paste a Compose file, deploy it, edit it in Files, Save & redeploy |
| 4. Dashboard and settings | Metrics ring buffer, filtered events, needs attention, reclaimable space and prune, all settings pages, problem and empty states | Dashboard, Settings (all), Dialogs, States | Dashboard figures match `docker stats` and `docker system df`; Docker-unreachable state appears when the socket is missing |
| 5. Multi-host | Agent mode, join tokens, Hosts page, host switcher and All hosts view | Settings · Hosts (switcher still to design) | A second machine joins with the generated command and its files can be browsed |

**What to give Claude Code**

1. This spec, exported as Markdown, saved in the repo as `docs/SPEC.md`.
2. The design boards: export the canvas (Share › Export) to PNG or PDF into `docs/design/`, one image per board.
3. A first prompt such as: "Read docs/SPEC.md and the images in docs/design. Build milestone 1. Ask before changing anything in the Decisions table."

**Rules for the build**

- Follow the Visual design tokens exactly; reuse one set of components (table, segmented filter, side panel, dialog, toast) across pages.
- Every destructive action goes through its designed dialog; nothing deletes without one.
- No secrets in logs or diagnostics; passwords stored as Argon2id or bcrypt hashes; TOTP secrets encrypted at rest with `DOCKLET_SECRET`.
- Tests for path confinement (symlinks, `..`, archive entries), auth (setup code, lockout, 2FA, proxy headers) and chunked upload resume.

## Decisions and open questions

| Decision | Why |
| --- | --- |
| Name is Docklet; icon is "Prompt" | Chosen from six icon options |
| Dark trading-terminal look (dense gray panels) | Requested; Coinbase Advanced as the style reference, no copied branding |
| Agents on extra machines connect out to the panel | Works behind NAT, file explorer runs locally on each host, revocable per host |
| Panel includes a built-in local agent | One container for a single machine; same code path as remote hosts |
| Host label, not a switcher, until a second host exists | A dropdown with one entry is noise |
| Run… lives in the header on every page | Running something is a global action; replaces the old Pull image button |
| Run takes a pasted `docker run` command or a Compose file; no custom form | A full form is a large, ever-lagging build; commands and Compose are what people already copy |
| Bundle the Docker CLI and Compose plugin in the image | Exact compatibility with no parser to maintain; costs about 70 MB of image size |
| Compose stacks saved as files under `/srv/stacks` | Editable in the file editor and redeployable |
| One-shot console in v1 | Covers most uses; a full terminal can come later |
| Built-in password + optional TOTP 2FA, not tied to any provider | Users choose how to expose Docklet (LAN, VPN, reverse proxy, tunnel, optional login wall) |
| First-run setup code instead of a default password | Only someone who can read the server's logs can claim a fresh install |
| Single admin account in v1 | Multiple users with roles is a large feature; later |
| Chunked uploads and background jobs | Required to work behind Cloudflare and similar proxies (100 MB request cap, about 2-minute silence timeout) |
| Needs attention replaces Containers / Images / Volumes tabs on the dashboard | Dashboard shows problems; full lists live on their pages |
| Stopped counts clean exits only | Crashes and OOM kills belong in needs attention |
| Disk free added to the host strip | A full disk is what most often takes Docker down |
| Chart ranges 15M, 1H, 24H; no 7D | History is in memory; a week would need a database |
| CPU shown as a share of the whole machine | Docker's per-core 100% is confusing next to host totals |
| Disk usage sizes are on demand | `/system/df` is slow on busy hosts |
| Unused volumes never pruned by default | Removing them deletes data |
| Subtle buttons shaped like the search field | Keeps the dense look quiet; only dialog confirm buttons are blue |
| Containers grouped by Compose project by default | Matches how home-lab stacks are deployed; flat view one click away |
| App-shell layout: fixed header, content scrolls | Styled scrollbars everywhere; navigation stays in view |

| Later decision | Why |
| --- | --- |
| Preact with signals, built by Vite, embedded in the binary | Small, component-based for about 20 screens that share parts; signals update live figures without re-rendering tables; widely known JSX |
| SSE for browser updates, one stream per tab | Updates flow one way; plain HTTP passes proxies and tunnels; built-in reconnect and resume; one stream avoids the browser's per-site connection limit |
| One multiplexed WebSocket per agent | The agent link is two-way and agent-initiated; one connection carries many concurrent requests and streams |
| The phone layout is designed per page, not made responsive | A dense desktop table squeezed to 390 px is unusable; each page gets the layout its mobile board draws, from the same data and actions |
| On a phone, dialogs open as bottom sheets | Same words, fields and buttons; a sheet sits under the thumb and keeps the page behind it in view |
| Swipe and long-press are shortcuts only; every action also has a button | Gestures can't be seen or reached from a keyboard or screen reader |
| Image update checks read registries without pulling | A HEAD on a manifest doesn't count as a Docker Hub pull, and nothing lands on disk until someone updates |
| Docklet only updates when asked, never on its own | A home lab breaks on a surprise major; the daily check and digest say what's there, a person picks |
| Web Push is built in, with no third-party service | Alerts reach a phone with only the panel and the browser's push service involved |
| Alerts are kept in memory (the last 100) plus the activity log | No database; the activity log already keeps history |

**Open questions**

- [x] Interactive terminal: decided, one-shot console in v1.
- [x] Login and users: decided, single admin with password and optional 2FA; multiple users later.
- [x] Frontend stack: decided, Preact with signals and Vite, embedded as static files.
- [x] Agent transport: decided, one multiplexed WebSocket per agent; browser updates use SSE.
- [ ] Should agents keep events and metrics across restarts (small on-disk ring buffer), or is in-memory enough?
- [x] Notifications outside the app: decided, v1. Web Push, ntfy, Discord, email and webhook, from the Notifications boards.
- [x] Image update checks against registries: decided, v1. A daily check without pulling, and updates with Roll back, from the Image updates boards.
- [x] Docklet's own license: decided, Apache-2.0 (permissive, with a patent grant; the same as the Docker CLI and Compose it bundles).
