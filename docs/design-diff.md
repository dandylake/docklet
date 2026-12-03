# Differences from the design boards

Each M1 screen was compared with its board in `docs/design/png/` using screenshots of the built app at 1440 px, running against the fake Docker engine (`make dev-fake`), which serves the boards' sample data. This file lists the differences that were kept on purpose. Anything not listed should match the board; if it doesn't, it's a bug.

## All screens

- **Line height.** The app uses the browser's normal line height, like the boards. Fonts are Inter and JetBrains Mono from `@fontsource`, bundled with the app instead of loaded from Google Fonts, so a LAN-only install works offline. Glyphs can differ slightly from the PNGs because the boards were rendered with Google's builds.
- **Header items from later milestones.** Dashboard, Files, the search field and Run… are shown as designed but disabled and dimmed, with the tooltip "Coming in a later milestone" (plan decision 2). The Docklet logo links to Containers.
- **Lost connection to Docklet** is not designed. When the live stream has been down for 4 seconds, a banner styled like the States board's "remote host offline" bar appears under the header: "Lost the connection to Docklet. Reconnecting; live updates are paused until then."

## 10 · First-run setup

- **Email instead of Username** in step 2 (plan decision 1).
- **Step 2's password fields** have a show/hide button, which the board doesn't show. The confirm field shows "The passwords don't match." under it once it has been left.
- **Strength meter wording.** The board shows one state, "Strong · 21 characters" with three bars. The rules behind it aren't specified, so they are based on length, since the page recommends passphrases: under 12 characters is red "Too short · N of 12 characters" with one bar; 12–15 is amber "Fair" with two; 16–23 is green "Strong" with three; 24 or more is green "Very strong" with four. Common words, short repeats or fewer than 5 distinct characters show amber "Easy to guess" with one bar. The server only enforces the 12-character minimum.
- **"Exposure guide" link** under the card is left out: the guide doesn't exist yet. The sentence stays.
- **Turn on 2FA** stays enabled, as on the board. With fewer than 6 digits it says "Enter all 6 digits from the app." The code is also submitted on its own once the sixth digit is typed or pasted.
- **Last step's button** reads "Go to containers", not "Go to dashboard", because the Dashboard arrives in milestone 4 (plan decision 2). Until "I've stored these codes somewhere safe" is ticked it's disabled, styled as on the board.
- **Errors** (wrong or expired setup code, wrong 2FA code) use the red alert box from the Sign in board, which the Setup board doesn't show.
- **Reloading during steps 3 or 4** leaves setup and opens Containers, since the account already exists. 2FA can be turned on from Settings · Security.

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
- **Files** in each row is disabled with "Coming in a later milestone" until the file manager arrives in milestone 2. The empty state's Run… is disabled the same way.
- **Ports of stopped containers.** The board shows 8081 for the OOM-killed imgproxy. Docker only reports published ports for running containers, so stopped ones show "—". Ports bound to 127.0.0.1 show as plain text, not links. Ports link to the same host name the browser used to reach Docklet.
- **State words.** Beyond the board's five, these follow plan section 8: "Starting" (health check not yet passed) with a green dot, "Paused" in amber, "Exited (N)" in red for a non-zero exit, "Created" and "Dead". "Needs attention" counts unhealthy, crash loop, OOM killed, non-zero exits and dead.
- **While an action runs**, the row's state reads "Stopping…", "Starting…" or "Restarting…" and its button shows a spinner. A toast reports the result ("Stopped grafana · Took 1 second.") or Docker's error.
- **The ⋯ menu** holds Restart, Details and Remove… (plan decision 5).
- **Remove dialog.** The status pill shows the container's actual state ("Unhealthy", "Running"), not always "Running", and only while it's running. The volume sizes come from Docker's disk usage and appear when it answers (it can be slow on big hosts). Containers that aren't running get "Remove" instead of "Stop and remove". Selecting several and pressing Remove… opens the same layout for all of them, listing each container with its state (plan decision 4). The dialog opens with Cancel focused, so Enter doesn't delete.
- **Filters are in the URL** (`?state=attention&q=plex&group=none`), so a reload or a shared link keeps them.
- **Scrolling.** The title, filters and footer stay put and the table scrolls under its pinned header. On the board the whole panel scrolls.
