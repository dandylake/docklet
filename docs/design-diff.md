# Differences from the design boards

Each M1 screen was compared with its board in `docs/design/png/` using screenshots of the built app at 1440 px, running against the fake Docker engine (`make dev-fake`), which serves the boards' sample data. This file lists the differences that were kept on purpose. Anything not listed should match the board; if it doesn't, it's a bug.

## All screens

- **Line height.** The app uses the browser's normal line height, like the boards. Fonts are Inter and JetBrains Mono from `@fontsource`, bundled with the app instead of loaded from Google Fonts, so a LAN-only install works offline. Glyphs can differ slightly from the PNGs because the boards were rendered with Google's builds.
- **Header items from later milestones.** Dashboard works, and the Docklet logo links to it. Files works since M2, Run… since M3 (it opens the Run page on the current host), and search since its own step (`docs/PLAN-SEARCH.md`), with the results page since `docs/PLAN-SEARCH-PAGE.md`.
- **Search results** have their own boards since 8 Dec 2026: see Search results below. `/` focuses the box from anywhere except a text field or the editor.
- **The host switcher (M5, not designed).** With one host, the page header names it as before. Once there are two, that name becomes a menu: each host with its status dot and "Remote · Offline · 6 containers", and on the Dashboard and Containers, All hosts ("2 hosts · 20 containers"). The choice is kept per browser, and links carry `?host=` so a shared link opens the right host.
- **All hosts (M5, not designed).** The Dashboard shows one host strip per host, each linking to that host's dashboard, over one Needs attention list with a Host column. Containers shows one section per host, each with its own table, project groups and actions. The other pages always show one host. Each section's table sizes its own columns, so State and CPU can sit a few pixels apart from one section to the next.
- **The notification bell (not designed for desktop).** The header has a bell between Run… and the gear, with the same list as the phone's bell (see Mobile · Home and Quick actions sheet): warnings and errors from the notices, plus the alerts on a full disk, image updates, failed jobs and new sign-ins. It opens a 380 px panel under the bell, styled like the menus, with Settings linking to Settings · Notifications. Clicking an item opens what it's about on its host; Esc, a click outside or a page change closes it. The amber dot means some arrived since the list was last opened in this browser.
- **Lost connection to Docklet** is not designed. When the live stream has been down for 4 seconds, a banner styled like the States board's "remote host offline" bar appears under the header: "Lost the connection to Docklet. Reconnecting; live updates are paused until then."

## 01 · Dashboard

- **Fills the window.** On the board the panels end at their content and leave the bottom of the screen empty, and on a shorter window Needs attention and Reclaimable space fall below it. From 1148 px wide, where each row fits on one line, the dashboard fills the window: the top row takes 3/5 of the height under the host strip and the bottom row 2/5. The chart grows with its row, the Top consumers, Events and Needs attention lists scroll inside their panels (the table keeps its header), and Reclaimable space scrolls as a whole. The page scrolls only when the window is shorter than about 600 px. Narrower than 1148 px the panels wrap and the page scrolls, as before.
- **Landing page.** The dashboard is at `/`. Sign-in, setup and the Docklet logo lead to it, and the last setup button reads "Go to dashboard", as on the board.
- **Known issue 1 fixed.** On the board the Top consumers columns drift because each row sizes its own cells. Here CPU and Mem / limit have fixed widths (52px and 112px, 12px apart) in the header and every row, so they line up. Memory against a limit uses the short form "1.2 / 1.5 GB".
- **Host figures need two read-only mounts.** In a container, Docklet reads the host's CPU and memory from its own `/proc`. The host's network and the free space on Docker's disk need `/proc:/host/proc:ro` and `/var/lib/docker:/host/docker-root:ro`, which `docker-compose.yml` now has. Without them Disk free and the Network chart show "—", with a hint that names the missing mount. Not designed.
- **Resource usage.** History is kept in memory for 24 hours and starts empty when Docklet starts, as the board's note says. Until the first samples arrive the chart reads "Collecting the first samples…". The axis is scaled to round values in binary units (4G, 8G, 40K) and memory is drawn against the machine's total.
- **Events.** The board shows one row per change. Docker sends several events for one change, so they are collapsed into one row:
  - stop, kill and die within 5 seconds become "stopped"; kill and die without a stop become "killed"; a die on its own stays "exited N";
  - an OOM kill absorbs its die and reads "OOM killed";
  - a die followed by a start within 10 seconds becomes "restarted", and repeats within 10 minutes count up as "restarted ×N";
  - a health status that repeats is shown once.
  The log is replayed from Docker for the last 24 hours when Docklet starts. With no events the panel reads "No state changes yet."
- **Needs attention.**
  - Rows are ordered crash loop, out of memory, dead, unhealthy, then exited with an error; newest first within each.
  - Detail is written from the container's state ("Exits with code 1 a few seconds after start", "Killed at its 512 MB limit (exit 137)", "Health check failed 3 times in a row").
  - Since comes from the event log, or from Docker's timestamps when the log doesn't reach back far enough.
  - A non-zero exit, which the board doesn't show, gets a red "Exited (N)" pill and Restart. A dead container gets Remove…, which opens the Containers board's remove dialog.
  - Container names link to their page.
  - The empty state, not designed, reads "Nothing needs attention." and lists what would show up.
- **Reclaimable space.**
  - Sizes are worked out only when you press Calculate, because `/system/df` can be slow, as on the Volumes page. Until then the panel reads "Not calculated yet. It can take a while on a busy machine." Afterwards the header link reads Recalculate.
  - "Unused images" counts dangling images and tagged images no container uses, like `docker system df`. Review and prune lists them one by one: untagged ones are ticked by default and tagged ones are not, because those may be wanted again.
  - "Stopped containers" means containers that exited cleanly or never started. Ones that exited with an error are left out, because they are listed under Needs attention and their logs may still be wanted.
  - "Unused networks" leaves out Docker's built-in networks and shows "—" for size, since networks take no disk space.
- **Prune runs as a background job.** Background jobs were planned for milestone 3 and arrive here instead. The dialog removes exactly the items that were ticked, checking each again first. Review and prune follows the job itself (see Review and prune below); closed, the job carries on as a progress toast that reads "Freed 2.9 GB · 4 unused images, build cache and 1 stopped container." when it ends. The entry goes to the activity log and the sizes are recalculated.

## 10 · First-run setup

- **Email instead of Username** in step 2 (plan decision 1).
- **Step 2's password fields** have a show/hide button, which the board doesn't show. The confirm field shows "The passwords don't match." under it once it has been left.
- **Strength meter wording.** The board shows one state, "Strong · 21 characters" with three bars. The rules behind it aren't specified, so they are based on length, since the page recommends passphrases: under 12 characters is red "Too short · N of 12 characters" with one bar; 12–15 is amber "Fair" with two; 16–23 is green "Strong" with three; 24 or more is green "Very strong" with four. Common words, short repeats or fewer than 5 distinct characters show amber "Easy to guess" with one bar. The server only enforces the 12-character minimum.
- **"Exposure guide" link** under the card is left out: the guide doesn't exist yet. The sentence stays.
- **Turn on 2FA** stays enabled, as on the board. With fewer than 6 digits it says "Enter all 6 digits from the app." The code is also submitted on its own once the sixth digit is typed or pasted.
- **Last step's button** reads "Go to dashboard", as on the board. Until "I've stored these codes somewhere safe" is ticked it's disabled, styled as on the board.
- **Errors** (wrong or expired setup code, wrong 2FA code) use the red alert box from the Sign in board, which the Setup board doesn't show.
- **Reloading during steps 3 or 4** leaves setup and opens the Dashboard, since the account already exists. 2FA can be turned on from Settings · Security.

## 11 · Sign in

- **Email instead of Username** (plan decision 1). The error reads "Wrong email or password." The board's "N more attempts before sign-in from this IP is paused for 15 minutes" sentence is added from the fifth failed attempt on, when it starts to matter. A paused IP sees how long it has to wait.
- **"Show wrong-password state"** is a canvas toggle and isn't built (plan, section 8).
- **The subtitle** is Docker's host name and the address in the browser's location bar, for example "homelab-01 · docklet.example.com".
- **The password field** has a show/hide button.
- **The recovery code step** also has "Remember this device for 30 days", so both ways of signing in behave the same.
- **Verify** submits on its own when the sixth digit is typed or pasted.

## 02 · Containers

- **Order.** Projects are listed alphabetically with Standalone last. Within a group (or the whole list with Group: None), containers that need attention come first, then running, then stopped, each by name. The board's order isn't alphabetical and no rule is given.
- **"1 needs attention"** on group rows, not the board's "1 need attention" (plan, section 8).
- **Files** in each row opens the container in Files. Stopped containers can't be browsed (listing runs programs inside them), so their Files button is disabled with "Start it to browse its files". The empty state's Run… opens the Run dialog (since M3).
- **Ports of stopped containers.** The board shows 8081 for the OOM-killed imgproxy. Docker only reports published ports for running containers, so stopped ones show "—". Ports bound to 127.0.0.1 show as plain text, not links. Ports link to the same host name the browser used to reach Docklet.
- **State words.** Beyond the board's five, these follow plan section 8: "Starting" (health check not yet passed) with a green dot, "Paused" in amber, "Exited (N)" in red for a non-zero exit, "Created" and "Dead". "Needs attention" counts unhealthy, crash loop, OOM killed, non-zero exits and dead.
- **While an action runs**, the row's state reads "Stopping…", "Starting…" or "Restarting…" and its button shows a spinner. A toast reports the result ("Stopped grafana · Took 1 second.") or Docker's error.
- **The ⋯ menu** holds Restart, Details and Remove… (plan decision 5).
- **Remove dialog.** The status pill shows the container's actual state ("Unhealthy", "Running"), not always "Running", and only while it's running. The volume sizes come from Docker's disk usage and appear when it answers (it can be slow on big hosts). Containers that aren't running get "Remove" instead of "Stop and remove". Selecting several and pressing Remove… opens the same layout for all of them, listing each container with its state (plan decision 4). The dialog opens with Cancel focused, so Enter doesn't delete.
- **Filters are in the URL** (`?state=attention&q=plex&group=none`), so a reload or a shared link keeps them.
- **Scrolling.** The title, filters and footer stay put and the table scrolls under its pinned header. On the board the whole panel scrolls.

## 03 · Container detail

- **Browse files** opens the container in Files; for a stopped container it's disabled with "Start it to browse its files". The ⋯ menu adds **Download filesystem (.tar)** (Docker's export, which works stopped), as the plan's "can't be browsed" state needs.
- Each mount's **Browse**: a volume opens as itself. A bind mount opens in the Docklet host folder that contains it when there is one (the paths have to match, so when Docklet runs on the host, or the folder is mounted into Docklet at the same path), else inside the running container at the mount's target. A bind mount of a stopped container has nowhere to open, so its Browse is disabled.
- **The ⋯ menu** holds Copy ID, Download logs and Remove… (plan decision 5). Remove uses the Containers board's dialog and returns to the list.
- **Start, Stop, Resume.** The second button reads Stop while the container runs or restarts, Start when it's stopped, and Resume when it's paused. Restart is disabled while it's stopped.
- **The breadcrumb** shows the Compose project when there is one ("Containers / cloud"), otherwise just "Containers".
- **The status pill** uses the same words and colours as the list (green Running, amber Unhealthy or Paused, red Crash loop, OOM killed, Exited (N), grey Exited (0) or Created).
- **Height** (asked for after M1). The tools panel fills the height left under the summary, and Logs, Console, Stats and Details scroll inside it, so the page itself doesn't scroll. The board gives it a minimum of 560px and lets the page grow. When the sidebar sits beside it and is taller than the screen, the sidebar scrolls on its own. In a narrow window, where the sidebar drops below, the panel is one screen tall.
- **Jump to latest** (asked for after M1). When the log or console isn't following, a blue "Jump to latest · 12 new" button floats at the bottom of the output. It scrolls back down and follows again. Scrolling up with the wheel or ↑, PgUp or Home pauses at once, and End resumes. A new console command always scrolls to its output.
- **Logs.** "Last 500 lines" opens a menu with 100, 500, 1,000 and 5,000 (plan, section 8). The browser keeps the newest 10,000 lines. Scrolling up pauses following. New lines wait, and the button reads "Paused · 12 new", until you press it or scroll back to the bottom. When the container stops or starts again, a grey "— grafana stopped —" or "— grafana started again —" line marks it, and following carries on. Text that matches the filter is highlighted. Download saves the whole log as a file, with timestamps if they're on and only the chosen stream.
- **Log colours.** The board paints every stderr line red. Most images write ordinary lines to stderr (Postgres, nginx and Apache, Go, Python and Node loggers), so the colour comes from the line itself instead: red when it reads as an error (`ERROR`, `FATAL`, `[error]`, `level=error`, an exception or panic), amber for a warning, and the usual grey otherwise. A stderr line keeps a faint bar on its left edge, tinted with the line's colour.
- **Console.** "user: root" and the folder are buttons you click to type a different user or folder. They default to the container's configured user (else root) and its working directory. While a command runs, Run becomes Cancel. A stopped container shows "nextcloud isn't running. Start it to run commands." and the command field is disabled. An image without `sh` gets "This image has no shell (sh), so the console can't run commands in it."
- **Stats** (plan decision 7). The charts fill from when you open the page, keep up to an hour, and say "since opened" rather than "last 1 hour". They're laid out two by two; the board's auto-fit grid would put three in the first row and one alone below at this width. Without a memory limit the Memory chart says "No memory limit set" and has no dashed line. A stopped container shows "Stats appear while grafana is running."
- **Details.** A stopped container also gets a Finished row with its exit code. Reveal shows every `KEY=value` and turns into Hide.
- **Sidebar.**
  - Health check shows "Healthy" in green, "Starting", or "N failures in a row" in amber, and is left out when the image has no health check.
  - Ports bound only to 127.0.0.1 say "local only" and have no Open button. Exposed but unpublished ports say "not published".
  - Read-only mounts say so.
  - Labels show six at first, with "Show all N".
  - An empty section says so ("No mounts.") instead of disappearing.
- **The KPIs** show "—" while the container isn't running. A stopped container with a memory limit shows "limit 512 MB", as in the list. Restarts turn red above 2.
- **A removed container** shows "nextcloud was removed" with a way back to the list. A wrong name in the URL shows "No container called …".

## 05 · Images

Compared with `png/05-images.png` (list, inspect panel, Pull dialog).

- **Order.** Images are sorted by size, largest first. The board's sample list is roughly in that order but has no stated rule.
- **Run…** opens the Run dialog (since M3) with `docker run -d --name <last part of the image name> <image>` filled in. An untagged image starts from `docker run -d <short ID>`.
- **Prune unused…** opens Review and prune with only Unused images: untagged ones ticked, tagged ones not. There's no designed dialog of its own. When disk usage hasn't been calculated yet, or something was pruned since, the dialog calculates it first with a spinner. It runs the same prune job, with the same activity entry.
- **Used by chips** show each container's real state: a green dot when it's up, a grey dot otherwise. The board shows every chip green.
- **Chips are links** to the container's page.
- **Remove… on an in-use image** is disabled. Its tooltip names the containers and says to remove them first. The board shows only the disabled colour.
- **Remove dialog** uses the Remove container layout. The text says what will actually happen:
  - an untagged image is deleted;
  - a tag that shares its image with another tag is only untagged ("The image stays, because … still points to it");
  - otherwise the image is deleted.
  For several images, the dialog lists them with sizes.
- **Selection bar.** Remove… skips images in use; the note says how many will be skipped. "Pull newer" pulls each selected tag again as one background job with one progress toast ("jellyfin:10.10 · 2 of 5"), then reports which tags got a newer image. A tag that can't be pulled doesn't stop the others; the toast turns amber and names it.
- **Inspect panel** shows real image data:
  - Platform includes the variant when there is one (e.g. linux/arm64/v8).
  - "Also tagged" lists other tags that point to the same image.
  - Every image shows its layers. The board only has sample layers for nextcloud.
  - Layer commands drop the `/bin/sh -c #(nop)` prefix.
- **Pull dialog:**
  - The platform list starts with "Auto (linux/amd64)", naming the engine's own platform.
  - Errors from the registry (not found, unauthorized) show inline and the dialog stays open.
  - The pull runs as a background job in Docklet, so it keeps going when the dialog or the tab closes, as the dialog's "Keeps going if you close this." promises. "Run in background" closes the dialog and its progress moves to a toast, which becomes a success or error toast when the pull ends. Another tab sees the same toast. While the dialog is open it shows the progress itself and no toast appears.
  - Pulling an image that's already current shows "nginx:1.27 is already up to date" in the progress box.
  - **Cancel pull** (asked for after M1, not on the board). While a pull runs, the footer has Cancel pull next to Run in background, and the progress toast has a Cancel action. The States board's pull toast has no action. Docker stops downloading, and the image isn't added. The dialog then reads "Cancelled pulling nginx:1.27" and Pull tries again. A toast reads the same. For several images it says how many were pulled before it stopped. Cancelling isn't confirmed: nothing is removed, and the activity log records it as cancelled.
  - The "Private registry? Add credentials" link is omitted: registry credentials aren't in M1.
- **"3 weeks ago".** Relative times now use weeks between 7 and 29 days, as the board does. This applies everywhere.

## 06 · Volumes

Compared with `png/06-volumes.png` (list, inspect panel, Create volume dialog).

- **Sizes on demand.** Sizes show "—" until you press Calculate in the footer (plan decision 6). Calculate calls `/system/df`, which can be slow on big hosts. Afterwards the footer reads "Sizes calculated N min ago · Recalculate", as on the board. The size total in the subtitle appears only once sizes are known. Sizes are kept while the tab stays open.
- **Order.** Named volumes are sorted by name, with anonymous volumes last. Once sizes are known, the list is sorted largest first, as on the board.
- **Browse** (row) and **Browse files** (Inspect panel) open the volume in Files. **Download backup** in the panel starts at once, since the panel's note about databases is right there. **Download backups** in the selection bar (reading "Download backup" for one) asks first, with that note, when a running container uses any of them; otherwise it starts at once. Several volumes come as one .tar.gz with a folder each.
- **Volumes only Docklet's helpers hold** (plan decision 2) show as unused, are offered by Review and prune…, and can be removed: Docklet takes its helper away first. Helpers never appear in Used by, or in a network's containers.
- **Prune unused…** opens Review and prune with only Unused volumes, all ticked, so it opens red and asks for the "I understand" check before Delete and prune. There's no designed dialog of its own. When disk usage hasn't been calculated yet, or something was pruned since, the dialog calculates it first with a spinner. It runs the same prune job, with the same activity entry.
- **Used by chips** show each container's real state and link to the container. A container that mounts the volume twice gets one chip.
- **Remove… on an in-use volume** is disabled. Its tooltip names the containers.
- **Remove dialog** uses the Remove container layout, with "Deletes its data permanently." in red (plan decision 4). For several volumes, the dialog lists them with their sizes when known. Bulk Remove skips volumes in use; the selection note says "N in use and can't be removed", as on the board.
- **Inspect panel:**
  - Labels lists every label, one per line, or "none". The board shows only the Compose project.
  - Driver options appear when the volume has any.
  - Mount cards link to the container.
- **Create volume:**
  - The name starts empty, with the board's example as placeholder text.
  - An invalid name is flagged under the field.
  - The Driver list holds `local` plus any volume plugins Docker reports.
  - A bad options or labels line names its line number ("Labels, line 2: use key=value.").
  - For `local`, a hint under Driver options shows how to bind a host folder.
  - Docker silently returns the existing volume when a name is taken, so Docklet checks first and says "A volume named … already exists."
  - After Create, a toast confirms and the new volume opens in the panel.
- **Dates.** Month names are three letters everywhere ("14 Sep"), as on the boards. The browser's en-GB format would write "Sept".

## 07 · Networks

Compared with `png/07-networks.png` (list, inspect panel, Create network dialog).

- **Order.** Custom networks are sorted by name, then the built-ins: bridge, host, none. The board's order (proxy first) has no stated rule.
- **Membership** comes from the container list, so the chips show stopped containers too, dimmed, as on the board.
- **Origin line:**
  - "Compose project · X" comes from Compose's label.
  - "Created in Docklet" comes from the `docklet.created=true` label that Create network adds.
  - Other custom networks show "Created <date>".
  - "· external in N projects" counts the Compose projects of connected containers that aren't the network's own.
- **Remove… stays focusable** when it can't be used, as on the board (`aria-disabled`). Its tooltip says "Built into Docker" or "Disconnect its containers first".
- **Remove dialog** uses the Remove container layout (plan decision 4). It says that Compose projects that use the network as external won't start without it.
- **Inspect panel:**
  - IPs come from the network's inspect. Stopped containers show "stopped" instead of an IP.
  - Options appear when the network has any, and labels are listed one per line.
  - The note under the members gives a real example from this network ("for example http://grafana:3000", using the first running container and its lowest port). The board's sentence about the reverse proxy is dropped, since it only fits a proxy network.
  - Built-in and internal networks get their own notes. For example, containers on the default bridge can't reach each other by name.
- **host and none** have no Connect container… or Disconnect, because Docker refuses both.
- **Disconnect** acts right away, as the board shows, and confirms with a toast. It isn't destructive: you can connect the container again.
- **Connect container… (no design).** A small dialog:
  - Container picker: containers not on the network yet, excluding ones on host or none.
  - Optional IPv4 address, checked against the subnet.
- **Create network:**
  - The name starts empty, with the board's example as placeholder text.
  - Subnet must be CIDR. Gateway must be an IPv4 address inside the subnet, and needs a subnet.
  - "Usable from Compose projects" sets `Attachable` (plan decision 9). Every network created here gets the `docklet.created=true` label.
  - **Added:** for macvlan and ipvlan, an optional "Parent interface" field (sets `parent`). Without it, Docker uses a dummy interface and the LAN can't reach the network, which defeats the point of those drivers.
  - The driver cards are a radio group (arrow keys move between them).
- **Prune unused…** opens Review and prune with only Unused networks, all ticked. There's no designed dialog of its own. When disk usage hasn't been calculated yet, or something was pruned since, the dialog calculates it first with a spinner. It runs the same prune job, with the same activity entry.

## 12 · Settings · Security

Compared with `png/12-settings-security.png`. M1 built Password, Two-factor authentication and Active sessions (plan decision 3). M4 adds the connection checks and sign-in activity.

- **Not in M1:** General, Hosts and About were shown in the Settings menu but dimmed. Activity log arrived in M3 (board 15, below), General and About in M4. Hosts arrived in M5 (board 14, below).
- **How you're connected (M4):**
  - The header reads "<the address you opened> · from <your IP>", plus "via trusted proxy <peer>" when a trusted proxy forwarded the request.
  - The four checks come from `GET /api/connection`, worked out for the request itself:
    - **HTTPS:** green when encrypted. Plain HTTP is red from a public IP and amber otherwise.
    - **Trusted proxy:** green when used. Amber when forwarding headers arrive from a peer that isn't trusted, naming DOCKLET_TRUSTED_PROXIES. Grey when requests come straight in.
    - **Two-factor:** green when on, amber when off.
    - **Port:** read from how Docklet's own container publishes its port. Amber when it's open on all interfaces and you came through a proxy. Grey when that's how you're reaching it. Green when it's bound to one address or not published. "Can't tell" outside a container.
- **Recent sign-in activity (M4):**
  - Lock times are never shown in the server's clock, which is UTC in a container. The log stores "locked for 15 minutes", and this list shows a live lock's end. The sign-in page shows "paused until 16:18" in the browser's time, worked out from Retry-After.
  - Shows the last five sign-in entries from the activity log, with the board's Signed in / Failed / Locked colours.
  - A Locked row's note shows the live lock's end in Docklet's time zone, not the time stored when it was logged. Unlock IP appears once per IP while the lock lasts and logs "Unlocked IP" in the activity log.
  - "Full activity log →" opens the Activity log filtered to sign-ins over all time.
- **Port check behind `deploy/compose.https.yml`:** green ("Port 9000 isn't published"), because that file removes Docklet's `ports:`. It turns amber when a port is still published next to the proxy.
- **Exposure bar (M4, from the board's banner note):**
  - Appears on every page only when your IP is public: "plain HTTP from the internet" first, otherwise "Two-factor sign-in is off".
  - Links to the Exposure guide and Security.
  - × hides that warning in this browser for 30 days.
- **Password:**
  - The subtitle reads "Account <email> · last changed N ago" (plan decision 1). It reads "set from DOCKLET_PASSWORD" when the password came from the environment.
  - Change password opens the three fields inline, as on the board, and the button turns into Cancel.
  - Show/hide toggles on the fields, as on the sign-in pages.
  - Errors show inline (wrong current password, too short, mismatch). Success shows a toast saying other sessions were signed out.
- **Two-factor:**
  - Turn off… and Generate new codes… use the Dialogs board's "Confirm it's you". The board's second sentence ("Asked for: …") reads as a note to developers, so each action says what happens instead:
    - turning 2FA off signs out other sessions and forgets remembered devices;
    - new codes replace the old ones.
  - New recovery codes show in a dialog with Download .txt and Copy, the same as the last setup step. Done stays disabled until "I've stored these codes somewhere safe" is ticked.
  - Set up 2FA (no design) opens a dialog with setup's QR, key and code check, then the recovery codes. The setup page and this dialog share one component.
  - With 2 or fewer recovery codes left, the count turns amber and adds "generate new ones soon".
- **Active sessions:**
  - The second line under the browser shows only the OS. There's no place, since Docklet has no GeoIP (plan decision 3).
  - "Sign out all other sessions" is disabled when there are none.
  - Sign out acts right away with a toast, as on the board. It's reversible: you sign in again.
  - The list refreshes after password and 2FA changes, which end other sessions.
  - Times: "Today 05:02" / "Yesterday 21:15" / "1 Dec"; "Now" / "2 hours ago" / "Yesterday"; "Until 2 Jan".
- **Header:** the gear gets the board's blue ring on Settings pages.

## 08 · Files

Compared with `png/08-files.png`. Step 7 of M2 builds the explorer: locations, path bar, table, selection, keyboard, filter, hidden files and status bar. The board's other parts come in later steps.

- **The States board's "can't be browsed" card** shows in place of the table for a container whose image has no shell, `find` or `stat`: Download (the whole filesystem as .tar) and an Open volume row per volume, as on the board. A container that stopped since its Files link was followed gets the same card, titled "imgproxy isn't running", with Download and a link to its page to start it.
- **Without Docker**, Locations still lists the host folders and they work. A note under them says volumes and containers aren't listed because Docker can't be reached.
- **The action bar** with no folder showing (an error, a container that can't be browsed) has New file, New folder and Upload disabled.
- **Edit** in the row menu opens any file in the editor (the editor explains binary and large files itself); it's disabled for folders, special files and broken links. Its key hint E works on the cursor row. Open does the same for files that don't preview in a new tab.
- **Uploads** (the panel on board 08):
  - Upload opens the file picker for files. Folders are uploaded by dropping them; the picker has no folder mode, to keep the board's single button.
  - The panel sits above the status bar, bottom right, over the table. Its header shows "Uploading 3 files · 61%" with Cancel all, then "Uploaded 3 files" (with "· 1 skipped", "· 1 not uploaded") and a close button once nothing is left to do. A chevron folds the list away.
  - Each row:
    - Its state: a percentage, Waiting, Exists, Paused, Failed, Done, Skipped or Cancelled.
    - A bar, and a line such as "Chunk 3 of 5 · 312 MB of 486 MB · resumable".
    - × cancels that file and removes what arrived.
  - A name already there doesn't wait for its turn: the upload tries it, then shows "Exists · already in site-v2" with Skip and Replace while the other files go on. The board's "asks before overwriting hero.mp4" detail for a waiting file isn't shown, since Docklet only knows once it tries.
  - After three failed tries a file shows Paused with "Connection lost at chunk 3 of 5. Resuming continues from there." and Resume. When the panel isn't on screen (another page), this is the States board's "Upload failed" notification with Resume. Finished uploads then end with a notification, "Uploaded 3 files into /data/www/site-v2".
  - Closing or reloading the tab during an upload asks first. Choosing the same files again afterwards resumes them.
  - The folder reloads as uploads into it finish.
- **Subfolders (not designed).** A Subfolders switch sits after the filter box. On, the box's placeholder reads "Search below this folder", and from two characters the table gives way to what was found: each match by its path from the open folder ("web/compose.yaml"), with size and modified, sorted by path. A line above says "3 matches below /stacks", or "Searching below /stacks…", and adds "Stopped early, refine the search" in amber at 500 matches or 10 seconds. A container that can't run `find` says "Can't search this container: it has no find program." A folder opens; a file opens its folder with it selected. Starting a search clears the selection, and the row keys are off until the filter is cleared.
- **Opening a search result** (`?select=name`) selects that file and moves the cursor to it, once: the parameter then leaves the address. The filter is cleared, and hidden files are shown for the session if the file is hidden.
- **Drop to upload** (board 18): the overlay covers the whole Files panel, not just the table, and appears for files dragged in from the computer anywhere on the page. Dropped folders keep their structure; empty folders inside them aren't created.
- **Copy, Cut and Paste:**
  - Copy and Cut, from the buttons, the row menu or ⌘/Ctrl+C and X, remember the selection. Cut rows show dimmed.
  - Paste (⌘/Ctrl+V, or the button when nothing is selected) copies or moves them into the folder shown, from any folder, volume or container. Its tooltip says what it holds ("Paste 2 items cut from /www/site-v2").
  - What was cut is cleared once moved; what was copied can be pasted again. The clipboard lasts for the browser tab, reloads included.
  - Pasting a copy into the folder it came from gives "That's the folder they're already in. Choose another one." Duplicating in place isn't supported.
  - Names already there open "Replace compose.yaml?" (or "Replace 3 items?", with the names), with Skip and Replace, opening on Cancel.
  - The row menu's key hints read ⌘C and ⌘X on a Mac and Ctrl+C and Ctrl+X elsewhere.
- **Drag to move** (no design):
  - Rows can be dragged onto a folder row or onto any part of the path above. They move there, or are copied with Ctrl or ⌥ held.
  - The target is outlined in blue. Dragging a row that's selected takes the whole selection.
  - The Locations panel isn't a drop target. Paste covers moving to another location or another host.
- **Across hosts (M5, no design):**
  - Copy or cut on one host, then paste in another host's Files: the label reads "Paste 2 items copied from nas-01:/srv/media". A cut moves them.
  - The panel streams the items from one agent to the other as a tar. The job shows bytes against the total, its notification and activity entry read "files:/ → nas-02 · srv:/", and both hosts' folders reload when it ends.
  - A move deletes from the first host only what fully arrived. Anything else stays, and the notification says what.
  - Names already there get the same Skip / Replace question as on one host.
- **Locations panel:**
  - Folders show their real path on the right, cut short with … when long. The board shows `/data`.
  - Volumes:
    - Volumes no container uses say "unused", as on the board.
    - Volumes in use show a size only when it's known. Docklet keeps sizes for unused volumes only (from Calculate on the dashboard), so in-use volumes show none, where the board shows 2.4G and 1.9G. Working those out would mean a slow `system df` call on every visit.
  - Containers lists running containers only. One without `find` or `stat` is dimmed, and its tooltip says why.
  - Since M5, each other host has a "nas-01 · Remote · 6 locations ›" row, as on the board, which opens that host's Files. An offline host's row reads "offline". The host line says Local or Remote from the host itself.
- **Table:**
  - Column headers sort the table: click again to reverse. Folders always come first, and names sort naturally (file2 before file10).
  - The name links into folders. For files it opens a preview, where there is one.
  - Symlinks show their target after the name ("→ /target").
  - Hovering the time shows the full date. Hovering the owner shows the group when it differs.
- **Row menu:** it acts on the selection when its row is part of it, else on that row alone, which it then selects.
- **Selection and keyboard** (no design):
  - Clicking a row selects it alone. ⌘ or Ctrl-click adds a row. Shift-click selects a range. Double-click opens. The checkboxes work as on every other table.
  - Arrow keys move a cursor, shown as a blue bar on the row's left edge, and Shift+arrows extend the selection. Space selects, Enter opens, Backspace or Alt+↑ goes up a folder, ⌘/Ctrl+A selects everything shown, and Esc clears.
  - F2 renames. Delete, or ⌘/Ctrl+Backspace, opens Delete. The row menu's hint for Delete… reads "⌘⌫" on a Mac and "Del" elsewhere, not the board's "⌫": plain Backspace goes up a folder, as in most file managers.
  - The selection empties when you change folders, and drops rows the filter or Hidden files hides.
- **Path bar:**
  - Back and Forward follow the browser's history, and each folder has its own URL (`/files?t=…&path=…`). Back is disabled on the first folder you opened.
  - Each part of the path is a link.
- **Filter this folder** filters names as you type. With no match it shows the usual "Nothing matches" state. The status bar counts only the shown items.
- **Hidden files:**
  - The switch is remembered in this browser.
  - Half-finished uploads (`.docklet-upload-*`) count as hidden.
  - An empty folder says "This folder is empty". One with only hidden files says to turn on Hidden files.
- **Status bar:**
  - The left side gives the real path (from the agent), which for volumes and containers isn't the location name.
  - Free space shows for host folders only.
- **Missing folder:** a folder that's gone (deleted, or an old link) shows "This folder isn't there" with a link to the top of the location.
- **Other screens:** the last location used is remembered, and `/files` with no location opens it, falling back to the first folder.

## 09 · File editor

Compared with `png/09-file-editor.png`, and the editor cards on `png/18-states.png`. Step 10 of M2.

- **Monaco** is bundled and loads the first time the editor opens (decision 1 in PLAN-M2): the editor core, find and replace, multi-cursor, folding, the diff view and plain highlighting for 35 languages, about 875 KB gzipped. JSON and Nginx have small highlighters of Docklet's own, since Monaco has none without its language services. Its find widget, minimap and context menu are Monaco's own, in the board's colours, rather than redrawn as on the board.
- **Colours:** keys blue, quoted and unquoted values green, numbers amber, comments grey italic. Monaco's YAML highlighter colours every value as a string, so the board's white unquoted values (`unless-stopped`) show green.
- **Changed lines:** green bars at the left edge, as on the board, for added and changed lines since the last save, also shown in the minimap. Deleted lines get a small red tick. The marks are measured against the last save, not the file as first opened.
- **Top bar:** the path reads "homelab-01 · files / www / site-v2 / compose.yaml", with the location's name, as the explorer's breadcrumb does. The language picker is a menu of the 35 languages (the current one ticked). Find shows pressed while Monaco's find widget is open. Wrap is remembered per browser. Save reads "Save Ctrl+S" off a Mac. Save & redeploy shows for Compose files (`compose.yaml`, `docker-compose.yml`, …). It works for a project's file in the stacks folder, wherever Files reaches it from: it saves any unsaved changes, then runs `docker compose up -d` for the project in the background, without pulling. Progress and the outcome show in a notification with View output, and the button spins until the job ends. Other Compose files show it disabled with "Only for projects in the stacks folder". A folder with several Compose files deploys the one Compose reads first, so on the others the button is disabled with "Compose reads compose.yaml in this folder, not this file". (Since M3.)
- **Tabs:** the unsaved dot turns into × on hover, as in desktop editors. Middle-click closes a tab. Two open files with the same name show their folder after the name. Switching tabs replaces the address rather than adding history steps.
- **Unsaved changes:**
  - Closing a tab with changes asks "Save changes to compose.yaml?" with Cancel, Don't save (red) and Save. No board has this dialog; it follows the standard layout, Cancel focused.
  - Unsaved text stays in the page's memory, so going back to Files and returning to the editor loses nothing. Reloading or closing the browser tab asks first (the browser's own prompt). After a reload the tabs come back, read from disk again.
- **Changed on disk** (the board's conflict banner):
  - The editor checks the file when you come back to the browser tab, when you switch to its tab, and every 30 seconds, as well as on save (409). The banner then shows before you save, as on the board.
  - With no unsaved changes, the editor takes the new text instead of showing the banner, with an info notification ("Reloaded compose.yaml").
  - The time reads "at 05:24", or "on 3 Dec at 05:24" before today.
  - Compare shows Monaco's diff view in place of the text, labelled "On disk" and "Yours". Your side stays editable, and Ctrl+S still saves. Compare turns into Close compare.
  - Reload from disk replaces the text as one edit, so Undo brings your changes back. Overwrite saves over the disk's version.
- **Refusal states** (board 18) fill the text area as cards:
  - Binary: Download and Open as text anyway.
  - Too large: "The editor opens files up to 5.0 MB (set with DOCKLET_MAX_EDIT_MB)", since the Settings → General limit arrives with M4. View last 1,000 lines opens them read-only, under a banner ("Showing the last 1,000 lines of access.log (6.0 MB), read-only.") with Download. The status bar adds "Read-only".
  - Couldn't save: shown as a red banner over the text rather than a card, because the text has to stay visible and editable. Its wording follows the reason the agent gives: permission denied ("Docklet isn't allowed to write default.conf or its folder. The file is owned by 1000 with mode 0444."), read-only filesystem, or a single file mounted from the host. "Save as a copy…" asks for a path in the same location (another folder is allowed), prefilled with "default (copy).conf" next to the original. The tab then edits the copy, as Save As does. "Copy changes" copies the whole text to the clipboard. An × dismisses the banner.
  - Other save failures (network, the agent unreachable) are an error notification; the text stays.
- **Status bar:** "Spaces: 2" or "Tab size: 4" comes from Monaco's indentation detection. Size, mode and owner are the file's as last read or saved. The board's "Preview: file changed on disk" is the mockup's own switch and isn't built.
- **Fallback:** when Monaco can't load, a plain text box with the same tabs, saving, banners and status bar (no highlighting, gutter marks or Find), under an info banner saying so.

## 17 · Dialogs · Files

Compared with `png/17-dialogs.png` (Delete, Permissions, Move to, New folder, New file) and the Extract dialog on `png/08-files.png`.

- **Delete N items?**
  - Folders show "folder · 1,282 files · 11.8 MB" once counted, and "counting…" until then. Delete stays disabled while counting.
  - Typing a name is asked for over 1,000 files. With several folders, it's the name of the one holding the most files. A folder that couldn't be counted, or whose count stopped at 100,000 files, also asks for its name.
  - The header's path loses its start, not its end, when space is short. The full path shows on hover.
  - The dialog opens with Cancel focused, as other red dialogs do. When a name has to be typed, the field gets focus once counting ends.
  - One item: "Delete assets?" and "Delete assets".
- **Permissions:**
  - The Numeric field can be typed into: three or four octal digits (with setuid, setgid and sticky in the first). Ticks and letters follow what's typed.
  - Owner and Group take numeric ids, shown as "1000 (deploy)" when a name is known. A name alone (www-data) is refused with "Owner and group are numeric ids, like 1000.": Docklet can't look names up on the host.
  - "Apply to everything inside" is added for folders, with: "Folders inside get these permissions. Files keep Run only where they already had it." (plan decision 6).
  - Several items: the header says "3 items". If their permissions differ, a note says Apply gives them all the same, and only a changed mode is sent. Owner and group fields left empty keep each item's own.
- **Move N items to…:**
  - Known issue 2 fixed: the destination line is the real path the agent reports (`→ /data/www/archive/`), never `/data/files/…`. A long path loses its start.
  - The tree starts open down to the current folder. "current" can be opened but not picked; folders being moved say "selected" and can be neither picked nor opened.
  - Volumes are in the tree, with "volume" on the right, as on the board. Containers aren't.
  - Since M5, other hosts follow as roots ("nas-01 · 6 locations"). Opening one lists its folders and volumes, and picking a folder there copies or moves across hosts.
  - New folder makes the folder inside the picked one, then picks it. It's disabled until a folder is picked.
  - Arrow keys move through the tree, → and ← open and close, and Enter or Space picks.
  - Items already at the destination: the dialog lists them with "Skip them" and "Replace them" (in red), as Extract's Ask does.
- **New folder, New file, Rename:**
  - The "already exists" error appears as you type, naming what's there ("A folder named css…" or "A file named…").
  - Other problems are explained the same way: an empty name, `/`, `.` or `..`, and over 255 bytes.
  - New file's "Open in the editor after creating" starts ticked, and the choice is remembered per browser.
  - Rename (no design) uses the New folder layout, titled "Rename nginx.conf". The name is selected up to its extension (`nginx` of `nginx.conf`, `backup` of `backup.tar.gz`). Rename is disabled until the name changes.
- **Extract** (board 08):
  - It uses the standard dialog layout: the title "Extract site-v2.zip", with "128 files · 24.3 MB unpacked · zip" at the right of the header rather than under the title, and Cancel and Extract in the footer.
  - "Into a new folder" uses the archive's name without its extension, or "site-v2 (2)" when that's taken.
  - "If a file already exists" (Ask, Skip, Overwrite) only shows for "Into this folder": a new folder has nothing to replace.
  - Ask checks before starting. If anything is already there, it lists the names with "Skip them" and "Replace them". One name reads "site-v2 is already in this folder." with "Skip it" and "Replace it".
  - A damaged archive says so and Extract stays disabled. One too large to look inside within 5 seconds can still be extracted.
- **Compress** (no design) follows the Extract dialog:
  - The header shows "1 folder · 2 files (14.3 MB)". Folder sizes aren't counted.
  - The name starts as the item's name, or the folder's for several items, with the format's extension and " (2)" when it's taken. Changing the format changes the extension. Until you edit the name, it's suggested afresh.
  - Format is a segmented control: zip, tar.gz or tar. The archive goes into this folder, as the line under it says.
- **All of them:** jobs (delete, move, copy, extract, compress) close their dialog once started and show progress in a notification, with Cancel where the job can be cancelled. Delete can't be. The folder reloads when the job ends.

## 04 · Run

The board changed on 6 Dec 2026: Run is a page with Run and Templates tabs instead of a dialog, and Compose templates were added. Compared with the board's source; the PNG still shows the old dialog and needs a fresh export.

- **A page at `/run`, with Templates at `/run/templates`.** Run… in the header is a link, outlined in blue while the page is open, and still disabled while the host is offline. Run… on an image row opens `/run?command=…` in docker run mode, and Use on a template opens `/run?template=<id>`. What's typed is kept while you visit other pages, until Cancel, Run another or a reload.
- **The tab strip** uses the app's underlined tabs. The Templates count appears once the list has loaded.
- **What will happen comes from the host.** The preview is asked for 400 ms after typing stops. Until the first answer the column reads "Paste a command to see what it will do." (or the compose equivalent), and "Checking…" with a spinner while it waits. Text that can't be parsed shows the reason in red in place of the rows.
- **Checks have four levels.** As on the board, ✓ is green and ! amber. There are two levels the board doesn't show: an info line in grey (for example "Runs in the background: -d added, -it removed") and an error in red, which disables Run container or Deploy project. The button is also disabled while the preview is for other text than what's typed. The run is checked again on the host when it starts; if something changed in between, the page shows why as an alert.
- **"All template values are filled in"** is the panel's check, added above the host's checks when the file has fill-ins. While a value with no default is empty it is the only check, in red, naming the missing ones, and the host isn't asked.
- **Template values.** A field is empty or holds a value; an empty field uses the default, which shows as its placeholder ("Required" when there's none). Picking a template fills the fields with its defaults, as on the board; secrets stay empty. Generate makes 24 letters and digits, which are safe anywhere in YAML. A pasted file with `${…}` gets the same fields, labelled from the names (MEDIA_DIR is "Media dir").
- **The template picker** lists Blank first, then the templates by name, with "N values" on the right. Arrow keys move through it and Esc closes it.
- **Saved to** shows the stacks folder's real path. A long path is cut from the left so its end stays visible, with the whole path in the tooltip.
- **The compose editor** is a plain textarea over the coloured lines, with line numbers. Fill-ins are amber on a faint amber background, as on the board. It has no Tab indent, so Tab still moves focus.
- **docker run mode** has no Save as template. The board's note says Save as template turns a command into a one-service Compose template; that conversion isn't built yet, so the button only shows in Compose mode.
- **Running view** (not designed). It has the finished view's layout, with a spinner, "Running jellyfin…" or "Deploying media…", and a timer. The output streams in as it comes. Under it are "Keeps going if you leave this page." and Cancel run or Cancel deploy.
- **Finished view.**
  - The time reads "finished in 41 s".
  - The output keeps the last 1000 lines, with "… N earlier lines not kept" above them.
  - Open container goes to the new container's page.
  - Open project goes to Containers filtered to the project. The filter shows as a chip, "Project media", with Clear.
  - The Open http://… button appears only when something publishes a port on the local host. It uses the address Docklet was opened with.
- **Failed and cancelled views** (not designed). These use the finished view with a red or amber status: "Couldn't deploy media" and the last error line from Docker, or "Cancelled the deploy. Some containers may have started." Under it are Run another and, when there's typed text to go back to, Back to edit. After a failed deploy, Back to edit may replace the compose.yaml that deploy left.
- **Notifications.** A deploy finished or failed in the background gets View output in its notification. That opens `/run?job=<id>`, the job view without Back to edit.
- **Templates tab.**
  - The table is the app's table. Updated is relative ("2 days ago") with the time in the tooltip; Used reads "Not used yet", "Used once" or "Used N times". A deploy counts once it succeeds.
  - Edit opens the template's compose.yaml in the file editor. The panel's templates folder is offered to the local host's Files as a location called "templates".
  - Duplicate adds "<name> copy", unused. Delete… asks first, in a red confirm dialog that says deployed projects keep running.
  - Import… picks a .yaml or .yml file on this computer and opens it in the Save dialog, titled Import template, named after the file (left empty for compose.yaml).
  - New template opens the Save dialog, titled New template, over a one-service skeleton, then opens the new template in the file editor.
  - "Stored in /state/templates" shows the panel's real folder.
- **Save as template dialog.**
  - The values come from the panel, which reads published ports (short and long syntax), bind folders, the time zone, image tags (unticked), and environment values. Secret-looking keys (PASSWORD, SECRET, TOKEN, KEY) are ticked and marked secret, and their value shows as dots. Other environment values are listed unticked. Values the panel can't read can still be made fill-ins by hand in the file.
  - Two values can't share a fill-in name; the dialog says so and disables Save template.
  - With nothing found it says so, and that `${NAME:-default}` can be written in the file later.
  - The name is required; the description is optional.

## 13 · Settings · General

Compared with `png/13-settings-general.png`. Built in M4.

- **Display name** is empty until you set one, with Docker's host name as its placeholder: empty means "use Docker's name", so a renamed machine follows. The hint reads "Shown in the browser tab and on the sign-in page." The header keeps the Docklet logo and name, as on every other board.
- **Time zone** is a searchable list rather than a plain select: type part of a name ("tor", "new york") and pick with the arrows and Enter. Its first choice, "Browser's time zone (Europe/Warsaw)", is the default, so nothing changes until you pick a zone. Each zone shows its current offset, "America/Toronto (UTC−05:00)".
- **Largest file the editor opens** shows "Set with DOCKLET_MAX_EDIT_MB (8 MB)" instead of the choices when that variable is set: the compose file wins.
- **Metrics history** reads "Host CPU, memory and network, 1-minute resolution." Container stats are live only; their history isn't kept.
- **Activity log** shows the file's real size, cap and path.
- **Updates.** The pill reads Up to date, "0.5.0 available" (blue, with a Release notes link), Couldn't check (amber, the reason in the line below), Not checked yet, or Development build for a build that isn't a release. The line reads "Docklet 0.4.0 · checked today 04:00. Updating means…". The daily switch is part of the form and saved with it; Check now asks GitHub right away, even with the switch off.
- **Unsaved changes.** The bar appears once anything differs from what's saved and goes away when it matches again. Save errors show under their field. Leaving for another page asks "Leave without saving?"; closing the tab gets the browser's own question.
- **Switches** are 36×20 as on the board; the Files toolbar keeps its smaller one.
- **Applied everywhere.**
  - Every time on every page (logs, events, the activity log, sessions, file times, the editor's status bar, tooltips) is shown in the chosen zone and format, and "Today" and "Yesterday" fall on that zone's day boundaries. Tooltips name the zone: "3 Dec 2026, 14:05:09 (Europe/Warsaw)".
  - Show hidden files is where Files starts. The toolbar's Hidden files switch overrides it until the tab closes.
  - Open text files in the editor off: double-click downloads instead, and the New file dialog's "Open in the editor after creating" starts unticked. Edit in the row menu still opens the editor.
  - Confirm before overwriting off: uploads, paste, drag-to-move and Extract replace without asking (Extract starts on Overwrite). The finished notice and the activity entry say how many items were replaced. The Move to dialog and deletes still ask.
  - Folder and multi-file downloads use the chosen format.
  - The editor's "Too large to edit" reads "change in Settings → General", as on the States board, with a link.

## 16 · Settings · About

Compared with `png/16-settings-about.png`. Built in M4.

- **Version line.** "build a1c9e04 · released 1 Dec 2026" comes from the build; a build without them (a plain `go build`) reads "development build". The pill is the same as on General: Up to date, "0.5.0 available", Couldn't check, Not checked yet or Development build.
- **Release notes** opens this version's GitHub release, or the newer release's when one is available (the button then reads "0.5.0 release notes"). A development build opens the releases page. **Documentation** opens the README.
- **System** is read when the page opens: Docker Engine and API from the local Docker, the CLI and Compose versions from the binaries bundled in the image (these can differ from the host's own `docker` and `docker compose`), the state folder's size on disk, and hosts that answer. A fact that can't be read says why ("unreachable", "not found"). A Public URL, once set, is added at the end.
- **Copy system info** copies the version line and the rows as plain text and turns into "Copied" for two seconds.
- **Download diagnostics** saves `docklet-diagnostics-YYYY-MM-DD.txt`, plain text to read before sharing: version, system, update status, settings, the names (not values) of the `DOCKLET_` variables and `DOCKER_HOST` that are set, and the last 1,000 lines of Docklet's log. Values of secret variables are blanked if they ever reach the log.
- **Help** links open GitHub in a new tab: Exposure guide (README › HTTPS), Upgrading Docklet (README › Upgrade), Report a problem (a new issue) and Source code. "agents first" is left out of Upgrading's line until M5 has agents.
- **Licenses.** "[YOUR LICENSE]" reads Apache-2.0. The list names everything that ships: Monaco with the Marked and DOMPurify it bundles, Docker CLI and Compose, Preact and Preact Signals, Inter, JetBrains Mono, Go, `golang.org/x/crypto`, `golang.org/x/sys`, `rsc.io/qr` and the Alpine base image. A test fails when `package.json` or `go.mod` gains a dependency the list doesn't name. The license column is 160 px to fit "MPL-2.0 or Apache-2.0".

## 15 · Settings · Activity log

Compared with `png/15-settings-activity-log.png`. Built in M3.

- **Filters are in the URL** (`?type=signin&host=panel&range=all&q=…`), so a filtered view survives a reload and can be shared. The defaults (all types, all hosts, last 7 days) leave the URL bare.
- **All hosts and Last 7 days are menus** with a small chevron, like the editor's language menu; the board shows plain buttons. The host menu lists every host in the log, including `panel` for sign-ins and settings. The time menu has Last 24 hours, Last 7 days, Last 30 days and All time.
- **Search** looks in who, action, target, host, IP and detail, case ignored, and waits for typing to stop. Esc or × clears it.
- **Times** are in the browser's time zone: "05:31:12" today, "Yesterday 22:14", "30 Nov 16:20", with the year for older years. Hovering shows the full date and time.
- **Target** joins the entry's target and detail the way the board writes them: "media (2 containers)", "backup-job (exit code 0)", "nextcloud: php occ status" for commands, or the detail alone for sign-ins ("wrong password for admin").
- **Who** is "—" for sign-in attempts nobody signed in for, and `system` for what Docklet noticed itself.
- **Results:** failed and locked actions are red, as on the board; warnings (a killed container) are amber, and cancelled jobs muted.
- **Paging.** 200 entries load at first; Show more in the footer loads the next 200, keeping the same time range. "Showing N of M entries" counts every entry that matches, loaded or not.
- **Export CSV** downloads every entry the filters match, not only those loaded, as `docklet-activity-YYYY-MM-DD.csv`: Time (UTC), Who, Type, Action, Result, Target, Host, IP, Detail. Cells that a spreadsheet would read as a formula start with `'`.
- **Nothing found** reads "No entries match these filters." with Clear filters; an empty log reads "Nothing has happened yet."
- **Not live.** The list doesn't update while it's open; changing a filter or reloading shows new entries.
- **Narrow windows:** the filters wrap and the table scrolls sideways below 1000 px.
- **Footer** shows the real file: its path in the state folder, its size of the 50 MB cap, and the oldest entry's date.
- **No links.** Entries aren't links, as on the board, so nothing opens a host from here. The Host column and the host filter say where each happened. A failed password check while signed in (confirming a revoke, say) is `admin`, not "—".

## 18 · States · Notifications

Compared with the notifications part of `png/18-states.png`. Since M3, problems Docklet notices on its own show there, like the board's "nextcloud became unhealthy".

- **Which problems.** A container that becomes unhealthy (warning, "Health check failed 3 times in a row."), runs out of memory (error, "Killed at its 512 MB limit."), keeps crashing (error, "worker keeps crashing", restarted 3 times after failed exits within 10 minutes), exits with an error code (warning, "worker exited with code 1", "After running 5 minutes.") or is killed (warning, "grafana was killed", "Exit code 137 after running 1 hour."). Each change raises one notice.
- **Exits wait 10 seconds.** An exit becomes a notice only if no restart follows within 10 seconds, so a crash loop is one "keeps crashing" notice, not one per exit. Exits that keep coming after it, more than 10 seconds apart, stay quiet for 10 minutes.
- **Not raised:** stops and restarts people ask for, the 24 hours of events replayed when Docklet starts, and clean exits and recoveries ("backup-job exited", "nextcloud is healthy again"). Those go only to the activity log.
- **View logs** on every container notice opens the container's page, on its host. With more than one host the body ends with "On pi-garage.".
- **A host's agent (M5).** "nas-01 is offline" (warning, after 5 minutes without its agent) offers Troubleshoot, which opens the same checklist as the banner, the board's "link to the thing affected". "nas-01 is back online" is a success notice that closes by itself. Neither has View logs, and their title already names the host.
- **In every open tab.** They stay until dismissed in each tab. A tab that loses its connection shows the ones it missed when it's back; a tab opened later doesn't show earlier ones.
- **The activity log** gets each one as `system`, Containers, with the container as the target: "Became unhealthy", "Out of memory", "Crash loop", "Container exited", "Container killed", "Healthy again". Host notices are Hosts entries: "Agent offline" (failed, "No heartbeat for 5 min.") and "Agent back online".

## 18 · States · Remote host offline

Compared with the "remote host offline" part of `png/18-states.png`. Built in M5.

- **The banner** is the board's: "pi-garage is offline. Last seen 3 days ago. Showing its last known state; actions are paused." with Troubleshoot. It spans the window under the header on every page of that host, as the Docker-unreachable card does, rather than sitting above one list.
- **Reconnecting first.** For the first 5 minutes without its agent, the banner reads "pi-garage is reconnecting." The notification and activity entry come only once it's offline, so a brief drop raises nothing.
- **Last known state.** Lists show what the panel last had (containers, images, volumes, networks, status and needs attention), dimmed. They're kept in memory (plan decision 4), so after a panel restart an offline host has none to show until its agent is back. Buttons in the page are paused: clicks do nothing, and the header's Run… is disabled.
- **Troubleshoot** opens a dialog in place of the board's note under the list: the agent reconnects on its own; if it doesn't, check the machine is on and `docker ps` shows `docklet-agent` running; `docker logs docklet-agent` says why it can't connect. A link to Settings › Hosts shows when it was last seen.

## 14 · Settings · Hosts

Compared with `png/14-settings-hosts.png`. Built in M5.

- **The list** is the board's: Host, Status, Connection, Docker, Agent, Containers, CPU · Mem, then Rename and Revoke…. The local host has no Revoke. Connection reads "Local", "Connected 6d · 18 ms" or "Last seen 3 days ago". An agent older than the panel shows "Update available". Rename edits the name in its row and checks it as you type.
- **Give the agent access to:**
  - `/var/run/docker.sock` is ticked and disabled. The board shows it ticked, with "required".
  - A fourth row, ticked, is not on the board: "/proc, /var/lib/docker (read-only): machine CPU, network and disk figures" (plan decision 6).
- **The command** follows the ticks, the name and the token as they change. It adds `-v docklet-agent:/state`, so a recreated agent keeps its credential (decision 2), and names the image, which the board leaves out: the panel's own version tag (decision 7).
- **The host name** is checked as you type ("There's already a host called nas-01."). A name that's taken or empty when Add host is pressed is replaced with the next free "host-N". Once the host joins, the check stops, since the name is then its own.
- **The address in the command** is General's Public URL, else the address in your browser. When that's `localhost` or a loopback IP, a warning says another machine can't reach it, with a link to General.
- **Under the command,** a line the board doesn't have: "The agent controls Docker on that machine, which means root there. So does anyone who can sign in to this panel."
- **Waiting and done.** "Waiting for nas-02 to connect…" with an amber dot, as on the board. Then "nas-02 joined. It's in the list below." in green, and the token line reads "Token used". After 30 minutes it reads "Token expired", the command dims, and New token makes another.
- **Revoke…** opens the board's dialog, then Confirm it's you for the password (decision 12). The row goes, the agent logs that it was revoked and waits, and its containers keep running.

## Mobile · Home and Quick actions sheet

Compared at 390 × 844 against the fake Docker engine. Up to 640 px wide, the app uses the mobile shell on every page: the board's tab bar replaces the header, and Home keeps the board's top bar. Since M7 every page has its own phone layout (the sections below). Screenshots of the built app, one per board and named to match, are in `docs/screenshots/mobile/`.

- **Host and its line.** The top bar's second line reads "Online · Local" (or "Remote", or "Offline · last seen …" for a host that's away) where the board says "Online · updated just now": the figures are live, so there's no last update to report. With two hosts or more the name opens the host menu, without All hosts: Home shows one host at a time.
- **Search** opens the Mobile · Search page (see Search results).
- **Notifications** (not designed beyond the bell). The bell lists the warnings and errors the panel keeps, and the alerts on a full disk, image updates, failed jobs and new sign-ins: whatever Docklet may push is in the bell too. The other alert rules (crash loop, out of memory, unhealthy, stopped, host offline) aren't listed twice: the notices say it. An alert shows once its rule fires, whatever the quiet hours, digest or channels; a rule that's off adds nothing. Its last 50, newest first; tapping one opens what it's about (a container's page, the dashboard, Image updates, the activity log, Security) on its host. The amber dot means some arrived since the list was last opened in this browser.
- **More** is a page since M7 (see Mobile · More).
- **Resource tiles.** CPU and Memory switch the chart; Disk free is a figure only, because Docklet keeps no history for disk. Memory reads "5.1 GB" where the board says "6.1G".
- **Attention cards.** The card opens the quick actions sheet; its button runs the action straight away, as on the desktop dashboard (Remove still asks). The sheet's big button says "Stop restarting" for a crash loop, otherwise the action's name. Its log lines are the container's last three, live.
- **Space to free.** Before a calculation the card says "Space to free · Not calculated yet" with Calculate; after one, "2.9 GB can be freed" with Review, which opens Review and prune.
- **Footer.** "Figures update live while this page is open." There is no pull to refresh, because nothing needs it.

## Mobile · More

Compared with `png/mobile/m21-more.png`. Built in M7.

- **General's subtitle** reads "Name, time zone, updates": Docklet has no theme setting.
- **On a wide window** `/more` goes to Settings.

## Mobile · Containers

Compared with `png/mobile/m04-containers.png` and `m05-containers-selecting.png`. Built in M7.

- **Project cards** are ordered: projects with a container down first, then unhealthy ones, then the rest, with standalone containers last. A card keeps its place while its containers change state, so the list doesn't jump under a thumb.
- **Acting on a whole project** goes through select mode. The card heading only folds the card.
- **A project filter** from Run ("Show in Containers") appears as an extra chip.

## Mobile · Container detail

Compared with `png/mobile/m06-container-logs.png` to `m09-container-details.png`. Built in M7.

- **The ⋯ sheet** adds Download filesystem (.tar) and Copy ID, the desktop's other actions. Edit Compose file is disabled, with a note, when the project's folder isn't one Docklet can open.
- **Logs:**
  - Dragging the log down pauses following, as scrolling up does on desktop.
  - Restart markers read "Restarted · exit 1 · try 4 of ∞" when the restart policy restarted it; otherwise the stop and start markers show the exit code.
- **Stats:**
  - The range is 15M or 1H, without 24H: Docklet keeps no per-container history, so the charts fill from when the page opened, as on desktop.
  - The fourth tile is Disk I/O, not Processes: the stats Docklet already reads have no process count.
- **Details:** the board's amber note about the network is sample data and isn't built. Values whose names look secret stay hidden until tapped, using the rule Run's templates use.

## Mobile · Run

Compared with `png/mobile/m10-run.png` to `m13-run-templates.png`. Built in M7.

- **What will happen**, the desktop's preview of the deploy, is added above Deploy.
- **A port that's taken** says which one is taken and offers the next free port as a "use N" button.
- **Template tiles** show two letters made from the template's name, as the board's sample does.
- **Import a compose.yaml** opens the phone's file picker, an addition to the board.

## Mobile · Files

Compared with `png/mobile/m14-files.png` to `m17-files-move-to.png`. Built in M7.

- **Folder rows** show when the folder was changed, as file rows do, rather than an item count: counting means reading every folder.
- **Move to** and Copy to browse this host's locations only. Copying to another host is done on desktop.
- **The sort sheet** also shows hidden files and searches subfolders, the desktop's toolbar switches.
- **The upload card** gains Pause and Resume. Names that are already there ask Skip or Replace, and the full list opens in a sheet.

## Mobile · Editor

Compared with `png/mobile/m18-editor.png` to `m20-editor-save.png`. Built in M7.

- **The engine:** a textarea over a coloured copy. Monaco doesn't load on a phone (PLAN-M7 question 2).
- **The save sheet** names the project, "Save and redeploy notes", without the board's list of services to recreate: that would need a dry run of `docker compose up` that Docklet doesn't do.
- **The bottom line** shows the cursor's line and column. For a project's Compose file it also says whether `docker compose` accepts the file, checked a moment after typing stops.
- **The key bar** adds undo, redo, toggle comment, go to line and hide keyboard to the board's keys. The language on the file details line can be tapped to change.

## Mobile · Images, Volumes, Networks

Compared with `png/mobile/m22-images.png` to `m25-networks.png`. Built in M7.

- **Clean up** removes the ticked images one at a time, rather than running a prune, so unticking an image keeps it.
- **An unused image** with no newer tag of the same name says "not used · 34 days ago". The board's rows all have one ("replaced by 29-apache").
- **Volume sizes** are calculated on demand, as on desktop (decision "Disk usage sizes are on demand"). Until then the rows and the callout leave the size out.
- **Tapping a row** opens a details sheet through `?inspect=`, so a link opens the same thing on either layout.

## Mobile · Sign in and Setup

Compared with `png/mobile/m26-sign-in.png` to `m30-setup-two-factor.png`. Built in M7.

- **Sign in** keeps the email field. The board shows the password alone, but the desktop form needs both, and password managers fill both.
- **The hint** under the form names `docklet reset-password` on the password step and `reset-2fa` on the code steps. Both commands exist since M7.
- **Setup** keeps the desktop's words and its fourth step, recovery codes, so the header reads "Step n of 4" over four segments.
- **The two-factor step's code** uses Sign in's six boxes, where the board has one "6 digits" field. Paste works, and the sixth digit submits.

## Mobile · Settings

Compared with `png/mobile/m31-settings-security.png` to `m35-settings-about.png`. Built in M7.

- **Only real settings** appear (PLAN-M7 section 4). Rows on the board with nothing behind them are left out:
  - General: Folders, Sizes, Log lines and Clean-up hints;
  - Security: Lock after failed tries, Trusted proxies, and "Move to a new phone", since 2FA has to be turned off and on again to move it.
- **Rows the desktop has and the board lacks** join the nearest group: How you're connected on Security, Public URL and Updates on General.
- **General saves each change as it's made**, with no Save button. If a save fails, the sheet says why (a toast for a switch), and the row keeps its old value.
- **Activity exports CSV** (the desktop's export), not JSON lines.
- **Hosts: Add a host** starts when tapped, so opening the page doesn't make a join token. The command has Copy, and Share where the browser offers it.

## Search results and Mobile · Search

Compared at 1440 px and 390 × 844 against the fake Docker engine, with a few text files added to its host folder. Screenshots are in `docs/screenshots/search/`.

- **The box opens the page.** From two characters, typing in the header (anywhere) opens `/search` and the page follows the box; Esc clears it, a second Esc leaves it. Show, Names and contents, and Hidden files live in the address too, so Back and a shared link keep them. The boards' sample data is the fake engine's, so the screenshots show `pg_data` where the board says `cloud_db`.
- **Sizes not shown.** Volume and bind mount rows have no size and a folder row has no item count: asking `/system/df` or listing the folder on every search would be too slow. File rows show their size.
- **Containers' meta** shows published ports only; the board's memory figure isn't in the container list, and live stats aren't fetched for search.
- **Data rows** show the path inside their location ("/stacks/cloud/compose.yaml") and the location's name ("Host folder files", "Volume pg_data"), where the board shows the path on the host.
- **Templates** belong to the panel, so their rows show no host (the host column reads "panel").
- **Hosts** appear in the side column only with two hosts or more. An offline host is listed unticked, "offline", and can't be ticked.
- **Best match** is the container named the query, or else the first whose name starts with it; none otherwise. Open goes to the container's Details tab, since Logs already opens its first tab. Console shows only while it runs; a stopped container offers Start in place of Restart.
- **Notes** say which limit stopped a host: "nas-01 stopped at 50 matches", "after 3 s" (5 s with contents), "after reading 32 MB" or "after 200,000 files". An agent older than contents search says "… can't search inside files: update its agent."
- **Recent** fills from searches a result was opened from, five at most, in this browser. Until then it says so.
- **Empty states** (not designed): under two characters the page says what search covers; with nothing found, "Nothing matches “…”".
- **The phone** page has no tab bar, like the editor. Cancel goes back to the page search was opened from. With one host, rows don't name it.

## 22–23 · Review and prune and Mobile · Review and prune

Compared at 1440 px and 390 × 844 against the fake Docker engine. The sample data is the engine's, not the board's, so sizes and names differ. Screenshots are in `docs/screenshots/prune/`. The fake engine has no disk metric on macOS, so the shots have no disk line, and its prune finishes in 0 s.

- **Item reasons** are what Docker can tell: an untagged image is "Untagged, left over from a build · 60 days old", since Docker doesn't record which build left it; a tagged one is "Tagged, made 11 Aug" where the board says "last used Oct 30", since Docker doesn't record when an image was last used. A volume reads "From the cloud project · made 21 Nov" or "made 2 Aug", not which container last mounted it.
- **Looks scheduled** is a guess: a stopped container that exited cleanly and was last started more than 6 hours after it was made. Its line reads "Started again today at 01:00, long after it was made, so it looks scheduled. Left unticked." Other stopped containers are ticked by default, as before.
- **Build cache** is two groups by last use, as on the board. Docker removes build cache by age, so the recent group can't go without the old one: ticking it ticks the old group too, and unticking the old unticks it.
- **Sizes.** A category's figure is the dashboard's. With every item ticked, the selected size is that figure; with some, it's their sizes added up. Sizes under 1 GB read "1000 MB", as everywhere else in the app.
- **The disk line** ("Disk 166 GB of 250 GB used → 163.9 GB after", "85.9 GB free after · 250 GB disk" on a phone, "85.9 GB free now" when done) comes from the host's disk metric and is left out when that isn't available.
- **While it runs** the line under way reads "removing…" rather than naming the layer step, and lines not started yet read "waiting".
- **Skipped items** read "sha256:e07d4f6a2c91: A container started using it while this ran." A container that started again reads "It started again while this ran."
- **Took** uses the app's short durations ("took 14s").
- **On a phone** the review sheet has no Cancel (the grab handle and backdrop close it), and the done view stays in the same tall sheet with View in Activity and Done at the bottom.

## 24 · Image updates and Mobile · Updates

Compared at 1440 px and 390 × 844 against the fake Docker engine with `make dev-fake`'s fake registry, which serves the board's versions. Screenshots are in `docs/screenshots/updates/`. Dates are the fake's, and pihole was skipped through the page to show the board's Skipped and not checked panel.

- **Projects' order:** the most updates first, Standalone last, as on the board. The board doesn't say how it orders them.
- **The side panel** opens when a row is picked (`?c=grafana`, on both layouts) and closes with × or Esc. A row's Update opens it too, so each update is started from the panel that says what it does. With no row picked, the list takes the whole width.
- **"Update 4 selected…" and Update project** open a confirm listing each container with its versions and pill, then run one job that updates them one at a time. The board has no dialog for them.
- **Major for calendar versions.** A tag whose first number is a year (2024.11) is read as year.month, and a new month counts as a Major, as homeassistant is on the board. For other tags, Major means a new first number.
- **Without a health check** the new container passes if it's still running, with no restarts, after 10 s, not 60 s: waiting a minute for something that can't report health only slows a batch down. With a health check Docklet waits for Docker's verdict, not 60 s as on the board: a container with a long start period was rolled back while Docker still said it was starting. The board's "Roll back if it isn't healthy within 60 s" reads "Roll back if it doesn't come up healthy".
- **The database note** names the container's own folder: "Docklet saves a dump to /srv/backups/postgres first." comes from DOCKLET_BACKUPS plus the container's name. Without that folder mounted it says no dump can be saved.
- **A standalone container's New version** has no compose.yaml step: its steps read "Recreate homeassistant from its current settings", and the sub line says so.
- **Release notes** come from GitHub releases for images whose source label points there. Other images have no Release notes section.
- **Unpin** shows only for an image line like `name:tag@sha256:…` in a compose.yaml Docklet can reach, since it needs a tag to go back to. The board's mosquitto (`eclipse-mosquitto@sha256:…`, no tag) gets no Unpin.
- **Skipped** uses the app's dates: "Skipped 2024.10 on 2 Nov", or "today".
- **On a phone** the recent update shows as its own card with Roll back above the new builds card. The board has no phone version of the banner.
- **Updating** shows on the row while the job runs ("Pulling…", "Waiting until it's healthy…"), in place of Skip and Update.

## 25 · Settings › Notifications and Mobile · Notifications, Push

Compared at 1440 px and 390 × 844. Screenshots are in `docs/screenshots/alerts/`. The two desktop devices were added through the API with an iPhone's and a Mac's browser names; the development server has no service worker, so the phone shots show push off on this browser.

- **Sends to** shows a chip for push and each channel that's set up. The ones a rule uses are filled, as on the board, and the others are dashed; a click turns one on or off. The board only shows the filled ones and doesn't say how to change them.
- **Device names** are what the browser tells: iPhone and Android, and "Firefox on macOS" for a computer, as decided in the plan. The board's "David's iPhone" and "MacBook Pro" can't be read from a browser. There's no Rename.
- **Recent alerts** add "on homelab-01" to container alerts, as the board's first line does, and link each to what it's about. The time column is the time today, Yesterday, the weekday this week, or a date.
- **Channel set-up** opens a dialog per channel (a sheet on a phone): ntfy's topic URL and optional token, Discord's webhook URL, the SMTP server, port, login, From and To, or the webhook's URL and optional header. Send test works before Save, and Turn off removes it. The board has no set-up dialogs.
- **On a phone, quiet hours** are four rows: the switch with its times, an Hours row that opens a sheet to change them, and switches for bundling and reminders. The board has Bundle alerts and Remind as rows leading somewhere, with no page for them.
- **Lock screen (m44)** is the payload, not a screen: title, body with the host, and a tap that opens the container, host or page. There are no Open logs and Restart buttons (plan question 7): iPhones don't show them for web push, and a Restart from a lock screen would act without the app.
- **Turn on push (m45)** leaves out the illustration of the system's permission prompt. A line says step 4 asks and to tap Allow. Outside Safari on an iPhone the page offers Turn on push here instead of the steps.
- **Host offline** counts its minute from when the panel loses the agent's link, so a host that comes back within the minute sends nothing. When it does alert, coming back sends "nas-01 is back online after 6 min" to the same places, as on the board.
