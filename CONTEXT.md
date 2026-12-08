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
