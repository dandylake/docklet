# Docklet design boards

Exported from the Docklet design canvas on 3 Dec 2026. Read together with `docs/SPEC.md`; the spec is the source of truth for behaviour, and these boards are the source of truth for layout and look.

## What's here

- `png/` — one image per board, showing its default state.
- `CHANGES.md` — the log of design changes handed off from the canvas, newest first. Each entry starts as `Status: pending`; `/sync-design` in Claude Code (`.claude/skills/sync-design/SKILL.md`) builds them and marks them built.
- `source/` — each board's design source (`*.dc.html`) plus `canvas.json` (board list and sizes). Use these for exact colours, spacing, font sizes, copy, sample data and every interactive state. They are a design format, not app code: markup lives inside `<x-dc>`, and the sample data and click behaviour live in the `renderVals()` script at the bottom. They need the design canvas runtime (`support.js`), so they won't render if opened directly in a browser. Read them as text.

Sample data on every board (container names, sizes, IPs, dates) is illustrative.

## Boards

| Image | Source | Screen | Spec milestone |
| --- | --- | --- | --- |
| 01-dashboard.png | Main.dc.html | Dashboard | 4 |
| 02-containers.png | Containers.dc.html | Containers list | 1 |
| 03-container-detail.png | ContainerDetail.dc.html | Container detail (Logs, Console, Stats, Details tabs) | 1 |
| 04-run-dialog.png | RunDialog.dc.html | Run page: Run and Templates tabs, template values, Save as template. The PNG still shows the earlier Run dialog; the source is current (6 Dec 2026). | 3, templates 6 |
| 05-images.png | Images.dc.html | Images, inspect panel, pull dialog | 1 |
| 06-volumes.png | Volumes.dc.html | Volumes, inspect panel, create dialog | 1 |
| 07-networks.png | Networks.dc.html | Networks, inspect panel, create dialog | 1 |
| 08-files.png | Files.dc.html | File explorer, row menu, uploads, extract dialog | 2 |
| 09-file-editor.png | FileEditor.dc.html | Text editor | 2 |
| 10-first-run-setup.png | Setup.dc.html | First-run setup (4 steps) | 1 |
| 11-sign-in.png | Login.dc.html | Sign in, 2FA code, recovery code | 1 |
| 12-settings-security.png | Settings.dc.html | Settings · Security | 1 (sessions, 2FA) and 4 |
| 13-settings-general.png | SettingsGeneral.dc.html | Settings · General | 4 |
| 14-settings-hosts.png | SettingsHosts.dc.html | Settings · Hosts | 5 |
| 15-settings-activity-log.png | SettingsActivity.dc.html | Settings · Activity log | 3 |
| 16-settings-about.png | SettingsAbout.dc.html | Settings · About | 4 |
| 17-dialogs.png | Dialogs.dc.html | All confirmations and small forms | 2–4 |
| 18-states.png | States.dc.html | Problem, empty, loading and notification states | 3–4 |
| 19-app-icon-options.png | Icons.dc.html | Icon options; option 06 "Prompt" was chosen | — |
| 20-search.png | Search.dc.html | Search results (Show, Hosts, Data options, Recent, Best match, groups). Added 8 Dec 2026 | search page, `docs/PLAN-SEARCH-PAGE.md` |
| 21-search-data.png | SearchData.dc.html | Search results › Data, names and contents (the Search component with `facet`, `contents`) | search page |
| 22-review-and-prune.png | Prune.dc.html | Review and prune: the review dialog (a category per row, each opening to its items), while it runs, and when it's done. Added 9 Dec 2026; replaces the Review and prune dialog on Dialogs.dc.html | 4 |
| 23-review-and-prune-volumes.png | PruneVolumes.dc.html | Review and prune with a volume ticked: red, and the confirm check (the Prune component with `stage`) | 4 |
| 24-image-updates.png | Updates.dc.html | Image updates: list by project, change type, side panel with steps, compose.yaml diff, release notes and rollback. Added 9 Dec 2026 | image updates |
| 25-settings-notifications.png | SettingsNotifications.dc.html | Settings › Notifications: push devices, channels, alert rules, quiet hours, recent alerts. Adds Notifications to the settings menu | alerts |

## Mobile boards (390 × 844)

Added 8 Dec 2026. These are the phone layouts used up to 640 px wide; `docs/PLAN-M7.md` is the build plan, built in M7. The images are in `png/mobile/`. Screenshots of the built app, named the same, are in `docs/screenshots/mobile/`, and `docs/design-diff.md` lists the differences.

Several boards are the same component shown in another state through a `<dc-import>` with a prop (`select-mode`, `tab`, `view`, `kind`, `page`, `prune`, `facet`, `contents`, `stage`). The source with the markup and sample data is the component named in the Screen column; the small wrapper files only set the prop.

| Image | Source | Screen |
| --- | --- | --- |
| m01-home.png | MobileDashboard.dc.html | Home |
| m02-quick-actions-sheet.png | MobileDashboardSheet.dc.html | Home › quick actions sheet |
| m03-home-full-scroll.png | MobileDashboardFull.dc.html | Home, whole page scrolled |
| m04-containers.png | MobileContainers.dc.html | Containers: filters, project groups, swipe actions, ⋮ sheet |
| m05-containers-selecting.png | MobileContainersSelect.dc.html | Containers in select mode, bulk action bar |
| m06-container-logs.png | MobileContainerDetail.dc.html | Container detail › Logs (also the ⋯ sheet) |
| m07-container-stats.png | MobileContainerDetailStats.dc.html | Container detail › Stats |
| m08-container-console.png | MobileContainerDetailConsole.dc.html | Container detail › Console |
| m09-container-details.png | MobileContainerDetailDetails.dc.html | Container detail › Details |
| m10-run.png | MobileRun.dc.html | Run › Compose (also docker run mode) |
| m11-run-template-picker.png | MobileRunPicker.dc.html | Run › template picker sheet |
| m12-run-template-values.png | MobileRunValues.dc.html | Run › Template values |
| m13-run-templates.png | MobileRunTemplates.dc.html | Run › Templates tab |
| m14-files.png | MobileFiles.dc.html | Files: folder, path bar, upload card, + sheet |
| m15-files-zip-actions.png | MobileFilesSheet.dc.html | Files › row actions sheet (archive) |
| m16-files-selecting.png | MobileFilesSelect.dc.html | Files in select mode, bulk bar |
| m17-files-move-to.png | MobileFilesMove.dc.html | Files › Move to sheet |
| m18-editor.png | MobileEditor.dc.html | Editor: full screen, key bar |
| m19-editor-find-and-replace.png | MobileEditorFind.dc.html | Editor › find and replace |
| m20-editor-save.png | MobileEditorSave.dc.html | Editor › save sheet for a project compose.yaml |
| m21-more.png | MobileMore.dc.html | More page (replaces the More sheet) |
| m22-images.png | MobileResources.dc.html | Images (the shared list component; `kind` prop) |
| m23-images-clean-up.png | MobileImagesPrune.dc.html | Images › clean-up sheet |
| m24-volumes.png | MobileVolumes.dc.html | Volumes |
| m25-networks.png | MobileNetworks.dc.html | Networks |
| m26-sign-in.png | MobileAuth.dc.html | Sign in (the shared sign-in and setup component; `view` prop) |
| m27-sign-in-two-factor.png | MobileLogin2FA.dc.html | Sign in › two-factor code |
| m28-setup-code.png | MobileSetup1.dc.html | Setup › setup code |
| m29-setup-password.png | MobileSetup2.dc.html | Setup › password |
| m30-setup-two-factor.png | MobileSetup3.dc.html | Setup › two-factor |
| m31-settings-security.png | MobileSettings.dc.html | Settings › Security (the shared settings component; `page` prop) |
| m32-settings-general.png | MobileSettingsGeneral.dc.html | Settings › General |
| m33-settings-hosts.png | MobileSettingsHosts.dc.html | Settings › Hosts |
| m34-settings-activity.png | MobileSettingsActivity.dc.html | Settings › Activity |
| m35-settings-about.png | MobileSettingsAbout.dc.html | Settings › About |
| m36-search.png | MobileSearch.dc.html | Search (added 8 Dec 2026) |
| m37-search-data.png | MobileSearchData.dc.html | Search › Data, names and contents (`facet`, `contents`) |
| m38-review-and-prune.png | MobilePrune.dc.html | Review and prune sheet (added 9 Dec 2026; `stage` prop) |
| m39-review-and-prune-volumes.png | MobilePruneVolumes.dc.html | Review and prune with a volume ticked and confirmed |
| m40-review-and-prune-done.png | MobilePruneDone.dc.html | Review and prune, done |
| m41-updates.png | MobileUpdates.dc.html | Updates (added 9 Dec 2026; `view` prop) |
| m42-update-sheet.png | MobileUpdates.dc.html | Updates › update sheet (`view` sheet) |
| m43-notifications.png | MobileNotifications.dc.html | Settings › Notifications |
| m44-push-lock-screen.png | MobilePush.dc.html | Example alerts on the lock screen (`view` prop) |
| m45-turn-on-push.png | MobilePushEnable.dc.html | Turn on push from Safari on an iPhone |

States the mobile images don't show (open them in the source): the Containers ⋮ sheet; the container ⋯ sheet; Wrap, Follow and the level chips in Logs; docker run mode on Run and the "Show compose.yaml" preview; the Files + sheet (upload, new file, new folder); the wrong-password error on Sign in; the QR code and key on Setup › two-factor; 2FA turned off on Security; the Activity filters.

Fonts in the mobile PNGs fell back to the system sans and mono because the renderer had no network; the sources name Inter and JetBrains Mono.


## Review and prune (9 Dec 2026)

The boards above change what the spec's Dashboard section says about Review and prune (`docs/SPEC.md`, the "Review and prune" bullet):

- **Review per item, not per category.**
  - **Category rows:** each category has a checkbox that can be all, some or none, its size, and how much of it is selected.
  - **Items:** a category opens to list its items, each with a checkbox, a one-line reason and its size.
- **Defaults:**
  - **Ticked:** untagged images and build cache not used in 7 days.
  - **Unticked:**
    - tagged images that no container uses;
    - build cache used in the last 7 days;
    - stopped containers that look scheduled (the row says why);
    - unused networks;
    - unused volumes.
- **Summary:** shows the selected size out of the reclaimable total, a bar split by category, and how much of the disk will be free afterwards.
- **Volumes:**
  - **Each volume row:** has Browse and Download backup.
  - **Ticking a volume:** turns the category, the bar and the button red ("Delete and prune 2.9 GB"). The button stays disabled until "I understand the ticked volumes and the data in them are deleted for good" is ticked.
- **While it runs:**
  - **Progress:** one line per category.
  - **Background job:** it keeps going if the dialog is closed, and the result goes to Activity.
- **When it's done:**
  - **Summary:** what was freed, with how long it took and the free space now.
  - **Lines:** one per category.
  - **Skipped items:** each comes with a reason, for example an image a container started using while the prune ran.
- **Phone:** the same review is a tall sheet with each category as a card. The Prune button is pinned at the bottom, with the volume check above it.

Sample sizes match the dashboard's Reclaimable space card (2.9 GB, plus 640 MB in volumes). Fonts in these PNGs fell back to the system sans and mono because the renderer had no network.

## States the desktop images don't show

The PNGs capture each board's default state. These appear only after a click; find them in the source files:

- **Containers:** bulk-selection bar, collapsed project groups, filters.
- **Container detail:** Console, Stats and Details tabs; paused log follow.
- **Run:** docker run mode, the template picker, the Templates tab and its empty state, the Save as template dialog, finished-run output.
- **Images:** Pull dialog and its progress steps.
- **Volumes and Networks:** Create dialogs.
- **Files:** row ⋯ menu, Extract dialog, hidden files, empty selection toolbar.
- **File editor:** other tabs, wrap, the "changed on disk" conflict banner.
- **Setup:** steps 2–4. **Sign in:** wrong-password error, 2FA code step, recovery code.
- **Settings:** change-password form, 2FA off state, unsaved-changes bar, Add host panel.

## Known issues in the mockups

Fix these in the build rather than copying them:

1. Dashboard › Top consumers: at this panel width the CPU and Mem / limit columns run into each other for containers with a memory limit (for example "1.5%1.2 GB / 1.5 GB"). Give the columns fixed widths or drop the limit to a second line.
2. Dialogs › Move to: the destination path reads `/data/files/www/archive/`; it should be `/data/www/archive/` (the location name "files" maps to `/data`).

Fonts are Inter and JetBrains Mono (Google Fonts). The images were rendered automatically, so text may differ slightly from the live canvas.
