# Docklet

A web panel for running Docker on one or more machines: containers, images, volumes, networks and their files, through one browser UI.

## Language

### Machines

**Host**:
One machine Docklet manages, reached through its agent. `local` is the built-in one.
_Avoid_: Node, server, machine (in UI copy)

**Agent**:
The Docklet process on a host that talks to Docker and the filesystem for the panel.
_Avoid_: Worker, daemon

**Panel**:
The Docklet server the browser talks to; it forwards host work to agents.
_Avoid_: Backend, master

### Files

**Location**:
One place files live on a host: a host folder, a volume, or a container's filesystem.
_Avoid_: Root, mount, source

**Host folder**:
A folder on the host that the agent is configured to offer as a location.
_Avoid_: Root, share

### Search

**Global search**:
The header box and the search page it opens (`/search`): one query across containers, images, volumes and mounts, networks and templates on every online host, plus file names (and, when asked, text inside files) in every host's host folders and volumes.

**Best match**:
The container a Global search names: the one called the query, or else the first whose name starts with it.
_Avoid_: Quick search, omnibox, header search

**Folder search**:
A search of file names below the folder open in Files, in any kind of location, containers included.
_Avoid_: Recursive filter, deep search

**Stopped early**:
A file search that hit its limit (matches, time or entries walked) before finishing, so more matches may exist.
_Avoid_: Partial, truncated, timed out

### Image updates

**Image update**:
A newer image for the image a container runs, found by checking its registry without pulling. One of a New build, a New version or a Major.
_Avoid_: Upgrade (in UI copy), outdated

**New build**:
The tag a container uses now points at a newer image (same tag, new digest). Updating pulls and recreates; compose.yaml doesn't change.
_Avoid_: Patch, rebuild

**New version**:
A newer tag in the same line (grafana 11.2 → 11.3.1). Updating changes the image line in compose.yaml.
_Avoid_: Minor update

**Major**:
A newer tag in a later line (16 → 17, or a new month for calendar versions), which may break things.

**Update Docklet**:
Moving Docklet itself to its newest image, on every host, from one button: agents first, the panel last. Not an Image update: those never touch Docklet's own containers.
_Avoid_: Self-update, upgrade (in UI copy)

**Roll back**:
Putting a container back on the image it ran before an update: on its own when the new one isn't healthy, or by hand for 7 days, while Docklet keeps the old image.
_Avoid_: Revert, downgrade

### Alerts

**Alert**:
A message Docklet sends about something that needs a person: a crash loop, a host offline, a failed job. Alerts go to push devices and channels; notifications are what the browser and the panel's bell show.
_Avoid_: Notification (for what's sent out), alarm

**Rule**:
One kind of alert (Crash loop, Disk almost full), with whether it's on and where it sends.

**Channel**:
Another app alerts can go to: ntfy, Discord, email or a webhook.
_Avoid_: Integration, provider

**Push device**:
A browser or Home Screen app that turned push on and gets alerts from Docklet directly.
_Avoid_: Subscriber

**Quiet hours**:
Hours when Normal alerts wait until morning; Critical ones still come through.
_Avoid_: Do not disturb

**Digest**:
Alerts that are gathered and sent once a day at 09:00 (image updates).
