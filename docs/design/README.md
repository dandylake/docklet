# Docklet design boards

Exported from the Docklet design canvas on 3 Dec 2026. Read together with `docs/SPEC.md`; the spec is the source of truth for behaviour, and these boards are the source of truth for layout and look.

## What's here

- `png/` — one image per board, showing its default state.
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

## States the images don't show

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
