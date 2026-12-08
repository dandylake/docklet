# Docklet: search plan

Scope: the header's search box, disabled since M1, and searching below a folder in Files. M2's decision 3 gave search its own step after M2; the spec's `/fs/search` had no designed place, so both the results dropdown and Files' Subfolders switch are new (see `docs/design-diff.md`). Terms are in `CONTEXT.md`: **Global search** is the header box, **Folder search** the Files switch, and a search that hit a limit **stopped early**.

Status: built, 7 Dec 2026. Decisions 1 (dropdown, no page) and 4 (names only, for files) were replaced on 8 Dec 2026 by the results page: `docs/PLAN-SEARCH-PAGE.md`.

**Done when:**
- typing a container's image in the header finds the containers running it on every online host, and Enter opens one;
- typing a file name finds it in a host folder or a volume, and picking it opens Files at its folder with the file selected;
- in a container's `/etc`, Subfolders finds `default.conf` two folders down;
- a search that hits a limit says so, and leaves no `find` running in the container.

## 1. Repo layout

New and changed parts only.

```
internal/files/
├── search.go          Search: a breadth-first name walk over any ListFunc; SearchOptions, Match, Searcher
└── ctrsearch.go       (*Ctr).Search: one find in the container, killed when the search ends
internal/agent/search.go   GET /fs/search (Folder search), GET /fs/find (one host's part of Global search)
internal/docker/fakedocker  find walks whole trees (-iname, -name … -prune, -path), kill, the search's shell line
web/src/
├── lib/search.ts               matchDocker, hitHref, pick, createGlobalSearch / useGlobalSearch, useFolderSearch
├── components/GlobalSearch.tsx  the header box and its dropdown
└── pages/files/FoundList.tsx    what Subfolders found, in place of the listing
```

The panel has no new code: its host proxy forwards both routes to the agent.

## 2. How the pieces fit

**Global search runs in the browser,** like the All hosts pages. When the box gets focus it fetches each online host's containers, images and volumes (the lists the pages already use) and matches them as you type, with no wait. File names are asked of each online host's agent (`/fs/find`) once typing pauses for 300 ms; a new query aborts the old requests, which cancels the agents' walks. Each host's file search ends as done, stopped, offline, error, or unsupported (an agent older than this step answers 404).

**One walk for every location that isn't a container.** `files.Search` lists folders through a `ListFunc`, so host folders and volumes share it, and the tests run it over a fake tree. It never follows links, skips hidden names unless asked or the query starts with a dot, leaves out the folders in `Skip`, and stops at a match limit, an entry limit or the context's deadline. Stopping at the limit means one more match was seen, so "stopped early" is never shown for a search that simply ended at 50.

**`/fs/find` searches the host folders, then the volumes this process reaches directly,** sharing one budget: 50 matches, 200,000 entries, 3 seconds. A host folder holding Docker's volumes folder skips it, so a volume's files are found once, as the volume's. Volumes reached only through a helper container are left out: starting helpers on every pause in typing would be far too slow. Folder search covers them.

**Containers search with one `find`,** through a fixed shell line with the query as an argument, never as shell text:

```
t=$1; shift; "$@" & p=$!; echo $p; (while [ "$t" -gt 0 ] && kill -0 $p; do sleep 1; t=$((t-1)); done; kill $p) >/dev/null 2>&1 & wait $p
```

An exec keeps running in the container after its output is closed, so find has to be killed. The first line out is find's process id, which the agent kills when it has enough matches or the request ends. If the request ends before the id arrives, the watchdog kills find when its time is up. The watchdog checks once a second and goes when find does. From a container's `/`, `/proc`, `/sys` and `/dev` are pruned.

## 3. API routes

| Route | Method | Purpose |
| --- | --- | --- |
| `/fs/search?t=&path=&q=[&hidden=1]` | GET | Folder search: `{path, matches: [{path, type, size, mtime}], stopped}`. 500 matches, 10 s. 400 `bad_query` without `q`; 422 `no_tools` for a container without `sh` or `find` |
| `/fs/find?q=` | GET | One host's file part of Global search: `{matches: [{t, path, type, size, mtime}], stopped}`. 50 matches, 200,000 entries, 3 s |

Both sit under `/api/hosts/{host}/` on the panel, like every agent route.

## 4. Screens and components

- **Header:** the box works, with `/` to focus it and the dropdown under it.
- **Files:** a Subfolders switch after the filter box; `?select=name` selects a file once when the folder opens.

## 5. Decisions

1. **Results drop down under the box;** there is no results page.
2. **Files in Global search:** host folders and directly reachable volumes. Container filesystems only through Folder search.
3. **Every online host, always,** with offline hosts named in a note.
4. **Matching:** case-insensitive substring. Containers: name, image, Compose project, short ID. Images: repo:tag, short ID. Volumes: name, Compose project. Files: the name, not the path or the content.
5. **Limits:** two characters, 300 ms pause; 50 matches / 3 s / 200,000 entries per host for Global search, 500 matches / 10 s for Folder search.
6. **Picking a result:** container detail; Images or Volumes with Inspect open; a folder in Files; a file in its folder, selected.
7. **Folder search is in this step** and works in every kind of location.
8. **Hidden names** are skipped unless the query starts with a dot; in Folder search, also when Hidden files is on.
9. **Searches are not in the activity log,** like browsing.

## 6. Left out

- Results arrive per host, not as each match is found. Either route can move to NDJSON later without a new name.
- No search inside file contents.
