# Design changes

The log of design changes handed off from the Docklet design canvas. The canvas handoff adds an entry at the top of this list (under the line) each time it uploads new or changed boards. In Claude Code, `/sync-design` builds every entry that says `Status: pending`, oldest first, and marks it built.

Entry format:

```
## YYYY-MM-DD — short summary
Status: pending | planned (docs/PLAN-….md) | built (commit abc1234)

**Area › Screen** (Board.dc.html → png name): what changed, with exact values, copy and behaviour.
```

Boards handed off before this log started (the desktop boards, the mobile boards of M7, and the search page) are already built; `docs/design-diff.md` lists where the app differs from them.

---

## 2026-12-09 — Image updates, and alerts with push to the phone
Status: planned (docs/PLAN-UPDATES-ALERTS.md)

New features; the spec doesn't cover them yet (its open questions list image update checks and external notifications). Plan first.

**Images › Image updates** (Updates.dc.html → 24-image-updates.png): a page reached from Images ("Images ›" breadcrumb, Images tab active).
- **Header:** "Image updates", "7 updates for 7 containers on homelab-01 · checked today at 04:00 · next check tomorrow at 04:00", All 7 / Same tag 4 / New version 3 segments, then Check now and "Update 4 selected…" (subtle buttons, "Update all…" when nothing is ticked).
- **Recent update banner:** green inset bar: "nextcloud was updated 2 days ago (29.0.7 → 29.0.8) and has been healthy since." with Roll back.
- **Table** (checkbox, container with its image in 11 px mono under it, current, →, available, change, released, Skip and Update):
  - **Grouping:** rows are grouped by Compose project (cloud, monitoring, edge, Standalone). A project with more than one update has "Update project" on its group row.
  - **Selection:** the selected row has a 3 px blue inset and `#1B1D22` background.
- **Change types** (pills):
  - **New build** (`#2EBD85` on `rgba(46,189,133,0.14)`): same tag, newer digest; pull and recreate.
  - **New version** (`#A9C3FF` on `rgba(76,130,251,0.16)`): a newer tag in the same line; changes the image line in compose.yaml.
  - **Major** (`#F5A524` on `rgba(245,165,36,0.16)`): a newer tag with breaking changes.
- **Defaults:** New builds are ticked; new versions and majors are not.
- **Skipped and not checked:** a panel listing:
  - a skipped version ("Skipped 2024.10 on Nov 2", Undo);
  - an image pinned by digest ("never checked", Unpin);
  - a locally built image ("no registry to check").
- **Side panel** (420 px):
  - **Top:** "Update grafana" with its pill, "11.2.0 → 11.3.1" in 15 px mono, and "New tag. Changes compose.yaml. Released 3 days ago."
  - **What happens:** numbered steps. Pull; change the image line, with a 3-line diff of `monitoring/compose.yaml · line 4`; recreate; wait until healthy, up to 60 s; keep the old image 7 days for Roll back. A database gets an amber note: Docklet saves a dump to /srv/backups/postgres first.
  - **Release notes:** an excerpt with "Full notes ↗".
  - **Rollback:** a checkbox, on by default: "Roll back if it isn't healthy within 60 s". Its hint: "Uses the container's health check, or 'still running' if it has none. The old image is kept 7 days."
  - **Footer:** Skip this version, and a blue "Update grafana".

**Settings › Notifications** (SettingsNotifications.dc.html → 25-settings-notifications.png): a new settings section between Security and Hosts. Menu hint: "Push, channels, alert rules".
- **Where alerts go:**
  - **Push devices:** each has an icon, name, "Docklet app on the Home Screen · iOS 18 · added Dec 8", "● Push on", Send test and Remove.
  - **This browser:** a last row, "This browser (Chrome on Windows) isn't getting push.", with "Turn on push here".
  - **Channel cards:** ntfy (Connected, with a green border; `ntfy.sh/docklet-homelab-7f3a`, Edit), Discord, Email and Webhook (Off, Set up).
- **What sends an alert:** a table with a switch, the event with a hint, When, Sends to (chips) and Priority (Critical red, Normal grey, Digest blue). Rows:
  - Crash loop (3 restarts in 10 min, Critical)
  - Out of memory (right away, Critical)
  - Unhealthy (for 2 min, Normal)
  - Stopped unexpectedly (non-zero exit not caused by the user; off by default)
  - Host offline (for 1 min, Critical)
  - Disk almost full (over 85%, Critical)
  - Image updates (daily at 09:00, Digest)
  - A job failed (Normal)
  - New sign-in from a new browser (Normal)
- **Quiet hours:**
  - **Switch and times:** on, 23:00 to 07:00 in the server's time zone.
  - **Critical alerts** still come through.
  - **Checkboxes:** "Bundle alerts that happen within 5 minutes into one" and "Remind every hour while a critical alert lasts".
- **Recent alerts:** time, a coloured dot, the text, and where it went ("held for 09:00 digest" for the digest). "All in Activity →" links to the activity log.

**Phone › Updates** (MobileUpdates.dc.html → m41-updates.png, m42-update-sheet.png):
- **Header:** "Images" back link, "Updates", "7 available · checked today at 04:00", and All / Same tag / New version chips.
- **Top card:** green border, "4 are new builds of the tag you use", a line saying they're safe to update together and each rolls back on its own, and "Update 4 containers".
- **Project cards:** rows with the name and pill, "current → new" in mono, "Released …", and an Update button.
- **Skipped and not checked:** its own card.
- **Update sheet:** the same pill and versions, then:
  - **What happens:** in a card, with the diff.
  - **Release notes.**
  - **Rollback:** a "Roll back if not healthy in 60 s" switch.
  - **Buttons:** a blue "Update grafana", then Skip this version and Not now.

**Phone › Notifications** (MobileNotifications.dc.html → m43-notifications.png; More › Notifications):
- **Top card:** "Push on this iPhone" with a switch, "From the Docklet app on your Home Screen", Send a test and Other devices.
- **Alerts group:** a switch per rule with its threshold, and red dots for critical rules. Footer: "Critical alerts ignore quiet hours. Tap an alert to open the container or host it's about."
- **Quiet hours group:** quiet hours, bundling and reminders.
- **Other places:** MacBook Pro, ntfy (Connected), and "Discord, email, webhook".

**Phone › Push** (MobilePush.dc.html → m44-push-lock-screen.png, m45-turn-on-push.png):
- **Lock screen (an illustration of the system UI):** what the alerts look like.
  - **Each alert:** the Docklet icon, a title ("worker is crash-looping"), and a body ("homelab-01 · 4 restarts in 10 min. Last error: getaddrinfo ENOTFOUND redis").
  - **Actions:** Open logs and Restart.
  - **Tapping:** opens the container or host the alert is about.
- **Turn on push:** shown when Docklet is open in Safari rather than from the Home Screen, because iPhones only allow push for Home Screen apps (iOS 16.4+).
  - **Note:** an amber explanation of that limit.
  - **Steps:** Tap Share, Add to Home Screen, Open Docklet from the Home Screen, Turn on Push on this iPhone.
  - **Prompt preview:** an illustration of the system's permission prompt.
  - **Other devices:** Android Chrome and desktop browsers can turn push on in place.

**Spec:** both features are new.
- **Image updates:** a registry check of each image's digest and newer tags, without pulling, on a daily schedule and on "Check now".
- **Alerts:**
  - **Rules engine:** over the events Docklet already sees, plus host and disk checks.
  - **Web Push:** a service worker and server-side push keys.
  - **Channels:** ntfy, Discord, email and webhook.
- **Activity:** both record their results in the activity log.

## 2026-12-09 — Review and prune, desktop and phone
Status: built (commit f94b349)

**Dashboard › Review and prune dialog** (Prune.dc.html → 22-review-and-prune.png; PruneVolumes.dc.html → 23-review-and-prune-volumes.png): replaces the Review and prune dialog on Dialogs.dc.html.

- **Size:** 820 px wide.
- **Header:**
  - "Review and prune" and "homelab-01 · sizes from 5 min ago".
  - Recalculate (a subtle button) and a close button.
- **Summary:**
  - The selected size in 26 px mono ("2.2 GB"), then "selected of 3.5 GB reclaimable · 4 items".
  - "Disk 166 of 250 GB used → 164.0 GB after" on the right.
  - An 8 px bar of the selected sizes, one segment per category: images `#4C82FB`, cache `#7FA6FF`, containers `#A9C3FF`, networks `#C4C8CF`, volumes `#F0616D`.
- **Category rows** (52 px): five, in this order: Unused images, Build cache, Stopped containers, Unused networks, Unused volumes. Each row has:
  - **Checkbox:** 18 px, showing all, some (a dash) or none.
  - **Text:** the title, a count, and "N selected" in `#A9C3FF` (or "none selected").
  - **Total size** and a chevron.
- **Opening a row:**
  - **Look:** an inset box (`#0E0F12`) with a one-line explanation, then one row per item: checkbox, name (mono for images, volumes and networks), a reason line, size.
  - **Behaviour:** only one category is open at a time.
- **Defaults:**
  - **Ticked:** untagged images and build cache not used in 7 days.
  - **Unticked:**
    - tagged images with no container, with the reason "left unticked because it has a name";
    - build cache used in the last 7 days;
    - stopped containers that start on a schedule, with an amber note such as "Starts every night around 01:00, so it looks scheduled. Left unticked.";
    - networks;
    - volumes.
- **Volumes:**
  - **Each item:** has Browse and Download backup links.
  - **When one is ticked:**
    - The category title, its checkboxes and its bar segment turn red.
    - A red-tinted check appears: "I understand the ticked volumes and the data in them are deleted for good."
    - The footer note turns red: "Volume data is deleted for good. This can't be undone."
    - The button reads "Delete and prune 2.9 GB" and stays disabled until the check is ticked, then turns red.
  - **Without volumes:** the note reads "Unused volumes stay unless you tick them." and the button is blue: "Prune 2.2 GB".
- **While it runs:**
  - **Header:** "Pruning on homelab-01" with "1.5 of 2.2 GB".
  - **Progress:** a 6 px bar.
  - **One line per category:** a green check when done (with "2 removed · 1 skipped"), a blue spinner with "removing old layers…" while running, or a grey dot with "nothing selected".
  - **Footer:** "Keeps going if you close this. The result shows in Activity.", with Close.
- **When it's done:**
  - **Header:** a green check with "Freed 2.1 GB", and "homelab-01 · took 14 s · 85.9 GB free now".
  - **Lines:** one per category, plus skipped items in amber with the reason (an image a container started using during the prune).
  - **Buttons:** View in Activity and Done.

**Phone › Review and prune sheet** (MobilePrune.dc.html with `stage` → m38-review-and-prune.png, m39-review-and-prune-volumes.png, m40-review-and-prune-done.png):

- **Frame:** a sheet 40 px from the top over the dimmed screen, with a grab handle.
- **Header:** title, host and age, and a Recalculate pill.
- **Summary card:** the selected size, "of 3.5 GB · 4 items", the bar, and "86.0 GB free after · 250 GB disk".
- **Categories as cards** (60 px rows, 24 px checkboxes):
  - **Opening a card:** shows the explanation and the item rows.
  - **Volumes:** Browse and Download backup are 32 px buttons under each item, and the card's border turns red when a volume is ticked.
- **Footer** (pinned): the volume check when needed, then a 52 px button using the same blue and red rules as desktop.
- **Done:** a 56 px green check, "Freed 2.1 GB", a card with one line per category and the skipped item, then View in Activity and a Done button.

**Spec:** this changes the Review and prune bullet in `docs/SPEC.md` (Dashboard section). The old version reviewed by category only, ticked stopped containers by default, and had no running or done states.
