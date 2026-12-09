package fakedocker

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"docklet/internal/registry"
)

// ---- images ----

func (im *img) tags() []string {
	out := []string{}
	if im.Repo != "" {
		out = append(out, im.Repo+":"+im.Tag)
	}
	return append(out, im.Extra...)
}

// digests are the image's RepoDigests: none for an untagged or locally built image.
func (im *img) digests() []string {
	repo := im.Pulled
	if repo == "" {
		repo = im.Repo
	}
	if repo == "" || im.Local {
		return []string{}
	}
	d := im.Digest
	if d == "" {
		d = "sha256:" + fakeID("digest:"+im.ID)
	}
	return []string{repo + "@" + d}
}

func (im *img) labels() map[string]string {
	if im.Labels == nil {
		return map[string]string{}
	}
	return im.Labels
}

func (e *Engine) usersOf(im *img) []*ctr {
	var out []*ctr
	for _, c := range e.containers {
		if e.imageFor(c) == im {
			out = append(out, c)
		}
	}
	return out
}

func (e *Engine) listImages(w http.ResponseWriter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []map[string]any{}
	for _, im := range e.images {
		out = append(out, map[string]any{"Id": "sha256:" + im.ID, "RepoTags": im.tags(), "RepoDigests": im.digests(),
			"Created": e.start.Add(-im.Age).Unix(), "Size": im.SizeMB * mb, "SharedSize": -1, "Containers": len(e.usersOf(im)), "Labels": im.labels()})
	}
	writeJSON(w, 200, out)
}

func (e *Engine) findImage(ref string) *img {
	if name, d, ok := strings.Cut(ref, "@"); ok { // repo[:tag]@sha256:…
		if i := strings.LastIndexByte(name, ':'); i > strings.LastIndexByte(name, '/') {
			name = name[:i]
		}
		for _, im := range e.images {
			if slices.Contains(im.digests(), name+"@"+d) {
				return im
			}
		}
		return nil
	}
	ref = strings.TrimPrefix(ref, "sha256:")
	for _, im := range e.images {
		if im.ID == ref || (len(ref) >= 6 && strings.HasPrefix(im.ID, ref)) || slices.Contains(im.tags(), ref) {
			return im
		}
	}
	return nil
}

// untag takes repo:tag off whichever image has it, as pulling a newer image does.
func (e *Engine) untag(ref string) {
	for _, im := range e.images {
		if im.Repo != "" && im.Repo+":"+im.Tag == ref {
			if im.Pulled == "" && im.Digest != "" {
				im.Pulled = im.Repo
			}
			if len(im.Extra) > 0 {
				im.Repo, im.Tag, _ = strings.Cut(im.Extra[0], ":")
				im.Extra = im.Extra[1:]
			} else {
				im.Repo, im.Tag = "", ""
			}
		}
		im.Extra = slices.DeleteFunc(im.Extra, func(t string) bool { return t == ref })
	}
}

// tagImage is POST /images/{name}/tag?repo=…&tag=….
func (e *Engine) tagImage(w http.ResponseWriter, r *http.Request, im *img) {
	repo, tag := r.URL.Query().Get("repo"), r.URL.Query().Get("tag")
	if repo == "" {
		fail(w, 400, "repository name must have at least one component")
		return
	}
	if tag == "" {
		tag = "latest"
	}
	ref := repo + ":" + tag
	e.mu.Lock()
	if !slices.Contains(im.tags(), ref) {
		e.untag(ref)
		if im.Repo == "" {
			im.Repo, im.Tag = repo, tag
		} else {
			im.Extra = append(im.Extra, ref)
		}
	}
	e.mu.Unlock()
	e.emit("image", "tag", "sha256:"+im.ID, map[string]string{"name": ref})
	w.WriteHeader(201)
}

func (e *Engine) image(w http.ResponseWriter, r *http.Request, rest string) {
	action := ""
	for _, a := range []string{"/json", "/history", "/tag"} {
		if strings.HasSuffix(rest, a) {
			action, rest = a[1:], strings.TrimSuffix(rest, a)
		}
	}
	e.mu.Lock()
	im := e.findImage(rest)
	e.mu.Unlock()
	if im == nil {
		fail(w, 404, "No such image: "+rest)
		return
	}
	switch {
	case action == "json":
		cfg := map[string]any{"Entrypoint": im.Entrypoint, "Cmd": im.Cmd, "ExposedPorts": map[string]any{}, "Env": []string{"PATH=/usr/local/bin:/usr/bin:/bin"}, "Labels": im.labels()}
		for _, p := range im.Exposed {
			cfg["ExposedPorts"].(map[string]any)[p] = map[string]any{}
		}
		writeJSON(w, 200, map[string]any{"Id": "sha256:" + im.ID, "RepoTags": im.tags(), "RepoDigests": im.digests(), "Created": rfc(e.start.Add(-im.Age)),
			"Size": im.SizeMB * mb, "Os": "linux", "Architecture": "amd64", "Config": cfg,
			"RootFS": map[string]any{"Type": "layers", "Layers": make([]string, max(1, len(im.Layers)))}})
	case action == "tag" && r.Method == "POST":
		e.tagImage(w, r, im)
	case action == "history":
		out := []map[string]any{}
		layers := im.Layers
		if len(layers) == 0 {
			layers = [][2]any{{"FROM scratch", float64(im.SizeMB)}}
		}
		for i := len(layers) - 1; i >= 0; i-- {
			l := layers[i]
			out = append(out, map[string]any{"Id": "<missing>", "Created": e.start.Add(-im.Age).Unix(),
				"CreatedBy": "/bin/sh -c #(nop) " + l[0].(string), "Size": int64(l[1].(float64) * mb), "Tags": nil})
		}
		writeJSON(w, 200, out)
	case r.Method == "DELETE":
		e.mu.Lock()
		if users := e.usersOf(im); len(users) > 0 {
			e.mu.Unlock()
			fail(w, 409, fmt.Sprintf("conflict: unable to remove repository reference %q (must force) - container %s is using its referenced image %s", rest, users[0].ID[:12], im.ID[:12]))
			return
		}
		e.images = slices.DeleteFunc(e.images, func(x *img) bool { return x == im })
		e.mu.Unlock()
		e.emit("image", "delete", "sha256:"+im.ID, map[string]string{"name": rest})
		writeJSON(w, 200, []map[string]string{{"Untagged": rest}, {"Deleted": "sha256:" + im.ID}})
	default:
		fail(w, 404, "page not found")
	}
}

// pull streams progress like the real engine, for /images/create?fromImage=...&tag=...
func (e *Engine) pull(w http.ResponseWriter, r *http.Request) {
	from, tag := r.URL.Query().Get("fromImage"), r.URL.Query().Get("tag")
	if tag == "" {
		if i := strings.LastIndexByte(from, ':'); i > strings.LastIndexByte(from, '/') {
			from, tag = from[:i], from[i+1:]
		} else {
			tag = "latest"
		}
	}
	if strings.Contains(from, "doesnotexist") {
		fail(w, 404, "pull access denied for "+from+", repository does not exist or may require 'docker login'")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	flush := func() { http.NewResponseController(w).Flush() }
	enc.Encode(map[string]string{"status": "Pulling from " + from, "id": tag})
	e.mu.Lock()
	have := e.findImage(from+":"+tag) != nil
	if have && e.reg != nil {
		if r, err := registry.Parse(from + ":" + tag); err == nil {
			if _, d, ok := e.reg.Get(r.Registry+"/"+r.Repo, tag); ok && d != e.findImage(from+":"+tag).Digest {
				have = false // the registry has a newer build
			}
		}
	}
	e.mu.Unlock()
	if have {
		enc.Encode(map[string]string{"status": "Digest: sha256:" + fakeID(from+tag)})
		enc.Encode(map[string]string{"status": "Status: Image is up to date for " + from + ":" + tag})
		return
	}
	layers := []struct {
		id    string
		total int64
	}{{"a2318d6c47ec", 29 * mb}, {"5b1f7c8e0d33", 64 * mb}, {"c90e1a24f7b8", 208 * mb}, {"41d7f3b06e2a", 121 * mb}, {"e8b52c19a0d4", 12 * mb}}
	for _, l := range layers {
		enc.Encode(map[string]string{"status": "Pulling fs layer", "id": l.id})
	}
	flush()
	for step := 1; step <= 10; step++ {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
		for _, l := range layers {
			cur := l.total * int64(step) / 10
			enc.Encode(map[string]any{"status": "Downloading", "id": l.id,
				"progressDetail": map[string]int64{"current": cur, "total": l.total}, "progress": fmt.Sprintf("%d/%d", cur, l.total)})
		}
		flush()
	}
	for _, l := range layers {
		enc.Encode(map[string]string{"status": "Pull complete", "id": l.id})
	}
	enc.Encode(map[string]string{"status": "Digest: sha256:" + fakeID(from+tag)})
	enc.Encode(map[string]string{"status": "Status: Downloaded newer image for " + from + ":" + tag})
	flush()
	e.mu.Lock()
	if e.pullNewer(from, tag) {
		// the registry's image, with its digest and labels
	} else if e.findImage(from+":"+tag) == nil {
		e.images = append([]*img{{ID: fakeID("img:" + from + tag), Repo: from, Tag: tag, SizeMB: 434, Age: 0}}, e.images...)
	}
	e.mu.Unlock()
	e.emit("image", "pull", from+":"+tag, map[string]string{"name": from + ":" + tag})
}

// ---- volumes ----

func (e *Engine) volUsers(name string) []*ctr {
	var out []*ctr
	for _, c := range e.containers {
		for _, m := range c.Mounts {
			if m.Type == "volume" && m.Name == name {
				out = append(out, c)
			}
		}
	}
	return out
}

func (e *Engine) volJSON(v *vol) map[string]any {
	labels := map[string]string{}
	maps.Copy(labels, v.Labels)
	opts := map[string]string{}
	maps.Copy(opts, v.Opts)
	if v.Project != "" {
		labels["com.docker.compose.project"] = v.Project
		labels["com.docker.compose.volume"] = strings.TrimPrefix(v.Name, v.Project+"_")
	}
	if len(v.Name) == 64 {
		labels["com.docker.volume.anonymous"] = ""
	}
	return map[string]any{"Name": v.Name, "Driver": "local", "Mountpoint": "/var/lib/docker/volumes/" + v.Name + "/_data",
		"CreatedAt": v.Created.Format(time.RFC3339), "Labels": labels, "Scope": "local", "Options": opts}
}

func (e *Engine) listVolumes(w http.ResponseWriter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []map[string]any{}
	for _, v := range e.volumes {
		out = append(out, e.volJSON(v))
	}
	writeJSON(w, 200, map[string]any{"Volumes": out, "Warnings": nil})
}

func (e *Engine) createVolume(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name       string
		Driver     string
		DriverOpts map[string]string
		Labels     map[string]string
	}
	json.NewDecoder(r.Body).Decode(&body)
	if body.Name == "" {
		body.Name = fakeID(time.Now().String())
	}
	e.mu.Lock()
	for _, v := range e.volumes {
		if v.Name == body.Name {
			e.mu.Unlock()
			writeJSON(w, 201, e.volJSON(v))
			return
		}
	}
	v := &vol{Name: body.Name, Created: e.now(), Labels: body.Labels, Opts: body.DriverOpts}
	e.volumes = append(e.volumes, v)
	e.mu.Unlock()
	e.emit("volume", "create", v.Name, map[string]string{"driver": "local"})
	writeJSON(w, 201, e.volJSON(v))
}

func (e *Engine) volume(w http.ResponseWriter, r *http.Request, name string) {
	e.mu.Lock()
	var v *vol
	for _, x := range e.volumes {
		if x.Name == name {
			v = x
		}
	}
	e.mu.Unlock()
	if v == nil {
		fail(w, 404, "get "+name+": no such volume")
		return
	}
	switch r.Method {
	case "GET":
		writeJSON(w, 200, e.volJSON(v))
	case "DELETE":
		e.mu.Lock()
		if users := e.volUsers(name); len(users) > 0 {
			e.mu.Unlock()
			fail(w, 409, "remove "+name+": volume is in use - ["+users[0].ID+"]")
			return
		}
		e.volumes = slices.DeleteFunc(e.volumes, func(x *vol) bool { return x == v })
		e.mu.Unlock()
		e.emit("volume", "destroy", name, map[string]string{"driver": "local"})
		w.WriteHeader(204)
	default:
		fail(w, 405, "method not allowed")
	}
}

// ---- networks ----

func (e *Engine) netJSON(n *netw) map[string]any {
	labels := map[string]string{}
	if n.Origin != "" {
		labels["com.docker.compose.project"] = n.Origin
		labels["com.docker.compose.network"] = "default"
	}
	if n.Docklet {
		labels["docklet.created"] = "true"
	}
	members := map[string]any{}
	for _, c := range e.containers {
		if ip, ok := c.Nets[n.Name]; ok && n.Name != "host" {
			addr := ""
			if ip != "" && c.running() {
				addr = ip + "/16"
			}
			members[c.ID] = map[string]any{"Name": c.Name, "IPv4Address": addr, "MacAddress": "02:42:ac:11:00:02", "IPv6Address": ""}
		}
	}
	if n.Name == "host" {
		for _, c := range e.containers {
			if _, ok := c.Nets["host"]; ok {
				members[c.ID] = map[string]any{"Name": c.Name, "IPv4Address": "", "MacAddress": "", "IPv6Address": ""}
			}
		}
	}
	cfg := []map[string]string{}
	if n.Subnet != "" {
		cfg = append(cfg, map[string]string{"Subnet": n.Subnet, "Gateway": n.Gateway})
	}
	return map[string]any{"Name": n.Name, "Id": n.ID, "Created": rfc(e.start.Add(-30 * day)), "Scope": "local", "Driver": n.Driver,
		"EnableIPv6": false, "IPAM": map[string]any{"Driver": "default", "Config": cfg}, "Internal": n.Internal, "Attachable": n.Docklet,
		"Containers": members, "Options": map[string]string{}, "Labels": labels}
}

func (e *Engine) listNetworks(w http.ResponseWriter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []map[string]any{}
	for _, n := range e.networks {
		j := e.netJSON(n)
		j["Containers"] = map[string]any{} // the list endpoint leaves this empty, like the real engine
		out = append(out, j)
	}
	writeJSON(w, 200, out)
}

func (e *Engine) findNet(ref string) *netw {
	for _, n := range e.networks {
		if n.ID == ref || n.Name == ref || (len(ref) >= 6 && strings.HasPrefix(n.ID, ref)) {
			return n
		}
	}
	return nil
}

func (e *Engine) createNetwork(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name       string
		Driver     string
		Internal   bool
		Attachable bool
		IPAM       struct{ Config []map[string]string }
		Labels     map[string]string
	}
	json.NewDecoder(r.Body).Decode(&body)
	e.mu.Lock()
	if e.findNet(body.Name) != nil {
		e.mu.Unlock()
		fail(w, 409, "network with name "+body.Name+" already exists")
		return
	}
	n := &netw{ID: fakeID("net:" + body.Name), Name: body.Name, Driver: body.Driver, Internal: body.Internal, Docklet: body.Labels["docklet.created"] == "true"}
	if n.Driver == "" {
		n.Driver = "bridge"
	}
	if len(body.IPAM.Config) > 0 {
		n.Subnet, n.Gateway = body.IPAM.Config[0]["Subnet"], body.IPAM.Config[0]["Gateway"]
	} else {
		n.Subnet, n.Gateway = fmt.Sprintf("172.%d.0.0/16", 23+len(e.networks)), fmt.Sprintf("172.%d.0.1", 23+len(e.networks))
	}
	e.networks = append(e.networks, n)
	e.mu.Unlock()
	e.emit("network", "create", n.ID, map[string]string{"name": n.Name, "type": n.Driver})
	writeJSON(w, 201, map[string]string{"Id": n.ID, "Warning": ""})
}

func (e *Engine) network(w http.ResponseWriter, r *http.Request, ref, action string) {
	e.mu.Lock()
	n := e.findNet(ref)
	e.mu.Unlock()
	if n == nil {
		fail(w, 404, "network "+ref+" not found")
		return
	}
	switch {
	case action == "" && r.Method == "GET":
		e.mu.Lock()
		j := e.netJSON(n)
		e.mu.Unlock()
		writeJSON(w, 200, j)
	case action == "" && r.Method == "DELETE":
		if n.Name == "bridge" || n.Name == "host" || n.Name == "none" {
			fail(w, 403, n.Name+" is a pre-defined network and cannot be removed")
			return
		}
		e.mu.Lock()
		for _, c := range e.containers {
			if _, ok := c.Nets[n.Name]; ok {
				e.mu.Unlock()
				fail(w, 403, "error while removing network: network "+n.Name+" id "+n.ID+" has active endpoints")
				return
			}
		}
		e.networks = slices.DeleteFunc(e.networks, func(x *netw) bool { return x == n })
		e.mu.Unlock()
		e.emit("network", "destroy", n.ID, map[string]string{"name": n.Name})
		w.WriteHeader(204)
	case (action == "connect" || action == "disconnect") && r.Method == "POST":
		var body struct{ Container string }
		json.NewDecoder(r.Body).Decode(&body)
		e.mu.Lock()
		c := e.find(body.Container)
		if c == nil {
			e.mu.Unlock()
			fail(w, 404, "No such container: "+body.Container)
			return
		}
		if action == "connect" {
			c.Nets[n.Name] = strings.TrimSuffix(n.Gateway, ".1") + fmt.Sprintf(".%d", 20+len(c.Nets))
		} else {
			delete(c.Nets, n.Name)
		}
		e.mu.Unlock()
		e.emit("network", action, n.ID, map[string]string{"name": n.Name, "container": c.ID})
		w.WriteHeader(200)
	default:
		fail(w, 404, "page not found")
	}
}

// ---- disk usage ----

func (e *Engine) systemDF(w http.ResponseWriter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	time.Sleep(300 * time.Millisecond) // the real call is slow
	vols := []map[string]any{}
	for _, v := range e.volumes {
		j := e.volJSON(v)
		j["UsageData"] = map[string]any{"Size": v.SizeMB * mb, "RefCount": len(e.volUsers(v.Name))}
		vols = append(vols, j)
	}
	imgs := []map[string]any{}
	var layers int64
	for _, im := range e.images {
		layers += im.SizeMB * mb
		imgs = append(imgs, map[string]any{"Id": "sha256:" + im.ID, "RepoTags": im.tags(), "Size": im.SizeMB * mb, "SharedSize": 0, "Containers": len(e.usersOf(im)),
			"Created": e.start.Add(-im.Age).Unix()})
	}
	ctrs := []map[string]any{}
	for _, c := range e.containers {
		size := int64(2 * mb)
		if c.Name == "backup-job" {
			size = 12 * mb
		}
		ctrs = append(ctrs, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "State": c.state(), "SizeRw": size})
	}
	cache := []map[string]any{}
	for _, c := range e.cache {
		used := e.start.Add(-c.Used)
		cache = append(cache, map[string]any{"ID": c.ID, "Size": c.MB * mb, "InUse": false, "Shared": false,
			"CreatedAt": rfc(used.Add(-day)), "LastUsedAt": rfc(used)})
	}
	writeJSON(w, 200, map[string]any{"LayersSize": layers, "Images": imgs, "Containers": ctrs, "Volumes": vols, "BuildCache": cache})
}

// cacheRec is one build cache record and how long ago it was last used.
type cacheRec struct {
	ID   string
	MB   int64
	Used time.Duration
}

// seedCache is 1946 MB of build cache: 1420 MB not used for weeks, 526 MB from
// yesterday's build.
func seedCache() []cacheRec {
	return []cacheRec{
		{"bc-old1", 812, 37 * day}, {"bc-old2", 366, 40 * day}, {"bc-old3", 242, 52 * day},
		{"bc-new1", 402, day}, {"bc-new2", 124, 2 * day},
	}
}

// pruneBuildCache removes build cache; with an until filter only records last used
// longer ago than that.
func (e *Engine) pruneBuildCache(w http.ResponseWriter, r *http.Request) {
	var f map[string][]string
	_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &f)
	var keep time.Duration
	if len(f["until"]) > 0 {
		d, err := time.ParseDuration(f["until"][0])
		if err != nil {
			fail(w, 400, "invalid filter 'until'")
			return
		}
		keep = d
	}
	e.mu.Lock()
	deleted := []string{}
	var freed int64
	e.cache = slices.DeleteFunc(e.cache, func(c cacheRec) bool {
		if c.Used < keep {
			return false
		}
		deleted = append(deleted, c.ID)
		freed += c.MB * mb
		return true
	})
	e.mu.Unlock()
	writeJSON(w, 200, map[string]any{"CachesDeleted": deleted, "SpaceReclaimed": freed})
}

// pruneImages removes unused images; with dangling=true (the default) only untagged ones.
func (e *Engine) pruneImages(w http.ResponseWriter, r *http.Request) {
	var f map[string][]string
	_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &f)
	onlyDangling := len(f["dangling"]) == 0 || f["dangling"][0] != "false"
	e.mu.Lock()
	var gone []*img
	var freed int64
	e.images = slices.DeleteFunc(e.images, func(im *img) bool {
		if len(e.usersOf(im)) > 0 || onlyDangling && im.Repo != "" {
			return false
		}
		gone = append(gone, im)
		freed += im.SizeMB * mb
		return true
	})
	e.mu.Unlock()
	deleted := []map[string]string{}
	for _, im := range gone {
		deleted = append(deleted, map[string]string{"Deleted": "sha256:" + im.ID})
		e.emit("image", "delete", "sha256:"+im.ID, nil)
	}
	writeJSON(w, 200, map[string]any{"ImagesDeleted": deleted, "SpaceReclaimed": freed})
}
