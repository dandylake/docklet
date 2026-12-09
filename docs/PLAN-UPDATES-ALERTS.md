# Docklet: image updates and alerts plan

Scope: the boards handed off on 9 Dec 2026 (`docs/design/CHANGES.md`, entry "Image updates, and alerts with push to the phone"):
- **Image updates:** Updates.dc.html (24-image-updates), MobileUpdates.dc.html (m41, m42).
- **Alerts:** SettingsNotifications.dc.html (25-settings-notifications), MobileNotifications.dc.html (m43), MobilePush.dc.html and MobilePushEnable.dc.html (m44, m45).

Both features are new. They answer two of SPEC's open questions: "Image update checks against registries" and "Notifications outside the app".

Status: built, 9 Dec 2026. The steps are committed one per item of the build order (section 5); section 6 records the run.

**Done when:**
- the daily check (and Check now) finds, without pulling, new builds of the tag a container uses and newer tags in its version line, on every online host, and the Image updates page lists them grouped by Compose project;
- updating grafana from 11.2 to 11.3.1 pulls, changes the image line in its `compose.yaml`, recreates it, waits until it's healthy and keeps the old image; a container that doesn't come back healthy within 60 s is rolled back on its own, and Roll back works for 7 days after a good update;
- a crash-looping container sends a push to an iPhone with Docklet on its Home Screen and to ntfy within a minute, names the host and container, and tapping it opens the container's logs;
- in quiet hours a Normal alert waits for the morning and a Critical one comes through; alerts within 5 minutes arrive as one;
- `make dev-fake` shows every board's case: the seven updates, the three skipped and not checked, a recent update with Roll back, and the alerts page with sample devices and recent alerts.

**Already built:**
- **Notices** (`internal/agent/notices.go`, `internal/server/notices.go`): the agent raises crash loop (3 restarts in 10 min), OOM, unhealthy, exited and killed from Docker's events, and the panel follows them on every host, writes them to the activity log and shows them as toasts. The alert rules start from these.
- **Hosts watch** (`hosts.Watch`): online, reconnecting and offline changes, for Host offline.
- **Host metrics:** disk used and total per host, for Disk almost full.
- **Background jobs** (`internal/jobs`): progress over SSE, results kept, failures known, for A job failed and for the update job itself.
- **Sign-ins** (`internal/auth`): device and IP per session, for New sign-in.
- **Activity log:** capped JSON lines with a type filter.
- **Redeploy:** `POST /stacks/{project}/redeploy` runs `docker compose up -d` from the saved file.
- **PWA:** `web/public/sw.js` and the manifest make Docklet installable; push needs the service worker to exist, which it does (production builds only).
- **Secret storage** (`internal/secretbox`): encrypts at rest with `DOCKLET_SECRET`, for channel tokens and the SMTP password.
- **Docklet's own update check** (`internal/updates`) is a separate thing: it checks GitHub for a newer Docklet. Settings › General keeps it.

**What's left:** everything on the six boards: the registry check, the update and rollback job, the Image updates page on both layouts, the alert rules engine, Web Push, four channels, quiet hours and the digest, Settings › Notifications on both layouts, and the Turn on push guide.

## 1. Repo layout

New and changed parts only.

```
internal/
├── registry/              the registry client: token auth, manifest HEAD (digest), tag list,
│                          image config (created date, OCI version label); no pulls
├── imageupdates/          the check (per host, daily and on demand), change types, skips,
│                          the update and rollback job, the keep-for-rollback sweep
├── alerts/                rules, quiet hours, bundling, reminders, the digest, the recent list
│   ├── webpush/           VAPID keys, RFC 8291 payload encryption, subscriptions (stdlib only)
│   └── channels/          ntfy, Discord, email (net/smtp), webhook
├── agent/
│   ├── updates.go         agent side of the check: images in use, their digests, the compose
│   │                      file each container came from; the update steps on the host
│   └── dbdump.go          the database dump before an update (question 4)
├── docker/fakedocker/     a fake registry, and seed: the board's updates and skips
└── server/
    ├── image_updates.go   /updates routes
    └── alerts.go          /api/alerts routes

web/
├── public/sw.js           push and notificationclick handlers
└── src/
    ├── lib/updates.ts, alerts.ts, push.ts
    └── pages/
        ├── images/Updates.tsx, UpdatePanel.tsx        desktop page and side panel
        ├── images/MobileUpdates.tsx, UpdateSheet.tsx  phone page and sheet
        └── settings/Notifications.tsx, MobileNotifications.tsx, PushGuide.tsx
```

## 2. How the pieces fit

**The check runs on the agent, the schedule on the panel.** The registry has to be reached from the host whose Docker uses it (a LAN registry may only be reachable from there), and the agent knows which images its containers use. The panel holds the schedule, the skips and the results, so the page and the digest alert read one place.

**Finding an update, without pulling:**
1. For each container, the agent takes its image reference (`grafana/grafana:11.2`) and the digest it runs (`RepoDigests`).
2. **New build:** a `HEAD` on the tag's manifest returns the registry's current digest. A different digest is a new build. HEAD requests don't count against Docker Hub's pull limit.
3. **New version and Major:** the tag list, filtered to tags shaped like the current one: the same number of version parts and the same suffix (`29-apache` only compares with `N-apache`, `7-alpine` with `N-alpine`). The highest newer tag in the same major is a New version; a higher major is a Major. Tags like `latest`, `stable` or a branch name only get New build.
4. **Shown versions:** the board shows `11.2.0` and `29.0.8` where the tags are `11.2` and `29-apache`. Those come from the image's `org.opencontainers.image.version` label, read from the local image and from the new image's config; without the label, the tag is shown.
5. **Released:** the new image config's `created` date.
6. **Not checked:** an image pinned by digest (`name@sha256:…`), an image with no registry (built locally, no `RepoDigests`), and a skipped version. Each says why on the page.

**Change types and defaults** (from the board): New build is ticked by default and pulls and recreates. New version and Major are unticked, change the image line in compose.yaml, and Major says it may break.

**The update job** (one per container; "Update 4 selected" runs them one after another as one job with a line each, like prune):
1. **Dump** a database first when the image is postgres, mysql or mariadb (question 4).
2. **Pull** the new image.
3. **Compose file:** for a New version or Major, rewrite the one `image:` line in the file named by the container's `com.docker.compose.project.config_files` label, keeping everything else byte for byte. The panel shows this line as the diff before anything runs.
4. **Recreate:** Compose containers with `docker compose up -d <service>` in the project folder; standalone containers by creating a new one from the old one's inspect with the new image (question 3).
5. **Wait until healthy**, up to 60 s: the health check if it has one, else "still running".
6. **Roll back** on failure when the box is ticked: put the old image line back, recreate from the old image ID. The job's result says what happened.
7. **Keep the old image** 7 days, tagged `docklet-rollback/<container>:<date>` so prune never counts it as untagged. A daily sweep removes the tag after 7 days, and Review and prune can take it then.

**The recent update banner** reads the last good update within 7 days, from the panel's results: "nextcloud was updated 2 days ago (29.0.7 → 29.0.8) and has been healthy since." with Roll back.

**Alerts.** The panel turns what it already sees into alerts:

| Rule | Source | When (fixed in v1, question 6) | Priority |
| --- | --- | --- | --- |
| Crash loop | crashloop notice | 3 restarts in 10 min | Critical |
| Out of memory | oom notice | right away | Critical |
| Unhealthy | unhealthy notice, still unhealthy after the wait | for 2 min | Normal |
| Stopped unexpectedly | exited or killed notice, not by a user action | right away; off by default | Normal |
| Host offline | hosts.Watch, still offline after the wait | for 1 min | Critical |
| Disk almost full | host metrics, checked each minute | over 85% | Critical |
| Image updates | the daily check | daily at 09:00 | Digest |
| A job failed | jobs: deploy, prune, pull, backup, update | right away | Normal |
| New sign-in | auth: a browser that hasn't signed in before | right away | Normal |

**Delivery:**
- **Who gets it:** each rule sends to push and the channels its "Sends to" chips name.
- **Quiet hours** (in the panel's time zone, from Settings › General) hold Normal alerts until they end; Critical ones still come through. Digest alerts wait for their own time.
- **Bundling:** alerts within 5 minutes go as one ("3 alerts on homelab-01: …").
- **Reminders:** a critical alert that's still true is sent again every hour until it clears.
- **Recent alerts** keeps the last 100 in memory and every alert goes to the activity log, with where it went.

**Web Push without a dependency.** VAPID keys (P-256) are made on first use and kept in the state file. Each browser's subscription (endpoint and keys) is stored with a name detected from its user agent: "iPhone", "Android", or the browser and system on a computer ("Chrome on Windows"). There's no Rename (question 8). Payloads are encrypted with `crypto/ecdh`, `crypto/hkdf` and AES-GCM (RFC 8291, aes128gcm), and signed with an ES256 JWT (RFC 8292). A subscription the push service answers 404 or 410 for is removed.

**The service worker** shows the alert with the Docklet icon, a title and a body, and on tap opens the URL in the payload (`/containers/worker/logs?host=…` or `/settings/hosts`), focusing an open Docklet window if there is one. Every alert links to the resource it's about: the container, the host, the job or the Image updates page. There are no action buttons (question 7).

**Where push can't turn on:**
- **iOS Safari, not from the Home Screen:** the Turn on push guide (m45).
- **Plain http on a non-local address:** browsers refuse push outside a secure context. Settings says so and links to the exposure guide, which already explains HTTPS.
- **Dev mode:** the service worker is production only; `make dev-fake` shows the page with sample devices, and Turn on push says it needs a production build.

## 3. API routes

Host-scoped routes carry the `/api/hosts/{host}` prefix.

| Route | Method | Purpose |
| --- | --- | --- |
| `/updates` | GET | The host's last check: updates grouped by project, skipped and not checked, the recent update, when it checked and when it checks next |
| `/updates/check` | POST | Check now, as a job |
| `/updates/apply` | POST | `{items: [{container, to, rollback}]}`: the update job |
| `/updates/rollback` | POST | `{container}`: put back the kept image |
| `/updates/skip`, `/updates/unskip` | POST | Skip a version of an image, or undo it |
| `/updates/unpin` | POST | Change a digest-pinned image line in compose.yaml to its tag (question 5) |
| `/api/updates/summary` | GET | Counts for every host, for the Images page link and the digest |
| `/api/alerts` | GET, PUT | Rules (on, sends to), quiet hours, bundling, reminders |
| `/api/alerts/recent` | GET | Recent alerts |
| `/api/alerts/channels/{kind}` | PUT, DELETE, POST `test` | Set up, edit, remove and test ntfy, Discord, email, webhook |
| `/api/push/key` | GET | The VAPID public key |
| `/api/push/devices` | GET, POST, DELETE, POST `{id}/test` | List, subscribe this browser, remove, send a test |

New SSE topics: `updates` (a host's check finished or an update changed something) and `alerts` (a new recent alert).

## 4. Screens

- **Image updates** (24; Updates.dc.html), `/images/updates`:
  - **Reached from:** a link on the Images page header ("7 updates"), the digest alert, and the Images tab stays active.
  - **Header, banner, table, skipped panel and side panel:** as the board and the CHANGES entry describe. The selected row (3 px blue inset, `#1B1D22`) opens the side panel; Update on a row also opens it, and the panel's button runs it.
  - **"Update 4 selected…"** opens a confirm listing the containers and what each will do, then runs one job. With nothing ticked it reads "Update all…".
  - **Update project** on a group with more than one update ticks that group's rows and opens the same confirm.
  - **Release notes:** from the image's `org.opencontainers.image.source` label: GitHub releases for that tag when the source is on GitHub; otherwise the section is left out (question 9).
  - **Database note:** amber, in the panel's steps, when step 1 of the job applies.
  - **New colours:** the pills' tints (`rgba(46,189,133,0.14)`, `rgba(76,130,251,0.16)`, `rgba(245,165,36,0.16)`) and `#A9C3FF` go into `tokens.css` as named tokens.
- **Phone Updates** (m41, m42): `MobileUpdates` from the same signals.
  - **Top card:** "4 are new builds of the tag you use" with "Update 4 containers", only when there are New builds.
  - **Project cards** and the skipped card, as the board.
  - **Update sheet:** the panel's content in a `Sheet`. Steps 3–5 fold into "Recreate grafana and wait until it's healthy", as the board does. Not now closes it.
- **Settings › Notifications** (25), `/settings/notifications`, between Security and Hosts, hint "Push, channels, alert rules":
  - **Where alerts go:** push devices with Send test and Remove; "This browser (…) isn't getting push." with Turn on push here, or why it can't; the four channel cards. Set up and Edit open a dialog per channel: ntfy (server URL and topic, optional token), Discord (webhook URL), Email (SMTP host, port, user, password, from, to), Webhook (URL, optional secret header). Each has Send test before Save.
  - **What sends an alert:** the rules table. The switch turns a rule on; the "Sends to" chips toggle where it goes (question 6).
  - **Quiet hours** and **Recent alerts**, as the board. "All in Activity →" opens the activity log filtered to Alerts.
- **Phone Notifications** (m43), the same URL, reached from More › Notifications:
  - **Top card:** "Push on this iPhone" (or "this Android") uses the detected device name, with a switch that subscribes or unsubscribes. Other devices opens a sheet with the device list and the channels.
  - **Groups:** Alerts, Quiet hours, Other places.
- **Turn on push** (m45), `/settings/notifications/push`: shown when Turn on push is tapped in iOS Safari outside the Home Screen. On other browsers that route asks for permission in place and returns to Notifications. The permission prompt in the board is an illustration and is not built; the steps' icons are.
- **Lock screen** (m44) is not a screen: it sets the payload. Title "worker is crash-looping", body "homelab-01 · 4 restarts in 10 min. Last error: getaddrinfo ENOTFOUND redis", where the last error is the container's last log line at error level, when there is one. The board's Open logs and Restart buttons aren't built (question 7): tapping the alert opens the container.
- **Activity:** new types Updates and Alerts in the filter on both layouts.

## 5. Build order

One commit per step, `make test` before each.

1. **Registry client** (`internal/registry`) with tests against an `httptest` registry: anonymous bearer tokens (Docker Hub, ghcr.io), manifest lists, tag paging, and a refused registry.
2. **The check:** agent side, change types and tag lines (table tests for the tag shapes on the board), the panel's schedule, skips and results; `/updates` routes; the fake registry and seed so `make dev-fake` has the board's seven updates and three not checked.
3. **Image updates page, desktop:** header, banner, table, skipped panel, side panel (read-only first: the diff, steps and release notes).
4. **The update job:** dump, pull, compose line edit, recreate, health wait, rollback, keep-for-rollback tag and sweep; Update, Update selected, Update project and Roll back wired up. Activity entries.
5. **Phone Updates** and the update sheet.
6. **Alert rules engine:** rules over notices, hosts, disk, jobs and sign-ins; quiet hours, bundling, reminders, digest; recent alerts; `/api/alerts`. Tests with a fake clock.
7. **Channels:** ntfy, Discord, email, webhook, each with Send test; secrets in secretbox.
8. **Web Push:** keys, encryption (tested against RFC 8291's example vectors), subscriptions, the service worker's push and click handlers.
9. **Settings › Notifications, desktop.**
10. **Phone Notifications** and the Turn on push guide; More › Notifications.
11. **Docs:** SPEC (features table, sections, routes, decisions, the two open questions closed), CONTEXT, design README, design-diff, screenshots.

## 6. Checks

- **Unit:** tag line and change type tests; the compose line edit leaves every other byte alone (comments, anchors, quoting); RFC 8291 vectors; quiet hours across midnight and time zones; bundling windows; reminder stop when an alert clears.
- **Fake engine:** `make dev-fake` at 1440 px and 390 × 844, in each board's state: a row selected with the panel open, the update sheet, Notifications on both layouts, the push guide.
- **Real Docker** (`make test-docker`): a New build and a New version of a small image from Docker Hub, with a forced failed health check rolling back.
- **Real push:** an iPhone with Docklet on the Home Screen over HTTPS, and Chrome on desktop. Not automated; recorded in this plan when done.
- **No sideways scroll** at 390 px on every new page.

**The run, 9 Dec 2026.** `go test` and vitest pass (the Mac's two old failures aside: disk free is Linux only, and chmod in a sandboxed temp folder). Against the fake engine and registry:
- a check found the board's seven updates and three not checked; pihole was skipped and came back with Undo;
- nextcloud (New build) and grafana (New version, its compose.yaml line changed) updated through Compose, and homeassistant (Major, standalone) was recreated from its settings; each left the list and the banner named the latest;
- a container that stopped after its recreate was rolled back on its own, its compose.yaml restored byte for byte (agent test);
- the alert engine's tests cover delays, quiet hours across midnight, bundling, reminders and the 09:00 digest; Web Push matches RFC 8291's example and decrypts in a round trip; ntfy, Discord and webhook requests were checked against a test server;
- screenshots are in `docs/screenshots/updates/` and `docs/screenshots/alerts/`; no page scrolls sideways at 390 px.

**Not done:** real push to a real iPhone and to Chrome over HTTPS, a real SMTP server, and updates against Docker Hub on a real engine (`make test-docker`). They need a machine with HTTPS and real devices.

## 7. Open questions

All answered on 9 Dec 2026: 7 and 8 as written, the rest as recommended.

1. **Registry credentials.** Private registries need a login, and Docklet doesn't store registry credentials yet (the Pull dialog's "Add credentials" link was left out in M1). **Answered (as recommended):** v1 checks anonymously, which covers Docker Hub, ghcr.io, quay.io and lscr.io public images; a registry that refuses is listed under "not checked" with "Needs a registry login". Registry credentials become their own later piece, shared with Pull.
2. **Check time.** The board shows checks at 04:00 and the digest at 09:00. **Answered (as recommended):** both fixed in v1, in the panel's time zone, with Check now for anything sooner; a setting can come later.
3. **Standalone containers.** Updating homeassistant (no Compose project) means recreating it from its inspect, as Watchtower does, which can miss options `docker run` set that inspect doesn't round-trip cleanly. **Answered (as recommended):** support it, with a note in the side panel ("Recreated from its current settings"), and keep the old container stopped and renamed until the new one is healthy, so a rollback is a rename.
4. **Database dumps.** The board has Docklet dump postgres to `/srv/backups/postgres` first. **Answered (as recommended):** postgres (`pg_dumpall`), mysql and mariadb (`mysqldump --all-databases`) via exec, written under a new `DOCKLET_BACKUPS` (default `/srv/backups`, mounted like the stacks folder), keeping the last 3 per container; a failed dump stops the update. Without the folder mounted, the step is skipped with an amber "No backups folder; not dumped" note.
5. **Unpin.** For an image pinned by digest, Unpin changes `name@sha256:…` to `name:<tag>` in compose.yaml, which needs a tag to go back to. **Answered (as recommended):** use the tag in the reference when there is one (`eclipse-mosquitto:2@sha256:…`), and hide Unpin otherwise.
6. **Editable rules.** The board shows When as text and Sends to as chips. **Answered (as recommended):** v1 thresholds are fixed; the switch and the Sends to chips (Push and each connected channel) are editable per rule.
7. **Restart from a notification.** iOS web push has no action buttons, and a Restart that runs from a lock screen without signing in would act on a stale cookie. **Answered 9 Dec 2026:** no action buttons. Tapping a notification opens the resource it's about (a container's logs, a host, a job, Image updates).
8. **Device names.** "David's iPhone" can't be read from a browser. **Answered 9 Dec 2026:** detected, with no Rename: "iPhone" and "Android" on phones, and the browser and system on a computer ("Chrome on Windows", as the board's This browser row already does).
9. **Release notes.** **Answered (as recommended):** GitHub releases only, found through the image's source label; no notes section otherwise. "Full notes ↗" opens the release page.
10. **Decisions table.** Add: image update checks read registries without pulling; Docklet only updates when asked, never on its own; Web Push is built in with no third-party service; alerts are kept in memory (the last 100) plus the activity log.

## 8. Assumptions

- Sample names, versions and dates on the boards are illustrative.
- Updates are per host: the page shows the host from the switcher, like every other page; the digest alert covers every host.
- Alert rules are for every host ("For every host" on the board); per-host rules are later.
- The rules engine runs on the panel, so alerts need the panel up; an agent that loses its panel can't alert, which is what Host offline covers.
- Docklet's own update check in Settings › General stays as it is and is not an alert in v1.
