# Docklet: milestone 3 plan

Scope: milestone 3 ("Run and jobs") from the spec's Handoff section: the bundled Docker CLI and Compose, the Run dialog, the stacks folder and redeploy, background jobs, notifications and the activity log. Boards: Run dialog (04), Settings · Activity log (15), and the notification part of States (18).

Status: approved 5 Dec 2026. Section 7 records the answers to the open questions.

**Done when** (from the spec): a Compose file pasted into the Run dialog deploys; it can then be edited in Files and redeployed with Save & redeploy.

**Already built.** Some of this milestone was pulled forward, so it isn't built from scratch:
- Background jobs (`internal/jobs`) came with the dashboard: prune, disk usage and pulls, then the Files jobs in M2. They live in memory, publish to the `jobs` topic, and show as notifications.
- Notifications (`components/Toasts.tsx`) follow the States board's rules: newest on top, at most 4, success and info close after 5 s.
- The activity log file (`internal/activity`) records sign-ins, security settings, finished jobs and file changes. There's no viewer yet.
- The stacks folder (`DOCKLET_STACKS`) shows in Files as the `stacks` location when it exists.

**What it switches on:**
- Run… in the header, on each image row and in the Containers empty state.
- Save & redeploy in the editor.
- Activity log in Settings.

These are all disabled today with "Coming in a later milestone".

## 1. Repo layout

New and changed parts only.

```
internal/
├── cli/                    runs the bundled docker and docker compose binaries: argv only, never a shell,
│                           output line by line, cancel kills the process
├── run/                    pure parsing, no I/O
│   ├── words.go            shell-like word splitting for pasted commands: quotes, \ line continuations
│   ├── dockerrun.go        docker run flags → a preview (image, name, ports, volumes, restart, risky flags)
│   └── compose.go          `docker compose config --format json` → a preview (services, images, ports, volumes, networks)
├── agent/run.go            /run/preview, /run/exec and /stacks/{project}/up on the agent; pre-flight checks
├── agent/notices.go        problems the agent notices on its own (unhealthy, OOM, crash loop, failed exit)
├── server/run_jobs.go      Run and Redeploy as background jobs, with their output kept and streamed
├── server/activity.go      GET /api/activity and the CSV export; activity for Docker actions and console commands
└── activity/               gains a reader: newest first, filtered, paged
cmd/fakedocker-cli/         a stand-in `docker` for `make dev-fake` and tests: prints realistic output and
                            creates the containers through the fake engine's API
web/src/
├── pages/run/              the Run dialog: both tabs, preview, checks, output, the finished view
├── pages/settings/Activity.tsx   the activity log viewer
└── lib/run.ts, lib/activity.ts
```

**Third-party code.** None in Go or the frontend. The image gains Docker's own `docker` CLI and Compose plugin binaries, copied from the official `docker:29.4-cli` image (question 1).

## 2. How the pieces fit

**The CLI.** The panel image gets `/usr/local/bin/docker` and `/usr/local/libexec/docker/cli-plugins/docker-compose`.
- `internal/cli` runs them with the agent's own `DOCKER_HOST`.
- `DOCKER_CONFIG` points to `<state>/docker`, so the CLI keeps nothing in the image and has no stray credentials. Registry logins stay out of M3.
- Arguments are always a list. Nothing goes through a shell.
- Output is read line by line (stdout and stderr apart), and Compose runs with `--progress plain` so each step is one line.
- Outside a container (`make dev`), the CLI on `PATH` is used. `make dev-fake` uses `cmd/fakedocker-cli`.
- Everything that runs the CLI is in the agent, so in M5 a remote agent runs it on its own machine.

**Run · docker run.**
1. The pasted text is split into words like a shell would. It handles quotes and `\` line endings, but runs nothing. Pipes, `&&`, `;`, redirections, `$VAR`, `$(…)` and backticks are refused with a message saying which one, because there's no shell to run them.
2. It must be one `docker run` or `docker container run`. Anything else is refused.
3. A table of `docker run`'s flags, taken from the CLI's own `--help`, tells which flags take a value. That's enough to find the image, name, ports, volumes, restart policy and the risky flags.
4. Docklet adds `-d` and drops `-i` and `-t`, and the preview says so (question 4).
5. The agent runs `docker` with exactly those words. `docker run -d` prints the new container's ID last, which becomes Open container.

**Run · compose.yaml.**
1. The project name follows Compose's rule (lowercase letters, digits, `-` and `_`, starting with a letter or digit). The file goes to `<stacks>/<project>/compose.yaml`.
2. The preview writes the text to a temporary folder and runs `docker compose -p <project> --project-directory <stacks>/<project> -f <temp> config --format json`. Validation and interpolation then match the real thing, with no YAML parser to maintain. Relative paths resolve against the project folder the file will live in.
3. Deploy saves the file, then runs `docker compose -p <project> -f <file> up -d --remove-orphans`, adding `--pull always` when "Pull newer images before starting" is ticked (ticked by default, as on the board).
4. New folders and files in the stacks folder take the stacks folder's owner (M2 decision 5).

**Pre-flight checks.** Shown under "What will happen":
- **Image** present, or "will be pulled".
- **Name** not used by another container; for Compose, project not already in the stacks folder (question 5).
- **Ports** not published by another container. Where `/host/proc` is mounted, also nothing listening on the host: from `/host/proc/1/net/tcp` and `tcp6`, the host's network namespace. Otherwise the check says it only looked at containers.
- **Bind paths** exist on the host. Docklet can only see host paths that are mounted into it. It reads its own mounts by inspecting its own container, maps the path through them, and says so when it can't see the path. A missing path is a warning, because Docker creates it as an empty folder owned by root.
- **Risky flags:** `--privileged`, mounting `/` or the Docker socket, `--pid=host`, `--network=host`, `--cap-add` with ALL or SYS_ADMIN, `--device`. These are amber warnings, not blocks.
- **Compose only:**
  - "compose.yaml is valid", or Compose's own error;
  - a hint for services without a memory limit, as on the board;
  - `build:` sections (question 2);
  - relative bind paths when the stacks folder isn't mounted at the same path on the host (question 3).

**Stacks and redeploy.** A stack is a folder directly under the stacks folder with a `compose.yaml` (or `compose.yml`, `docker-compose.yml`, `docker-compose.yaml`). Its name is the project name.
- Save & redeploy in the editor shows for those files only (question 6). It saves first. If the save succeeds, it starts a Redeploy job: `docker compose -p <project> -f <file> up -d --remove-orphans`.
- One deploy per project runs at a time; a second gets 409 "already deploying".

**Jobs.** Run and Redeploy are jobs of kind `deploy`, cancellable. Cancel stops the CLI, which can leave a project half up, and the notification says so. On top of today's jobs, they gain:
- the last 1,000 output lines, kept with the job and streamed on the `job/{id}` topic as they come;
- the client IP of the request that started them, for the activity log;
- `GET /api/jobs/{id}` with the output, so a notification's "View output" can reopen the Run dialog's finished view after the dialog was closed.

The Run dialog itself is only a view of the job. Closing it mid-deploy leaves a progress notification that reappears when the deploy is done.

**Notifications Docklet raises on its own.**
- The agent already collapses Docker's events into one row per change for the dashboard. `notices.go` watches those rows and publishes the problems on the `notices` topic: became unhealthy, OOM killed, crash loop, exited with an error (question 8).
- Every open tab shows them as warnings or errors that stay until dismissed, linking to what's affected: View logs, or the container.
- Each is written to the activity log by `system`.
- Only events after Docklet starts count; the 24-hour replay that fills the dashboard doesn't raise anything.

**Activity log: what gets written.** The spec says every state-changing action (who, what, when, from which IP). Today's gaps, filled in M3:
- **Docker actions through the passthrough.** Start, stop, restart, pause, unpause, kill, remove and rename for containers; remove for images; create and remove for volumes and networks; connect and disconnect. The panel's host proxy maps the method and path to an action, as it already does for file changes. The target is the object's name, not its ID.
- **Console commands.** "Ran command" with the container and the command, with secret-looking values masked (question 7).
- **Run and deploys.** "Ran container" (name and image), "Deployed project", "Redeployed project" (name and container count), failed or cancelled with the reason.
- **Signing out sessions.** "Revoked session", as on the board.
- **System notices,** above.

Job entries get the IP of the person who started the job, and the Host column shows the host's name rather than its ID ("panel" for sign-in and settings). Notifications that aren't actions (Copied the ID, upload progress) aren't written (question 10).

**Activity log: reading it.**
- The reader scans the file from the end, newest first. It filters by type, host, date range and text, and returns a page of 200 plus the total that matched.
- The file is capped at 50 MB, so a full scan stays well under a second. There's no index.
- The CSV export streams the same filter.
- The footer's facts come with each page: file path, size against the cap, oldest entry.

## 3. API routes for milestone 3

Host-scoped routes are under `/api/hosts/{host}`, as before.

| Route | Method | Where | Purpose |
| --- | --- | --- | --- |
| `/run/preview` | POST | agent | `{mode, command}` or `{mode, project, yaml}` → preview rows, checks, the words that will run; runs nothing |
| `/run` | POST | panel | Starts a Run job (`{mode, command}` or `{mode, project, yaml, pull}`) → `{job}` |
| `/stacks/{project}/redeploy` | POST | panel | Starts a Redeploy job → `{job}` |
| `/run/exec`, `/stacks/{project}/up` | POST | agent | What the jobs call: the CLI's output as NDJSON lines with keep-alives, then the exit code |
| `/api/jobs/{id}` | GET | panel | One job with its output lines |
| `/api/activity` | GET | panel | `type`, `host`, `since`, `q`, `before` (paging) → entries, total, file facts |
| `/api/activity.csv` | GET | panel | The same filter as a download |

New stream topics: `job/{id}` (output lines) and `notices`.

## 4. Screens and components

**Run dialog (board 04).** Opened by Run… in the header, the Containers empty state, and Run… on an image row. That last one starts from `docker run -d --name <repository's last part> <image:tag>`.
- **Tabs:** `docker run` and `compose.yaml`, with "on <host>" in the header.
- **Left side:** the command, or project name with its "Saved to" path, the YAML, and the pull checkbox. The YAML box is a plain textarea with line numbers; the board's key colouring doesn't need Monaco.
- **Right side:** "What will happen", refreshed 400 ms after typing stops.
- **Footer note and button:**
  - `docker run`: "Equivalent to running the command on <host>.", button "Run container".
  - `compose.yaml`: "Runs docker compose up -d. Edit the file later in Files and redeploy.", button "Deploy project".
  - The button stays disabled while the preview has an error.
- **Running:** the button shows a spinner and the output streams into the log box.
- **Finished view:**
  - a green line ("jellyfin is running" or "Project media is up · 2 containers") with how long it took;
  - the output;
  - Run another;
  - Open container, or Open project (the Containers page filtered to that project);
  - Open `http://<this host>:<port>` for the first published TCP port (question 11).
- **Failure:** a red line with the exit code, the output, and Back to edit, which keeps what was typed.

**Editor.** Save & redeploy shows for stack files. While it runs, the notification shows progress. When it finishes: "Redeployed media · 2 containers" with View output, or the error with View output.

**Settings · Activity log (board 15).**
- **Filters:** search box, type filter (All, Sign-in, Containers, Files, Hosts, Settings), host menu, date menu (Last 24 hours, Last 7 days, Last 30 days, All time; Last 7 days by default), Export CSV.
- **Columns:** time, who, type tag and action (failures in red), target, host, IP. Times show "05:31:12" today, "Yesterday 22:14", then "30 Nov 16:20".
- **Footer:** "Showing N of M entries" and the file facts. Show more loads the next 200.
- The Settings side menu enables Activity log; General, Hosts and About stay for M4 and M5.

**Containers.** A `project` filter in the URL, shown as a chip with Clear, for Open project.

## 5. Build order

Each step ends with tests passing and a conventional commit.

1. `build: bundle the Docker CLI and Compose`. Dockerfile copies the two binaries from `docker:29.4-cli`; `internal/cli` runs them. Tests, with a stand-in binary: argv passed as given, environment, output lines in order, exit codes, cancel kills the process.
2. `feat(run): parse docker run commands`. Tests: quoting and continuations, refused shell syntax, every flag that takes a value, `-d` added and `-i`/`-t` dropped, risky flags, image and name found after flags with `=` or not.
3. `feat(agent): run preview and pre-flight checks`, with `cmd/fakedocker-cli`. Tests: each check passing and failing against the fake engine; Compose preview from `config --format json` output; project name rules; an existing project.
4. `feat(server): deploy jobs`. Run and Redeploy as jobs, output lines and the `job/{id}` topic, one deploy per project, the job's IP. Tests: output kept and capped, cancel, 409 on a second deploy, the compose file written with the stacks folder's owner, activity entries.
5. `feat(web): run dialog`. Header, empty state and image rows switched on. Check against board 04, both tabs and the finished view.
6. `feat(web): save and redeploy`. The editor button, notification with View output.
7. `feat(activity): log every change`. Docker actions through the passthrough, console commands with masking, revoked sessions, host names. Tests: each mapped route, masking, names rather than IDs.
8. `feat(agent): notices`. Problems Docklet notices on its own, the `notices` topic, toasts with links, `system` entries. Tests: one notice per problem, none from the start-up replay.
9. `feat(server): activity API`. Reader, filters, paging, CSV. Tests: newest first, each filter, paging across a trimmed file, CSV quoting.
10. `feat(web): activity log`. Check against board 15.
11. `build: stacks folder in compose and a full run of the done criteria` (section 6). `docker-compose.yml` mounts the stacks folder at the same path; README explains why.

## 6. Checking the done criteria

On your Docker, with the `docklet:m3` image and throwaway `docklet-test-*` names:

1. Start Docklet with a scratch stacks folder mounted at the same path inside and out.
2. In the Run dialog's compose.yaml tab, paste a project `docklet-test-media` with one service (`nginx:alpine`, port 18080, a named volume).
   - Check the preview and checks.
   - Deploy.
   - Check that the output streams, the finished view links to the project, and the port opens.
3. Open `stacks/docklet-test-media/compose.yaml` from Files. Change the port to 18081 and press Save & redeploy.
   - Check the notification.
   - Check with `docker inspect` that the container was recreated with the new port.
4. Run `docker run -d --name docklet-test-run -p 18082:80 nginx:alpine` from the docker run tab, and check Open container.
5. In Settings · Activity log, check for Deployed project, Saved file, Redeployed project and Ran container with your IP. Then:
   - stop a container from the Containers page and check it's logged;
   - kill one with `docker kill` from the shell and check for the system notice.
6. Close the Run dialog mid-deploy and check the progress notification and View output.
7. Clean up with `docker compose -p docklet-test-media down -v` and `docker rm -f docklet-test-run`.

On your Docker Desktop, step 1 has a catch: see question 3.

## 7. Decisions on open questions

Answered 5 Dec 2026: all eleven use the defaults. For question 1, an image over the spec's 80 to 90 MB is fine.

1. **Image size.** The CLI is 42 MB and the Compose plugin 31.5 MB (Docker 29.4, Compose 5.1.1). With them the image grows from 36 MB to about 110 MB, over the spec's "around 80 to 90 MB". Alpine's `docker-cli` packages are a bit smaller but older, and they aren't Docker's own builds.
   - **Default:** copy both from the official `docker:29.4-cli` image, pinned, and accept about 110 MB. Buildx stays out.
2. **Compose files that build images.** `build:` needs buildx, another 64 MB.
   - **Default:** no buildx. The preview marks `build:` sections as unsupported: "Docklet can't build images; build it elsewhere and use image:". Deploy is disabled for those files.
3. **The stacks folder must be at the same path inside and out.** The CLI runs inside Docklet's container. It turns `./data` in a compose file into `<stacks>/<project>/data` as Docklet sees it, and Docker then reads that path on the host. So the stacks folder has to be mounted at the same path inside and out (`/srv/stacks:/srv/stacks`). On Docker Desktop even that isn't enough, because Docker translates the WSL path to a path inside its own VM.
   - **Default:** the compose example mounts `/srv/stacks:/srv/stacks`. Docklet compares its own mount's source with its path. When they differ, the preview warns about relative bind paths ("./data won't point to the stacks folder on this host; use a named volume or an absolute path"). It doesn't refuse.
   - On your Docker Desktop, the done criteria use named volumes.
4. **Changing a pasted docker run command.** Without `-d`, the run never ends; with `-it`, the CLI fails because there's no terminal.
   - **Default:** Docklet adds `-d` and drops `-i` and `-t`. The checks say so in one line ("Runs in the background: -d added, -it removed"). Everything else runs exactly as typed.
5. **A project that already exists.** Deploying over an existing stack from the dialog would silently replace its file.
   - **Default:** refuse with "media already exists in the stacks folder", with a link that opens its compose.yaml in the editor.
   - If a deploy from the dialog fails, Back to edit and deploying again may overwrite the file that same dialog wrote.
6. **Which files get Save & redeploy.** Compose files elsewhere, for example projects started by hand from `/opt/app`, may be reachable through a host folder. But Docklet can't know how the paths map, for the same reason as question 3.
   - **Default:** only stack files directly in a project folder of the stacks folder. Other compose files show the button disabled with "Only for projects in the stacks folder".
   - Redeploy doesn't pull newer images.
7. **Secrets in the activity log.** Console commands and docker run lines can hold passwords (`mysql -pSECRET`, `-e DB_PASSWORD=…`), and the rule is never to log secrets.
   - **Default:** "Ran command" keeps the command but masks values of `-p<value>`, `--password`, `--token` and `--secret` style flags, and of variables whose names contain PASSWORD, PASS, TOKEN, SECRET or KEY.
   - "Ran container" logs only the container name and image, never the command.
   - Compose files are never logged.
8. **Which problems raise a notification.**
   - **Default:** became unhealthy (warning), OOM killed (error), crash loop (restarted 3 times within 10 minutes, error) and exited with a non-zero code (warning), each once per change.
   - Clean exits and recoveries go to the activity log only, as in the board's "Container exited · backup-job (exit 0)".
9. **Type for images, volumes and networks.** The board's types are Sign-in, Containers, Files, Hosts and Settings.
   - **Default:** image, volume, network and stack actions are filed under Containers. No new type.
10. **"Every notification is also written to the activity log."**
    - **Default:** read as "every action a notification reports is logged", written by the server when the action happens.
    - Notifications that report no change aren't logged: Copied the container ID, upload progress, Measuring.
11. **The "Open http://homelab-01:8096" link.** The agent knows ports, not how you reach the machine.
    - **Default:** for the local host, use the hostname you reached Docklet at, with the first published TCP port.
    - It's left out when the port is bound to 127.0.0.1 only.

## 8. Assumptions

- **Console commands stay as they are.** The spec lists console commands with the slow operations that run as jobs. M1 already streams them with keep-alives and stops them after 2 minutes, which covers the proxy limits. They stay a direct stream, not a job.
- **One CLI version for all hosts.** The bundled CLI talks to older engines by negotiating the API version, as Docker's CLI does.
- **No registry credentials in M3.** Pulls of private images fail with Docker's own message. The Pull dialog's "add registry credentials" link stays as it is.
- **Header search stays disabled.** M2's decision 3 gives it its own step; it isn't part of M3.
- **Jobs stay in memory.** A restart of Docklet forgets running and finished jobs. A deploy cut off by a restart shows in the activity log as started but not finished.
- **Time zone.** Activity times use the browser's time zone until Settings · General (M4) adds Docklet's own.
- **Design differences** go in `docs/design-diff.md` as before. Board 04 shows the docker run tab; the compose.yaml tab and the finished view come from `RunDialog.dc.html`.
