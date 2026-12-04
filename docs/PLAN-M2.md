# Docklet: milestone 2 plan

Scope: milestone 2 ("Files") from the spec's Handoff section: the file API for host folders, volumes and containers, the explorer, the editor, chunked resumable uploads, downloads, archives and the file dialogs. Boards: Files (08), File editor (09), and the parts of Dialogs (17) and States (18) that these screens use.

Status: approved 4 Dec 2026. Section 7 records the answers to the open questions.

**Done when** (from the spec):
1. A file inside a running container can be edited and saved, and it keeps its mode and owner.
2. A 500 MB file uploads through a proxy that refuses requests over 100 MB.

**What it switches on:** the Files tab in the header; Files on container rows; Browse files and each mount's Browse on the container page; Browse on volumes and in their Inspect panel; Download backup(s) on Volumes. These are disabled with "Coming in a later milestone" today.

## 1. Repo layout

New and changed parts only; everything else stays as in milestone 1.

```
internal/
├── files/                  the file layer (section 2); no HTTP in here
│   ├── location.go         Location interface, Entry, errors (not found, exists, permission, too large, binary)
│   ├── hostfs.go           host folders and volumes, confined with os.Root
│   ├── ctrfs.go            container filesystems: Docker archive API plus exec of find, stat, mv, rm, mkdir, chmod, chown
│   ├── tarstream.go        read paths out as a tar stream, write a tar stream in; copy and move build on these
│   ├── archive.go          zip, tar, tar.gz, tar.bz2, gz, bz2 in; zip, tar.gz, tar out; the unsafe-entry filter
│   ├── upload.go           chunked upload sessions: create, append at offset, query, finish, expire
│   └── text.go             text or binary detection, encoding and line endings, version tags for conflict checks
├── agent/files.go          the /fs/* routes on the agent
├── server/file_jobs.go     copy, move, delete, extract and compress as background jobs
└── docker/fakedocker/      gains an in-memory filesystem per container (archive GET, PUT and HEAD, and the exec
                            commands above) seeded with the Files board's sample tree
web/src/
├── lib/files.ts            locations, paths, file kinds and icons, the clipboard (copy and cut across locations)
├── lib/uploads.ts          the upload queue: chunking, retries, resume, overwrite questions
├── pages/files/            explorer, locations panel, path bar, table, action bar, row menu, upload panel, dialogs
└── pages/editor/           editor page, tabs, Monaco loader, textarea fallback, conflict banner, refusal states
```

**Third-party code.** Go stays on the standard library: `archive/zip`, `archive/tar`, `compress/gzip` and `compress/bzip2` cover every archive format the spec lists (bzip2 is read-only in Go, which matches the spec: compress offers zip, tar.gz and tar only). Frontend: `monaco-editor`, see question 1. Monaco 0.58 pins a DOMPurify with a published advisory, so `web/package.json` overrides it to a fixed release (3.5.1).

## 2. How the pieces fit

**One interface, three kinds of location.** The spec's internal design note, made concrete:

```go
type Location interface {
    List(ctx, dir) ([]Entry, error)
    Stat(ctx, path) (Entry, error)
    Open(ctx, path, offset) (io.ReadCloser, error)      // downloads with Range, the editor
    Write(ctx, path, r io.Reader, keep *Entry) error      // keeps mode and owner when keep is set
    Mkdir / Rename / Remove / Chmod / Chown (ctx, …) error
    TarOut(ctx, dir, names []string) (io.ReadCloser, error)
    TarIn(ctx, dir, tar io.Reader, onConflict) error
    Free(ctx) (free, total uint64, ok bool)
}
```

- **Host folders** (`host:<root>`) come from `DOCKLET_ROOTS`, plus the stacks folder from `DOCKLET_STACKS` when it exists, as on the board's Locations panel. Every operation goes through Go's `os.Root`, which resolves paths and symlinks without letting them leave the root. That covers `..`, absolute paths and symlinks pointing outside, which the spec asks to test.
- **Volumes** (`vol:<name>`): the spec has them as host folders at the volume's mount point, reachable through the `/var/lib/docker/volumes` mount. On your Docker Desktop that mount doesn't reach the engine's volumes: I mounted a test volume's folder and it wasn't there. When a volume's folder isn't reachable, Docklet browses it through a helper container instead (question 2). The spec's `t` parameter lists only `host:` and `ctr:`; `vol:` is added.
- **Containers** (`ctr:<id>`), running ones only:
  - Listing is one exec per folder, `find <dir> -mindepth 1 -maxdepth 1 -exec stat -c <format> {} +`, with arguments passed as a list and never through a shell.
  - Reads use the archive API (GET).
  - Writes build a one-file tar whose header carries the original mode, uid and gid, then PUT it into the parent folder. Docker keeps the header's owner and mode, which is what keeps them on save (done criterion 1). `copyUIDGID` is left off: it would chown to the container's configured user instead. New files are owned by root, as the spec says.
  - A single file bind-mounted into a container can't be replaced through the archive API ("device or resource busy"); saving it says so and names the host file.
  - Rename, delete, mkdir, chmod and chown are execs of `mv`, `rm`, `mkdir`, `chmod` and `chown`, run as root with `--` before the paths.
  - An image without `find` and `stat` gets the board's "can't be browsed" state.
- **Everything that moves data between locations goes through tar.** Copy is `TarOut` piped into `TarIn`. A move inside one location is a rename; across locations it's a copy, then a delete of the source. Folder downloads re-pack the tar as zip or tar.gz on the fly. Extract reads the archive, filters each entry, and writes a tar into the target. One path to get right and test.

**Long work runs as background jobs** on the system built for prune and pull:
- Jobs: copy, move across locations, delete, extract and compress.
- Each one shows a progress toast that comes back when it ends, and writes the activity log with type `files`.
- Quick operations stay plain requests: list, read, save, rename, mkdir, chmod on a single item.
- Cancel (from the pull work) applies to copy, move, extract and compress. Delete can't be cancelled, so it never stops halfway through.

**Uploads** (done criterion 2) are chunked and resumable:
- The browser creates an upload with the target folder, name, size and mtime, then sends 50 MB chunks with `PATCH` and an `Upload-Offset` header. That stays well under Cloudflare's 100 MB cap.
- `HEAD` returns the offset the server has, so a dropped chunk resumes where it stopped.
- A failed chunk is retried 3 times with backoff. After that the toast offers Resume, as on the States board.
- After a page reload the browser no longer has the file. Choosing the same file again (same name, size and modified time) continues from the saved offset.
- Partial uploads are kept for 24 hours.
- For host folders and volumes, the partial file lives next to its target as a hidden `.docklet-upload-<id>`. That way finishing is an atomic rename and doesn't need twice the disk space.
- For containers, chunks are staged in the state directory and PUT into the container at the end.

**Downloads.**
- A single file streams with `Range`, `ETag` and `Content-Disposition`, so browsers can resume. A file from a container streams through the archive API and can't resume.
- Several items or a folder stream as zip (the default), tar.gz or tar, starting immediately so a proxy never sees a silent response.
- Previews (`inline=1`) carry `Content-Security-Policy: sandbox`, `X-Content-Type-Options: nosniff` and a fixed content type for images, video, audio and PDF. Anything else is sent as a download, also sandboxed.
- **Changed while building:** PDFs can't be sandboxed. Browsers' PDF viewers refuse sandboxed documents, and the panel's own policy (`object-src 'none'`) blocks them too. PDF previews get `default-src 'none'; object-src 'self'` instead, which allows nothing but the viewer. The browser's PDF viewer runs the file's own scripts in its own sandbox, away from the panel. Checked in Chromium in step 12: the PDF opens in its viewer in a new tab, with no policy errors.
- The agent's policy replaces the panel's on these responses, so the browser doesn't enforce both.

**Editor saves and conflicts.**
- Reading returns the text plus a version tag (size, nanosecond mtime and a SHA-256 of the content). A save sends it back in `If-Match`.
- If the file changed since it was opened, the save gets a 409 with the new tag. The conflict banner then offers Compare, Reload from disk and Overwrite.
- The tag includes the content hash because containers report mtime in whole seconds, so two saves within one second would otherwise look identical.
- Files over `DOCKLET_MAX_EDIT_MB` get 413 and the "Too large" state, which offers the last 1,000 lines read-only. Binary files get 415 and the "binary" state, with Open as text anyway.

**Known issue 2 in the mockups** (Move to path): the destination line is built from the location's real path, so the board's example reads `/data/www/archive/`, not `/data/files/www/archive/`. The location name is never part of a path.

## 3. API routes for milestone 2

All host-scoped, under `/api/hosts/{host}`, served by the agent like the M1 routes. Every route takes the location as `t` (`host:files`, `vol:pg_data`, `ctr:<id>`) and a path inside it starting with `/`. Every state-changing request needs `X-Docklet`, as now.

| Route | Method | Purpose |
| --- | --- | --- |
| `/fs/locations` | GET | Folders (with free space), volumes (with size when known), running containers (with whether they can be browsed). Not in the spec's table; added |
| `/fs/list` | GET | One folder: name, type, size, mtime, mode, owner and group (id and name), symlink target |
| `/fs/stat` | GET | One item; `deep=1` counts files and bytes inside for the Delete dialog, stopping at 100,000 files or 5 seconds; `archive=1` says what an archive holds once unpacked (files, folders, size) for the Extract dialog, or why it can't tell (damaged, or more than 5 seconds to read) |
| `/fs/read` | GET | Text for the editor and its version tag; 413 over the size limit, 415 if binary; `force=1` opens anyway; `tail=1000` for large files |
| `/fs/write` | PUT | Save with `If-Match`; 409 with the current tag on conflict. Keeps mode and owner |
| `/fs/mkdir`, `/fs/newfile`, `/fs/rename`, `/fs/chmod` | POST | Single operations, parameters in the query. Rename takes `name` (same folder). Chmod takes octal `mode`, optional numeric `uid` and `gid`, and `recursive=1` |
| `/fs/delete`, `/fs/copy`, `/fs/move` | POST | Start a job. The body names items in one folder: `{t, dir, names, to: {t, dir}, conflict}`. `conflict` is `fail` (default), `skip` or `overwrite` |
| `/fs/extract`, `/fs/compress` | POST | Start a job. Extract: `{t, dir, names: [archive], name?, to?, conflict}`, where `name` is a new folder to extract into. Compress: `{t, dir, names, name, format}` |
| `/fs/upload` | POST | Create an upload: `{t, dir, name, size, mtime, overwrite}` → `{id, offset, chunkSize}`. `name` may include folders (a dropped folder), which are created. Re-picking the same file returns the same `id` and its offset. 409 `exists` when the name is taken and `overwrite` isn't set. Replaces the spec's one-request multipart upload, since chunks handle small files too |
| `/fs/upload/{id}` | PATCH, HEAD, DELETE | Send a chunk at `Upload-Offset` (with Content-Length, at most `chunkSize`): 409 `offset` with the right offset when it doesn't match, 201 with the entry when it was the last. HEAD reads the offset. DELETE cancels and removes what arrived |
| `/fs/download` | GET | `path=` one file (Range, ETag, `inline=1` for previews) or folder; or `dir=` with `name=` repeated for several items. Folders and selections stream as `format=zip\|tar.gz\|tar` |
| `/volumes/{name}/backup` | GET | The volume as `.tar.gz`, its contents at the top. `/volumes/backup?name=a&name=b` gives one `.tar.gz` with a folder per volume |

Job routes check the request before starting. Problems found then answer the request itself, for the dialog to show: 409 `exists` with the names already there (so the dialog can ask, then retry with `skip` or `overwrite`), 400 `into_itself` or `same_folder`, 507 `no_space`. After that the work is a job: copy, move, extract and compress can be cancelled, and a cancelled job leaves no half-written new file or archive. Each finished job, and each successful single operation, is written to the activity log with type `files`.

Two existing Docker routes cover the "can't be browsed" state: `/docker/containers/{id}/export` downloads the whole filesystem as a tar, and its volumes open as `vol:` locations. Exec gets a 30-second limit for file operations.

## 4. Screens and components

**Files (board 08)** at `/files?t=host:files&path=/www/site-v2`:
- **Locations panel:** host label, then Folders, Volumes (with sizes once calculated, else "unused" or nothing) and Containers. The board's remote host row ("nas-01 · Remote") waits for multi-host in M5.
- **Path bar:** back, forward and up; the breadcrumb turns into an editable path on click; Filter this folder.
- **Action bar:** New file, New folder, Upload and Paste with nothing selected. With a selection: Download, Extract… or Compress…, Copy, Cut, Move to…, Rename (one item only), Permissions…, Delete…, then Clear. The Hidden files switch is remembered per browser.
- **Table:** pinned header, sortable by name, size and modified, file-type icons and colours as on the board, and a ⋯ menu with the board's items and key hints.
- **Keyboard and mouse:** click, Ctrl or Cmd, Shift and select all; Enter, Backspace, Delete, F2, Ctrl+C, X and V; drag rows onto a folder or breadcrumb to move them.
- **Status bar:** item count, selection size, path and free space.
- **Uploads:** the floating panel with per-file progress, chunk count and "resumable", plus Cancel all. A name that already exists makes the upload wait in the panel with Replace and Skip. Dropping files anywhere shows the States board's overlay. Folders keep their structure.

**Editor (board 09)** at `/files/edit?t=…&path=…`:
- **Top bar:** back to Files, host and path, Find, Wrap, the language picker, and Save (blue with ⌘S while unsaved, grey "Saved" otherwise).
- **Tabs:** open files with an unsaved dot. Tabs survive a reload in the same browser tab. Leaving with unsaved changes asks first.
- **Monaco:** line numbers, changed-line gutter marks, minimap, find and replace, multi-cursor.
- **Status bar:** line and column, indentation, encoding, line endings, language, size, mode and owner.
- **Banners and states:** the conflict banner, with Compare opening Monaco's diff view. The States board's three refusal states: binary, too large, and save failed with permission denied (offering Save as a copy… and Copy changes).
- **Save & redeploy** for files in a stack folder needs the Compose CLI from M3. It shows disabled with "Coming in a later milestone", as M1 did for later features.

**Dialogs (board 17):**
- **Delete N items?:** what goes, with sizes and file counts, and "no trash". Over 1,000 files, the folder name must be typed before Delete enables.
- **Permissions:** read, write and run for owner, group and others; live numeric and symbolic readouts; owner and group fields. Adds an "Apply to everything inside" checkbox for folders, since the spec asks for recursive chmod and the board doesn't show it.
- **Move N items to…:** a folder tree across folders and volumes, with the current folder disabled, New folder, Copy here and Move here. Containers aren't in the tree, as on the board. Copying into or out of a container works with Copy, Cut and Paste.
- **New folder, New file:** inline "already exists" errors. New file has "Open in the editor after creating".

**Not designed, so I'll follow the nearest designed dialog:**
- **Rename** uses the New folder layout, with the name selected up to its extension.
- **Compress…** uses the Extract dialog's layout: a name, the format as a segmented control (zip, tar.gz or tar), and "into this folder".
- **Extract's "Ask"** checks for existing names before starting. If there are any, it lists them with Replace them and Skip them.

**New shared components:**
- Switch (Hidden files).
- RadioCards (Extract's Where).
- Tree (Move to).
- PathBar.
- DropOverlay.
- UploadPanel.
- The ⋯ Menu gains key hints and separators.

## 5. Build order

Each step ends with tests passing and a conventional commit. Every screen gets a check against its board, and the differences go to `docs/design-diff.md`.

1. `feat(files): host folders and volumes`. Tests:
   - confinement: `..`, absolute paths, symlinks out of the root, and symlinks inside it, which stay usable;
   - list, stat, read, write, mkdir, rename, delete, chmod and chown;
   - text or binary detection and version tags.
2. `feat(files): container filesystems`, with the fake engine's in-memory container filesystem. Tests: list parsing (odd names, symlinks, devices); a write keeps mode and owner; the archive PUT carries uid and gid; an image without `find` or `stat` gives a clear error. Plus `make test-docker`, an opt-in run of the same tests against real Docker with a `docklet-test-files` container.
3. `feat(files): tar streams and archives`. Tests:
   - each archive format in and out;
   - extract drops absolute paths and `..` entries, and skips symlinks that point outside the root;
   - a hostile zip doesn't write outside its target.
4. `feat(agent): file routes` and `feat(server): file jobs`. Tests: each route against a temp root and the fake engine, conflicts on save, jobs with progress and cancel, and activity log entries.
5. `feat(files): chunked uploads`. Tests:
   - resume after a dropped chunk;
   - a wrong offset gets 409;
   - an oversized chunk is refused;
   - re-picking the same file after a reload resumes;
   - expiry, and an atomic finish.
6. `feat(files): downloads, previews and volume backups`. Tests: Range, zip and tar.gz streams, and the preview headers.
7. `feat(web): files explorer`: locations, path bar, table, selection, keyboard, filter, hidden files and status bar. Check against board 08.
8. `feat(web): file dialogs`: new file and folder, rename, delete, permissions, move to, extract and compress. Check against board 17 and known issue 2.
9. `feat(web): uploads, drop overlay, copy and paste, drag to move`.
10. `feat(web): editor`: Monaco, tabs, save, conflict and compare, find, wrap, language, and the refusal states. Check against boards 09 and 18.
11. `feat(web): file entry points`: container and volume buttons, Download backup(s), the "can't be browsed" state, and the Files tab enabled.
12. `build: proxy test with a 100 MB cap` and a full run of the done criteria (section 6).

`make dev-fake` gets a scratch folder seeded with the board's sample tree as its `files` root, so the explorer looks like the board in development.

## 6. Checking the done criteria

On your Docker, with the `docklet:m2` image and throwaway `docklet-test-*` containers and volumes:

1. **Edit in a container:**
   - Start `docklet-test-files` (alpine) with a file owned by `1000:1000` and mode `0640`.
   - Open it in the editor, change a line and save.
   - Check with `docker exec … stat` that the content changed and the mode and owner didn't.
   - Repeat in a read-only container to see the permission-denied state.
2. **500 MB through a 100 MB cap:**
   - The HTTPS override in `deploy/` gets a test variant that refuses request bodies over 100 MB in Caddy.
   - Upload a 500 MB file through it, then compare its SHA-256 on both sides.
   - Cut the connection mid-upload (stop Caddy for a few seconds), then check it resumes from the last chunk.

**Run on 4 Dec 2026** (step 12, Docker Desktop, `docklet:m2`):

- The test variant is `deploy/proxy-test`, started with `make proxy-test-up` and removed with `make proxy-test-down`. **Changed while building:** it's a standalone stack, not an override of `docker-compose.yml`. An override would reuse that file's `docklet-data` volume and image, and the test must leave the real install alone.
- Caddy answers 413 to a single 150 MB request and passes a 50 MB one.
- Criterion 1 passes. After the save, `stat` gives `1000:1000 640` with the new content. In the read-only container (`--read-only`), saving `/etc/motd` shows the read-only banner, not the permission-denied one ("Couldn't save: read-only motd is on a read-only filesystem…"), and the file is unchanged. That's the right state for that cause.
- Criterion 2 passes. A 500 MB upload sent 10 chunks of 50 MB. Caddy was stopped at 30%, so the fifth chunk (at 200 MB) failed all four tries and the upload paused at "Connection lost at chunk 5 of 10". Resume continued from 200 MB, not from the start. The SHA-256 inside the volume matched the original, and no partial file was left behind.
- Through the proxy the panel sent `X-Content-Type-Options` twice on agent responses: the reverse proxy adds the agent's security headers to the panel's own. Fixed so that the agent's value replaces the panel's for every security header, as it already did for the CSP.

## 7. Decisions on open questions

Answered 4 Dec 2026: the first four use the defaults.

1. **Monaco: CDN or bundled?**
   - The spec says to load Monaco from a CDN on first use, with a plain textarea when offline.
   - Bundling it into the binary and loading it only when the editor first opens works on a LAN with no internet. That's why M1 self-hosts the fonts.
   - It keeps the current CSP (`script-src 'self'`) and sends nothing to a third party.
   - The cost is roughly 3–4 MB more in the binary (about 1 MB gzipped): only the editor core and its plain syntax highlighting, without the heavy language services.
   - The textarea fallback stays for when the editor can't load.
   - **Decided:** bundle it.
2. **Volumes the volume mount can't reach.** On your Docker Desktop, the engine's volumes aren't visible through the `/var/lib/docker/volumes` mount. The same goes for rootless Docker, and for any install without that mount.
   - **Decided:** when a volume's folder isn't reachable, Docklet starts a small helper container (from its own image) with the volume mounted. It browses the volume through that container, the same way as any container, and removes the helper after 10 minutes unused.
   - Helpers are labelled `docklet.helper=true` and hidden from the Containers list and the dashboard.
3. **Global search.** The header's search box covers containers, images, volumes and files. No milestone lists it, and the spec's `/fs/search` has no designed place in the Files screen.
   - **Decided:** search stays disabled in M2 and gets its own step after M2, building `/fs/search` with the header box.
4. **Previews.** "Preview images, video, audio and PDF inline" has no board.
   - **Decided:** Open on those files shows them in a new browser tab, served inline with the sandboxing headers.

5. **Who owns new files.** The spec only says new files in containers belong to root.
   - **Decided (4 Dec 2026):** new files and folders in host folders and volumes (New file, New folder, uploads, extracted archives) take the owner and group of the folder they're created in, so an app running as that user can still change them. In containers they stay root's.
   - Copy and move keep each item's own owner, in both.
   - Archive extraction and copying also skip entries that could land outside the target: absolute names, `..` anywhere, drive letters, and links that lead out of the location. They're listed in the job's result, not silently dropped. Docker refuses a whole archive when a relative link climbs above the folder it unpacks into, so for containers those links are skipped too.

6. **"Apply to everything inside" in Permissions.** A plain `chmod -R 755` makes every file executable, and `chmod -R 644` leaves the folders inside unopenable.
   - **Decided (4 Dec 2026):** the folder itself gets the mode exactly. Folders inside get the same permission bits. Files inside get the read and write bits, plus Run only where the mode has it and the file already had Run for someone, as chmod's `X` does. Everything inside keeps its own setuid, setgid and sticky bits.
   - Containers get the same result from one `chmod -R` with `+`, `-` and `+X` clauses. `=` isn't used, because BusyBox's chmod clears a class before judging `X` under `=`, which drops Run from scripts.
   - The dialog says this under the checkbox.

## 8. Assumptions

I'll go with these unless you say otherwise.

- **Containers in Files** are running ones. The exec calls that list folders need a running container. Stopped containers don't appear under Containers in the Locations panel. Their row's Files button says "Start it to browse its files", and the container page offers downloading its filesystem as .tar, which works stopped.
- **Owner names.** Host folders show numeric uid and gid, plus "root" for 0. Docklet runs in a container, so the host's user names aren't available to it. The board's "1000 (deploy)" would need the host's `/etc/passwd`. Containers show the names from inside the container.
- **Volume sizes** in the Locations panel reuse the cached disk usage from the dashboard. They show nothing until it has been calculated, so opening Files never triggers `/system/df`.
- **Settings defaults** come from Settings · General in M4: show hidden files, open text files in the editor, confirm before overwriting, editor size limit and folder download format. Until then they use the board's defaults (off, on, on, `DOCKLET_MAX_EDIT_MB`, zip). The Hidden files switch is remembered per browser.
- **Download backups** for several volumes give one `.tar.gz` with a folder per volume, because browsers block several downloads at once. The Inspect panel's warning to stop databases first is shown before it starts.
- **Paths** in URLs and the API are relative to the location and always start with `/`. The breadcrumb shows the location's name first, as on the board ("files / www / site-v2"). The status bar shows the real path ("/data/www/site-v2").
- **Activity log:** every change to files (save, create, rename, delete, chmod and chown, move, copy, upload, extract, compress) is written with type `files`, the location and path as target. File contents are never written to it.
- **Symlinks** show with their target and open as the folder or file they point to, as long as it's inside the same root. Links leaving the root show as broken.
- **Uploads** go one file at a time, chunks in order. A name that's already there waits in the panel for Replace or Skip while the others go on.
- **The clipboard** (Copy, Cut, Paste) lasts for the browser tab, reloads included, and works across locations on the same host.
