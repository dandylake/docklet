# Docklet: milestone 7 plan

Scope: the phone layout for every page, from the Mobile boards added on 8 Dec 2026 (`docs/design/png/mobile/`, sources `docs/design/source/Mobile*.dc.html`). Home and its quick actions sheet were built first, with the shell (top bar, tab bar with Run raised, sheets). M7 gives the other pages a layout of their own, so nothing on a phone is the desktop layout squeezed under the mobile bars.

Status: proposed, 8 Dec 2026. Not built. Section 7 lists the questions to answer before or during the build.

**Done when:**
- at 390 × 844, every page and dialog fits the width with no sideways page scroll, and every action from the desktop page can be reached with a thumb;
- from a phone you can find the crash-looping worker, read its logs, fix its compose.yaml in the editor, Save and redeploy, and see it come back;
- you can upload a 500 MB zip through a proxy with a 100 MB request cap, unzip it and move the result, all on a phone;
- a fresh install can be set up and signed in to on a phone, two-factor included.

**Already built:**
- **The shell** (`components/MobileShell.tsx`): top bar, tab bar with the Run bump, the notifications sheet, and the More sheet, which this plan replaces with a page.
- **Phone detection:** `lib/viewport.ts` sets `narrow` up to 640 px. `Dashboard` already switches to `MobileHome` on it. Every page in this plan does the same.
- **`Sheet`:** the bottom sheet with a grab handle, focus handling and Esc. Every mobile menu, picker and confirmation uses it.
- **Behaviour.** Every page's behaviour, API and live data exist from M1–M6. M7 is a frontend milestone: no new API routes are expected (section 3).

**What's left:** mobile layouts for Containers, Container detail, Run, Files, the editor, Images, Volumes, Networks, every Settings page, Sign in and Setup, plus a More page.

## 1. Repo layout

New and changed parts only. The pattern is the one Home set: a page file keeps its data and actions, and a `Mobile*` sibling renders the phone layout from the same signals and functions.

```
web/src/
├── components/
│   ├── MobileShell.tsx       tab bar: More becomes a link to /more; which pages hide the bars (section 2)
│   ├── MobilePage.tsx        page header: back link, large title, subtitle, actions; sticky; slots for search and chips
│   ├── ChipRow.tsx           scrolling filter chips with counts (no visible scrollbar)
│   ├── GroupList.tsx         rounded group card with an uppercase heading, note and rows
│   ├── RowMenu.tsx           a ⋮ button that opens a Sheet of actions (the Sheet's list style from Home)
│   ├── SwipeRow.tsx          a row that slides left to show two actions; never the only way to reach them
│   ├── SelectBar.tsx         select mode: header (Select all · n selected · Done) and the bottom action bar
│   ├── KeyBar.tsx            the row of extra keys above the keyboard (editor and Run)
│   └── SettingsRows.tsx      grouped rows: value, chevron, switch, inline action, code block
├── pages/
│   ├── More.tsx              /more: host card, Resources, Settings, Sign out
│   ├── containers/MobileContainers.tsx, MobileDetail.tsx
│   ├── run/MobileRun.tsx
│   ├── files/MobileFiles.tsx, MobileMoveSheet.tsx
│   ├── editor/MobileEditor.tsx
│   ├── resources/MobileResourceList.tsx   Images, Volumes, Networks: one list, three configs
│   ├── settings/MobileSettings.tsx
│   ├── SignIn.tsx, Setup.tsx  phone layout inside the same files (they're already single column)
└── styles/mobile.css          the mobile classes, out of components.css (now 1,378 lines)
```

## 2. How the pieces fit

**One URL per screen, on both layouts.** Mobile never adds routes that the desktop lacks, except `/more`. A link shared from a phone opens the same thing on a laptop, and the other way round. `/more` on a wide window redirects to `/settings`.

**Which bars show:**

| Screen | Top bar | Tab bar |
| --- | --- | --- |
| Home | the shell's (host, search, bell) | yes |
| Containers, Run, Files, More, Images, Volumes, Networks, Settings pages | the page's own `MobilePage` header (title, subtitle with the host, actions) | yes |
| Container detail | `MobilePage` with a back link | yes |
| Editor | its own full-screen header | no |
| Sign in, Setup | none | no |
| Select mode (Containers, Files) | `SelectBar` header | replaced by the action bar |

The boards draw a page title where the shell's top bar sits. The host moves into the subtitle ("homelab-01 · 11 of 14 running"); with two hosts or more, tapping it opens the host menu, as the shell's top bar does. Search and the bell stay on Home only (question 5).

**Sheets, not dialogs.** On a phone every dialog from `Dialogs.dc.html` opens as a `Sheet`: confirmations, Move to, Rename, New folder, Pull, Create volume and network, Save as template, Revoke. The dialog's words, checks and buttons stay the same. Only the frame changes, so each dialog's body becomes a component that both frames use. A destructive action's confirm button is red and full width. The sheet's other confirm buttons are blue, as dialog confirms are on desktop.

**Touch:**
- Every target is at least 44 px. Rows are 56–64 px.
- **Swipe and long-press are shortcuts only.**
  - Swiping a container row left shows Restart and Stop. Long-pressing a file starts select mode.
  - Each also has a visible button: the row's ⋮, and Select in the header. A keyboard or screen reader never needs a gesture.
- **Inputs use 16 px text,** so iOS doesn't zoom into a field.
- **Bottom spacing:** bars and sheets add `env(safe-area-inset-bottom)`. The page sets `viewport-fit=cover`.

**Live data is unchanged.** The mobile components read the same signals and SSE topics as their desktop pages, so figures, statuses and logs update the same way.

**The keyboard.** The editor and the Run box keep the key bar above the on-screen keyboard. They size themselves to `visualViewport.height`, so the toolbar and the save line stay visible while typing.

## 3. API routes

None new. Everything on the boards maps to an existing route:
- port checks come from the Run preview;
- uploads use the chunked upload;
- archives use the file jobs;
- clean-up uses prune;
- sessions use Sign-ins.

Two possible exceptions, each an open question:
- `docklet reset-password` (question 1) is a CLI command, not a route.
- Restart markers in Logs (question 3) may need the container's die and start times alongside the log stream, if the client can't get them from events.

## 4. Screens

Each item names its board in `png/mobile/`, then where the build differs from it or needs a decision.

- **Containers** (m04, m05; source MobileContainers):
  - **Layout:**
    - **Header:** title, "host · n of m running", Select, a search box, and chips for All, Needs attention, Running and Stopped. The counts come from the live list.
    - **List:** Compose project groups as cards, with the groups that have problems first; they collapse when tapped. Rows show a dot, the name, a state pill only when something's wrong, image and port, memory and CPU, and ⋮.
  - **Actions:**
    - **⋮ sheet:** Restart, Stop or Start, Logs, Console, Files, and Remove….
    - **Swipe:** Restart and Stop.
    - **Select mode:** Start, Stop, Restart and Remove for the selected containers, using the desktop's bulk actions.
  - **Behaviour:** a project's group stays where it was while its containers change state, so the list doesn't jump under a thumb.
- **Container detail** (m06–m09; MobileContainerDetail):
  - **Header:** back link, name, state pill, "image · project · restarts". Restart, Stop and Files buttons sit under it: Files opens this container's filesystem in Files, and Stop becomes Start when the container is stopped. The ⋯ sheet holds Edit Compose file, Pull image and recreate, Download logs, Rename, and Remove….
  - **Tabs:** Logs, Stats, Console and Details, at the URLs the desktop uses.
  - **Logs:**
    - **Controls:** search, Wrap (on by default on a phone), and chips for All, Warnings and Errors.
    - **Follow:** a floating Following / Jump to latest button.
    - **Restart markers:** between runs; question 3 covers where their data comes from.
  - **Stats:** 15M / 1H / 24H, a CPU chart, and a memory chart with a dashed line at the limit when there is one, then four tiles.
  - **Console:** the one-shot console, with past runs as cards, quick-command chips and a bottom command bar. When the container isn't running, an amber banner says commands only run while it's up, and the input is disabled until it is.
  - **Details:** grouped rows. Environment values whose names look secret stay hidden until tapped, using the rule the desktop uses. The board's amber note on the network ("not on cloud_default, where redis lives") is sample data for the story; don't build a network diagnosis.
- **Run** (m10–m13; MobileRun):
  - **Layout:**
    - **Header:** Run, then a Run / Templates switch.
    - **Run tab:** Compose and docker run chips, the Template row (the picker opens as a sheet), Project name with its "Saved to" path, and the YAML box with line numbers and the key bar. Paste reads the clipboard, falling back to an instruction where the browser refuses.
    - **Deploy button:** a blue full-width button above the tab bar.
  - **Template values:**
    - **Fields:** one per fill-in, each with its default as hint. Secrets get an eye toggle and a note.
    - **Port fields:** they show the preview's port check under the field (amber, with the next free port suggested).
    - **Preview:** "Show compose.yaml with these values" opens the filled file read-only.
  - **Templates tab:**
    - **Cards:** fill-ins shown as chips, with secrets in amber, and Use template.
    - **Bottom:** New template.
    - **⋮ sheet:** Edit, Duplicate and Delete.
  - **Job view:** the existing running and finished views, full screen.
- **Files** (m14–m17; MobileFiles):
  - **Layout:**
    - **Header:** folder name, item count and size, Select, and **+**, which opens a sheet with Upload files, Upload a folder, New file and New folder.
    - **Path bar:** scrolls sideways. Its first crumb is the location's name and opens a locations sheet (question 6).
    - **Search:** folder search and the sort button.
    - **Rows:** 60 px, with type icons in colour.
  - **Actions:**
    - **Tapping a row:** a folder opens, a text file opens the editor, and an archive opens its row sheet.
    - **Row sheet:** for archives it starts with Unzip here and Unzip to…, then Download, Rename, Move…, Copy…, Permissions and Delete….
    - **Select mode:** Move, Copy, Download, Compress and Delete.
    - **Move to:** a tall sheet that browses folders, with ‹ up, New folder, free space, and "Move to <path>".
  - **Uploads:** they show as a floating card above the tab bar, with progress and pause. A choice from the + sheet opens the phone's own file picker. Uploads keep their resume behaviour when the phone sleeps or changes network.
- **Editor** (m18–m20; MobileEditor):
  - **Layout:** full screen, with no tab bar.
    - **Header:** back, the file name with an unsaved dot, the path, a find button and Save.
    - **File details line:** language, encoding, line endings, indent and lines changed.
    - **Code:** line numbers stay in place when scrolling sideways, and changed lines get a green gutter bar.
    - **Bottom:** a valid/invalid line and the key bar.
  - **Find and replace:** a panel under the header with match count, up and down, Replace, All, and Aa / Whole word / .* toggles.
  - **Save:**
    - **A project's compose.yaml:** Save opens a sheet with "Save and redeploy <project>" (blue), Save only, and Keep editing, using the M3 redeploy. The sheet lists which services will be recreated only if `compose config` / preview already tells us; otherwise it names the project.
    - **Any other file:** Save writes straight away.
  - **Several open files:** one at a time on a phone; the tabs collapse to a "2 more open" menu in the header.
  - **Engine:** question 2.
- **More** (m21; MobileMore):
  - **Host card:** for the current host, with Switch when there are two hosts or more.
  - **Resources:** Images (with the unused size in amber when known), Volumes and Networks.
  - **Settings:** General, Security (2FA state), Hosts, Activity and About.
  - **Bottom:** Sign out and the version.
- **Images, Volumes, Networks** (m22–m25; MobileResources):
  - **Shared layout:** one list component configured three ways: header with New or Pull, search, All / In use / Unused chips, a callout card, and groups with unused first.
  - **Images:** the callout's Clean up opens the clean-up sheet with every unused image ticked, then the existing prune.
  - **Volumes:** the callout's Review opens the unused volume's sheet, and an in-use volume opens in Files.
  - **Networks:** built-in networks are listed last and can't be removed.
  - **Row details:** tapping a row opens a sheet with the desktop inspect panel's details and actions.
- **Settings** (m31–m35; MobileSettings):
  - **Layout:**
    - **Grouped rows:** iOS-style, with a value on the right, a chevron, a switch or an inline button.
    - **Editing:** a row that edits something opens a sheet with the desktop form.
  - **Rows show real settings only.** Build the real ones in this style. Where a board row has no setting behind it, leave it out: for example "Sizes", "Time format" or "Clean-up hints" on General. Rows the desktop has and the board lacks join the nearest group: for example "How you're connected" on Security, and Updates and Public URL on General.
  - **Hosts:** the agent command, with Copy command and Share (`navigator.share` where the browser has it), and the access ticks from desktop.
  - **Activity:** the existing filters as chips, with entries grouped by day.
- **Sign in and Setup** (m26–m30; MobileAuth):
  - **Layout:** single column, with no bars.
  - **Sign in:**
    - **Fields:** password with show/hide; the wrong-password line with the lockout count.
    - **Two-factor:** six boxes that accept paste and submit on the sixth digit, and Use a recovery code.
  - **Setup:** the board has 3 steps, but the build keeps the desktop's 4th (recovery codes), in the same style, so the bar shows 4 segments.
    - **Two-factor step:** "Open authenticator app" (an `otpauth://` link) comes first, and the QR code and key fold under "Authenticator on another device?".

## 5. Build order

1. Shared mobile components (section 1) and `styles/mobile.css`; the bars rule; `/more`; Sheet frames for the dialogs.
2. Containers, with select mode and swipe.
3. Container detail, all four tabs.
4. Files, the row sheet, select mode, Move to, and uploads.
5. The editor (after question 2 is answered).
6. Run and Templates.
7. Images, Volumes and Networks.
8. Settings, Sign in and Setup.
9. Docs: this plan, design-diff (one section per screen, as for Home), SPEC, and new PNGs from a browser at 390 × 844.

## 6. Checking the done criteria

- `make test`, plus component tests for each mobile page at `narrow = true`:
  - the rows and chips;
  - the sheets and their actions;
  - select mode;
  - the bars rule from section 2.
- Playwright at 390 × 844 against `make dev-fake`:
  - the worker story from the done criteria (find, logs, edit, Save and redeploy);
  - a 500 MB upload through `deploy/proxy-test`, then unzip and move;
  - setup and sign-in with 2FA.
- A no-overflow check on every route: `document.documentElement.scrollWidth <= 390`.
- On real phones: iOS Safari and Android Chrome, for the keyboard, safe areas, the clipboard and the file picker.

## 7. Open questions

1. **`docklet reset-password`.** The sign-in board tells someone who forgot the password to run it, but only `reset-2fa` exists. With one admin account, a lost password means no way back in. Build it (CLI, like reset-2fa: prints a one-time setup code and keeps the 2FA settings), or keep the desktop's hint?
2. **The editor engine on phones.** Monaco's touch editing is weak on iOS: selection handles, the keyboard and scrolling fight it. Options:
   - **(a)** Use the plain textarea path `CodeView` already has, with `YamlEditor`'s colouring overlay, and find, replace and the gutter built on it. Recommended.
   - **(b)** Keep Monaco and live with the rough edges.
3. **Restart markers in Logs.** "Restarted · exit 1 · try 4" needs each die and start time while the log stream runs. Can the client take them from the events it already gets, or does the logs topic need to carry them?
4. **Decisions table.** The spec asks before that table changes. Rows proposed:
   - The phone layout is designed per page, not made responsive.
   - On a phone, dialogs open as bottom sheets.
   - Swipe and long-press are shortcuts only; every action also has a button.
5. **Search and notifications on other pages.** The boards show them only on Home. Keep it that way, or add both to every page header?
6. **Locations on a phone.** The Files board shows a path but no way to change location. The plan's proposal is the first crumb opening a locations sheet; is that the right place?

## 8. Assumptions

- The phone layout applies at `narrow` (≤ 640 px) whatever the device, as the shell does today, so a narrow desktop window gets it too.
- Landscape phones and tablets wider than 640 px get the desktop layout.
- Sample data on the boards (names, sizes, the redis network story) is illustrative, as on the desktop boards.
- The design tokens are unchanged; the mobile boards add no colours. The sheet surface is `#17181C`, the tab bar `#101114`, the selected row `#18233A` and the code background `#0E0F12`; these are added to `tokens.css` as named tokens.
