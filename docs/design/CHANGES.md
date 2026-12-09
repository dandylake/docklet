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

## 2026-12-09 — Review and prune, desktop and phone
Status: pending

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
