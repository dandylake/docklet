# Docklet: the search results page

Scope: Global search moves from a dropdown under the header box to a page of its own, on the desktop and the phone, and learns to look inside text files. Boards: Search results, Search results · data, Mobile · Search, Mobile · Search · data (`docs/design/source/Search*.dc.html`, `MobileSearch*.dc.html`, added 8 Dec 2026). It builds on `docs/PLAN-SEARCH.md`, whose decisions 1 (dropdown, no page) and 4 (names only) this replaces.

Status: built, 8 Dec 2026. Differences from the boards are in `docs/design-diff.md` (Search results).

**Done when:**
- typing "postgres" in the header opens `/search?q=postgres`, with the postgres container as Best match and groups for containers, images, volumes and mounts, networks, data and templates;
- Show › Data with Names and contents lists `compose.yaml` because its line 13 reads `image: postgres:16`, with that line under the row;
- the arrows and Enter in the header box open a row, and the query lands in Recent;
- on a phone, the search button opens the same page full screen, with chips for the groups and Cancel back to where you were.

## 1. Repo layout

New and changed parts only.

```
internal/files/search.go     SearchOptions.Contents (+ Open), Match.By and Match.Lines, SearchResult.StoppedBy
internal/agent/search.go     /fs/find takes contents=1 and hidden=1; a byte budget for contents
web/src/
├── lib/search.ts            matching for every group, "matched" reasons, best match, the shared search store, recent searches
├── components/GlobalSearch.tsx  the header box: types into /search, arrows and Enter drive the page
├── pages/search/Search.tsx      the results page, desktop and phone
└── components/MobileShell.tsx   the search button opens /search; /search has no tab bar
```

## 2. How the pieces fit

**One store, in the address.** `/search?q=&show=&contents=1&hidden=1` holds what the page shows, so Back, reload and shared links work. The store is one module-level search (no longer one per mounted header): the header box writes `q`, the page reads the results. Which hosts are ticked lives in the store for the visit, not in the address.

**Typing opens the page.** From two characters the header box goes to `/search` (one history entry), then updates `q` in place as you type. Clearing the box keeps the page, with its empty state. Leaving `/search` clears the box.

**Docker and panel lists are fetched once per visit to the page** and matched in the browser as you type: each online host's containers, Docker's raw container list (for mounts and networks), images, volumes and networks, and the panel's templates.

**Files are asked of the agents** once typing pauses for 300 ms, as before, now with the Data options: `contents=1` and `hidden=1`. A new query aborts the old requests.

## 3. Matching

Case-insensitive substring, as before. Each row says what matched.

| Group | Matches on (the "matched" chip) | Row |
| --- | --- | --- |
| Containers | name, image, Compose project ("project"), short ID ("ID"), published port (":5432", "port") | name and state; image · project; published ports; host |
| Images | repo:tag ("name"), short ID ("ID") | repo:tag, Unused tag when no container uses it; short ID · used by …; size; host |
| Volumes and mounts | volume name ("name"), Compose project ("project"), where a container mounts it ("mount path"); bind mounts by source ("source path") or where they're mounted ("mount path") | volume name or bind source; "volume → postgres:/var/lib/postgresql/data"; host |
| Networks | name, attached container ("attached container"), subnet | name; driver · subnet · members; "3 containers"; host |
| Data | file and folder names ("name"), with contents on, text inside files ("contents") | path in its location; modified · location; size; host; up to 3 matched lines |
| Templates | name, service names ("service"), description | name; "1 service · 5 fill-ins · used 3 times". Templates belong to the panel: no host |

Hits whose title starts with the query come first, then by title, as before.

**Best match** is the first container whose name is the query, else the first whose name starts with it; only in Show › All. Desktop actions: Logs, Console (running only), Restart (Start when stopped), Open. Phone: Logs, Restart, Open.

**All shows a few rows per group,** with "Show all N →" (phone: "See all") switching Show to that group: desktop 3 (Data 4), phone 2 (Data 3). A single group shows every row and links to its page.

## 4. Contents search (agent)

`GET /fs/find?q=&contents=1[&hidden=1]` walks the same places as before. A file whose name matches is a name match (no lines read). Otherwise, with contents on, a regular file of at most 1 MB that isn't binary (a NUL in its first 8,000 bytes, as the editor checks) is read and its lines searched.

- Each match carries `by: "name" | "contents"` and, for contents, up to 3 `lines: [{n, text}]`, each line cut to 240 characters around the first hit.
- Budget per host with contents: 50 matches, 200,000 entries, 32 MB read, 5 s. Names only stays at 3 s.
- The answer adds `stoppedBy` (`matches`, `entries`, `bytes` or `time`) and `contents: true` when contents were searched, so the page can tell an older agent, which ignores `contents=1`, from one that found nothing inside files.

Only entries the walk sees as regular files are opened, so pipes and devices are never read.

## 5. Screens

- **Desktop:** the header box stays where it is. The page has a side column (Show with counts, Hosts with ticks and counts when there are several, Data options, Recent) and the results column (title "Results for “q”", a summary line, the Names / Names and contents switch on Data, the ↑↓ ↵ hint, Best match, the groups).
- **Phone:** `/search` draws its own top bar (box and Cancel), chips for the groups and the switch on Data; no tab bar. Cancel goes back.
- **Notes,** in amber at the foot of Data: "nas-01 stopped at 50 matches. Add more of the name to see the rest." (or "after 5 s", "after reading 32 MB", "after 200,000 files"), "pi is offline, not searched", "old-pi can't search files: update its agent", "old-pi can't search inside files: update its agent".

## 6. Decisions

1. **A page, not a dropdown;** typing opens it (asked 8 Dec 2026).
2. **Contents search is in this step** (asked 8 Dec 2026), for host folders and directly reachable volumes, as names are.
3. **Recent** keeps the last 5 queries in this browser, saved when a result is opened from one.
4. **The arrow keys** move through the rows in the order shown (Best match not counted twice); Enter opens the highlighted one. The page's rows also take clicks.
5. **Hosts unticked** drop their rows and counts; offline hosts show unticked and can't be ticked.
6. **Not shown, unlike the boards:** a folder's item count, and volume and mount sizes (`/system/df` is too slow to ask on every search). Recorded in `docs/design-diff.md`.

## 7. Left out

- Searching inside files in containers (Folder search still covers their names).
- Regular expressions and whole-word matching.
