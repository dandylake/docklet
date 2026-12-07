package fakedocker

// A small in-memory filesystem per container, enough to answer the commands and
// archive calls Docklet's file layer uses: find … -exec stat, stat, readlink, mkdir,
// mv, rm, chmod and chown, plus GET, HEAD and PUT on /containers/{id}/archive.
// Messages follow BusyBox, which most small images ship.

import (
	"archive/tar"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sIFMT  = 0o170000
	sIFDIR = 0o040000
	sIFREG = 0o100000
	sIFLNK = 0o120000
)

type node struct {
	mode     uint32 // type bits and permissions
	uid, gid int
	mtime    time.Time
	data     []byte
	link     string
	kids     map[string]*node
}

func (n *node) isDir() bool  { return n.mode&sIFMT == sIFDIR }
func (n *node) isLink() bool { return n.mode&sIFMT == sIFLNK }

type memFS struct {
	mu    sync.Mutex
	root  *node
	users map[int]string
}

var (
	errNoEnt  = errors.New("No such file or directory")
	errNotDir = errors.New("Not a directory")
	errExist  = errors.New("File exists")
	errInval  = errors.New("Invalid argument")
	errLoop   = errors.New("Symbolic link loop")
)

func newMemFS(name string, now time.Time) *memFS {
	m := &memFS{root: &node{mode: sIFDIR | 0o755, mtime: now, kids: map[string]*node{}}, users: map[int]string{0: "root"}}
	day := 24 * time.Hour
	dir := func(p string, perm uint32, uid int, age time.Duration) {
		parent, base, _ := m.parent(p)
		parent.kids[base] = &node{mode: sIFDIR | perm, uid: uid, gid: uid, mtime: now.Add(-age), kids: map[string]*node{}}
	}
	file := func(p string, perm uint32, uid int, age time.Duration, text string) {
		parent, base, _ := m.parent(p)
		parent.kids[base] = &node{mode: sIFREG | perm, uid: uid, gid: uid, mtime: now.Add(-age), data: []byte(text)}
	}
	link := func(p, target string) {
		parent, base, _ := m.parent(p)
		parent.kids[base] = &node{mode: sIFLNK | 0o777, mtime: now.Add(-30 * day), link: target}
	}
	for _, d := range []string{"/bin", "/etc", "/tmp", "/usr", "/usr/share", "/var", "/var/log"} {
		dir(d, 0o755, 0, 30*day)
	}
	m.root.kids["tmp"].mode = sIFDIR | 0o1777
	file("/etc/hostname", 0o644, 0, day, name+"\n")
	file("/etc/os-release", 0o644, 0, 30*day, "NAME=\"Alpine Linux\"\nID=alpine\nVERSION_ID=3.20.3\n")
	switch name {
	case "nextcloud":
		m.users[33] = "www-data"
		dir("/var/www", 0o755, 0, 6*day)
		dir("/var/www/html", 0o755, 33, 6*day)
		dir("/var/www/html/config", 0o750, 33, 2*day)
		dir("/var/www/html/data", 0o770, 33, time.Hour)
		file("/var/www/html/index.php", 0o644, 33, 6*day, "<?php\nrequire_once __DIR__ . '/lib/base.php';\nOC::handleRequest();\n")
		file("/var/www/html/status.php", 0o644, 33, 6*day, "<?php\nrequire_once __DIR__ . '/lib/base.php';\n")
		file("/var/www/html/config/config.php", 0o640, 33, 2*day, "<?php\n$CONFIG = array (\n  'instanceid' => 'oc8xk2l1',\n  'datadirectory' => '/var/www/html/data',\n  'dbtype' => 'pgsql',\n  'memory_limit' => '512M',\n);\n")
		file("/var/www/html/data/nextcloud.log", 0o640, 33, time.Hour, "{\"level\":2,\"message\":\"status.php returned 500\"}\n")
		link("/var/www/html/latest", "config/config.php")
	case "nginx-proxy":
		m.users[101] = "nginx"
		dir("/etc/nginx", 0o755, 0, 12*day)
		dir("/etc/nginx/conf.d", 0o755, 0, 3*day)
		file("/etc/nginx/nginx.conf", 0o644, 0, 12*day, "user nginx;\nworker_processes auto;\n\nevents { worker_connections 1024; }\n\nhttp {\n    include /etc/nginx/conf.d/*.conf;\n}\n")
		file("/etc/nginx/conf.d/default.conf", 0o644, 0, 3*day, "server {\n    listen 80;\n    server_name site.example.com;\n    root /usr/share/nginx/html;\n}\n")
		dir("/usr/share/nginx", 0o755, 0, 12*day)
		dir("/usr/share/nginx/html", 0o755, 101, 3*day)
		file("/usr/share/nginx/html/index.html", 0o644, 101, 3*day, "<!doctype html>\n<title>Site v2</title>\n")
		link("/usr/share/nginx/html/escape", "/etc/nginx")
	case "postgres":
		m.users[70] = "postgres"
		dir("/var/lib", 0o755, 0, 30*day)
		dir("/var/lib/postgresql", 0o755, 70, 30*day)
		dir("/var/lib/postgresql/data", 0o700, 70, time.Hour)
		file("/var/lib/postgresql/data/PG_VERSION", 0o600, 70, 30*day, "16\n")
	default:
		dir("/app", 0o755, 0, 7*day)
		file("/app/config.yml", 0o644, 0, 7*day, "# "+name+"\nlog_level: info\n")
	}
	return m
}

// walk resolves p. follow says whether a link as the last part is followed. It
// returns the node and the path with every link resolved.
func (m *memFS) walk(p string, follow bool) (*node, string, error) {
	parts := strings.Split(strings.Trim(path.Clean("/"+p), "/"), "/")
	if len(parts) == 1 && parts[0] == "" {
		return m.root, "/", nil
	}
	cur, curPath, hops := m.root, "/", 0
	for i := 0; i < len(parts); i++ {
		name := parts[i]
		if name == "." {
			continue
		}
		if !cur.isDir() {
			return nil, "", errNotDir
		}
		if name == ".." {
			curPath = path.Dir(curPath)
			n, _, err := m.walk(curPath, true)
			if err != nil {
				return nil, "", err
			}
			cur = n
			continue
		}
		next, ok := cur.kids[name]
		if !ok {
			return nil, "", errNoEnt
		}
		last := i == len(parts)-1
		if next.isLink() && (!last || follow) {
			if hops++; hops > 40 {
				return nil, "", errLoop
			}
			target := next.link
			if !strings.HasPrefix(target, "/") {
				target = path.Join(curPath, target)
			}
			rest := append(strings.Split(strings.Trim(path.Clean(target), "/"), "/"), parts[i+1:]...)
			cur, curPath, parts, i = m.root, "/", rest, -1
			if len(rest) == 1 && rest[0] == "" {
				return m.root, "/", nil
			}
			continue
		}
		cur, curPath = next, path.Join(curPath, name)
	}
	return cur, curPath, nil
}

// parent resolves the folder that holds p (following links) and p's last name.
func (m *memFS) parent(p string) (*node, string, error) {
	p = path.Clean("/" + p)
	if p == "/" {
		return nil, "", errInval
	}
	dir, _, err := m.walk(path.Dir(p), true)
	if err != nil {
		return nil, "", err
	}
	if !dir.isDir() {
		return nil, "", errNotDir
	}
	return dir, path.Base(p), nil
}

func (m *memFS) name(id int) string {
	if n, ok := m.users[id]; ok {
		return n
	}
	return "UNKNOWN"
}

func (m *memFS) statLine(format string, n *node, name string) string {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		if format[i] != '%' || i+1 == len(format) {
			b.WriteByte(format[i])
			continue
		}
		i++
		switch format[i] {
		case 'f':
			b.WriteString(strconv.FormatUint(uint64(n.mode), 16))
		case 's':
			size := len(n.data)
			if n.isDir() {
				size = 4096
			} else if n.isLink() {
				size = len(n.link)
			}
			b.WriteString(strconv.Itoa(size))
		case 'Y':
			b.WriteString(strconv.FormatInt(n.mtime.Unix(), 10))
		case 'u':
			b.WriteString(strconv.Itoa(n.uid))
		case 'g':
			b.WriteString(strconv.Itoa(n.gid))
		case 'U':
			b.WriteString(m.name(n.uid))
		case 'G':
			b.WriteString(m.name(n.gid))
		case 'n':
			b.WriteString(name)
		default:
			b.WriteByte('%')
			b.WriteByte(format[i])
		}
	}
	return b.String()
}

// exec runs one of the supported commands, as BusyBox would.
func (m *memFS) exec(args []string, now time.Time) (stdout, stderr string, code int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out, errs strings.Builder
	fail := func(format string, a ...any) { fmt.Fprintf(&errs, format+"\n", a...); code = 1 }
	cmd, rest := args[0], args[1:]
	flags := map[string]string{}
	var paths []string
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "--":
			paths = append(paths, rest[i+1:]...)
			i = len(rest)
		case cmd == "find" && a == "-exec":
			flags["exec"] = strings.Join(rest[i+1:], "\x00")
			i = len(rest)
		case cmd == "find" && (a == "-mindepth" || a == "-maxdepth" || a == "-type" || a == "-name" || a == "-iname"), a == "-c":
			flags[a] = rest[i+1]
			i++
		case cmd == "find" && a == "-path":
			flags[a] += rest[i+1] + "\x00"
			i++
		case cmd == "find" && (a == "-prune" || a == "-o"):
			flags[a] = "1"
		case strings.HasPrefix(a, "-") && a != "-" && len(paths) == 0 && !(cmd == "chmod" && len(a) > 1 && a[1] >= '0' && a[1] <= '7'):
			flags[a] = "1"
		default:
			paths = append(paths, a)
		}
	}
	switch cmd {
	case "find":
		start := paths[0]
		dir, _, err := m.walk(start, true)
		if err != nil {
			fail("find: %s: %v", start, err)
			return "", errs.String(), 1
		}
		var names []string
		if flags["-mindepth"] != "1" && (flags["-type"] == "" || (flags["-type"] == "l" && dir.isLink())) {
			names = append(names, start)
		}
		if dir.isDir() && flags["-maxdepth"] == "" {
			// A whole-tree search: "-name P -prune -o -iname Q". Links are not followed.
			pruned := func(k, p string) bool {
				ok, _ := path.Match(flags["-name"], k)
				return flags["-prune"] != "" && (ok || strings.Contains("\x00"+flags["-path"], "\x00"+p+"\x00"))
			}
			var each func(n *node, p string)
			each = func(n *node, p string) {
				for _, k := range sortedKids(n) {
					kid := n.kids[k]
					if pruned(k, p+"/"+k) {
						continue
					}
					if ok, _ := path.Match(strings.ToLower(flags["-iname"]), strings.ToLower(k)); ok || flags["-iname"] == "" {
						names = append(names, p+"/"+k)
					}
					if kid.isDir() {
						each(kid, p+"/"+k)
					}
				}
			}
			each(dir, start)
		} else if dir.isDir() {
			for _, k := range sortedKids(dir) {
				if flags["-type"] == "l" && !dir.kids[k].isLink() {
					continue
				}
				names = append(names, start+"/"+k)
			}
		}
		if len(names) == 0 {
			return "", "", 0
		}
		x := strings.Split(flags["exec"], "\x00")
		if len(x) < 3 || x[len(x)-1] != "+" || x[len(x)-2] != "{}" {
			return "", "find: unsupported -exec\n", 1
		}
		sub := append(append([]string{}, x[:len(x)-2]...), "--")
		m.mu.Unlock()
		o, e, c := m.exec(append(sub, names...), now)
		m.mu.Lock()
		return o, e, c
	case "stat":
		if flags["-f"] != "" {
			return "2400000 4096 2600000\n", "", 0
		}
		for _, p := range paths {
			n, _, err := m.walk(p, flags["-L"] != "")
			if err != nil {
				fail("stat: can't stat '%s': %v", p, err)
				continue
			}
			out.WriteString(m.statLine(flags["-c"], n, p) + "\n")
		}
	case "readlink":
		n, real, err := m.walk(paths[0], flags["-f"] != "")
		switch {
		case err != nil:
			code = 1
		case flags["-f"] != "":
			out.WriteString(real + "\n")
		case n.isLink():
			out.WriteString(n.link + "\n")
		default:
			code = 1
		}
	case "ln":
		parent, base, err := m.parent(paths[1])
		switch {
		case err != nil:
			fail("ln: %s: %v", paths[1], err)
		case parent.kids[base] != nil:
			fail("ln: %s: %v", paths[1], errExist)
		default:
			parent.kids[base] = &node{mode: sIFLNK | 0o777, mtime: now, link: paths[0]}
		}
	case "mkdir":
		parent, base, err := m.parent(paths[0])
		switch {
		case err != nil:
			fail("mkdir: can't create directory '%s': %v", paths[0], err)
		case parent.kids[base] != nil:
			fail("mkdir: can't create directory '%s': %v", paths[0], errExist)
		default:
			parent.kids[base] = &node{mode: sIFDIR | 0o755, mtime: now, kids: map[string]*node{}}
		}
	case "mv":
		from, to := path.Clean(paths[0]), path.Clean(paths[1])
		fp, fb, err := m.parent(from)
		if err == nil && fp.kids[fb] == nil {
			err = errNoEnt
		}
		if err != nil {
			fail("mv: can't rename '%s': %v", from, err)
			break
		}
		if strings.HasPrefix(to+"/", from+"/") {
			fail("mv: can't rename '%s': %v", from, errInval)
			break
		}
		tp, tb, err := m.parent(to)
		if err != nil {
			fail("mv: can't rename '%s': %v", from, err)
			break
		}
		if t := tp.kids[tb]; t != nil && t.isDir() {
			tp, tb = t, fb
		}
		tp.kids[tb] = fp.kids[fb]
		delete(fp.kids, fb)
	case "rm":
		parent, base, err := m.parent(paths[0])
		if err == nil && parent.kids[base] != nil {
			delete(parent.kids, base)
		} else if flags["-f"] == "" && flags["-rf"] == "" {
			fail("rm: can't remove '%s': %v", paths[0], errNoEnt)
		}
	case "chmod", "chown":
		spec, target := paths[0], paths[1]
		n, _, err := m.walk(target, true)
		if err != nil {
			fail("%s: %s: %v", cmd, target, err)
			break
		}
		apply := func(n *node) {
			if cmd == "chmod" {
				n.mode = n.mode&sIFMT | chmodSpec(spec, n)
				return
			}
			u, g, hasG := strings.Cut(spec, ":")
			if u != "" {
				n.uid, _ = strconv.Atoi(u)
			}
			if hasG && g != "" {
				n.gid, _ = strconv.Atoi(g)
			}
		}
		var each func(n *node)
		each = func(n *node) {
			apply(n)
			if flags["-R"] != "" && n.isDir() {
				for _, k := range n.kids {
					if !k.isLink() {
						each(k)
					}
				}
			}
		}
		each(n)
	default:
		return "", "sh: " + cmd + ": not found\n", 127
	}
	return out.String(), errs.String(), code
}

func sortedKids(n *node) []string {
	kids := make([]string, 0, len(n.kids))
	for k := range n.kids {
		kids = append(kids, k)
	}
	sort.Strings(kids)
	return kids
}

func isFSCommand(cmd string) bool {
	switch cmd {
	case "find", "stat", "readlink", "ln", "mkdir", "mv", "rm", "chmod", "chown":
		return true
	}
	return false
}

// goMode is a node's mode as Go's fs.FileMode, which the archive stat header uses.
func goMode(n *node) uint32 {
	m := fs.FileMode(n.mode & 0o777)
	switch {
	case n.isDir():
		m |= fs.ModeDir
	case n.isLink():
		m |= fs.ModeSymlink
	}
	return uint32(m)
}

// archive serves /containers/{id}/archive.
func (m *memFS) archive(w http.ResponseWriter, r *http.Request, ctrName string, now time.Time) {
	p := r.URL.Query().Get("path")
	if r.Method == http.MethodPut {
		m.put(w, r, p, now)
		return
	}
	m.mu.Lock()
	n, _, err := m.walk(p, false)
	if err != nil {
		m.mu.Unlock()
		fail(w, 404, fmt.Sprintf("Could not find the file %s in container %s", p, ctrName))
		return
	}
	target := ""
	if n.isLink() {
		target = n.link
		if !strings.HasPrefix(target, "/") {
			target = path.Join(path.Dir(p), target)
		}
	}
	st, _ := json.Marshal(map[string]any{"name": path.Base(p), "size": len(n.data), "mode": goMode(n), "mtime": n.mtime.UTC(), "linkTarget": target})
	w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(st))
	if r.Method == http.MethodHead {
		m.mu.Unlock()
		w.WriteHeader(200)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.WriteHeader(200)
	tw := tar.NewWriter(w)
	var add func(n *node, name string)
	add = func(n *node, name string) {
		h := &tar.Header{Name: name, Mode: int64(n.mode & 0o7777), Uid: n.uid, Gid: n.gid, ModTime: n.mtime}
		switch {
		case n.isDir():
			h.Typeflag, h.Name = tar.TypeDir, name+"/"
		case n.isLink():
			h.Typeflag, h.Linkname = tar.TypeSymlink, n.link
		default:
			h.Typeflag, h.Size = tar.TypeReg, int64(len(n.data))
		}
		tw.WriteHeader(h)
		if h.Typeflag == tar.TypeReg {
			tw.Write(n.data)
		}
		if n.isDir() {
			kids := make([]string, 0, len(n.kids))
			for k := range n.kids {
				kids = append(kids, k)
			}
			sort.Strings(kids)
			for _, k := range kids {
				add(n.kids[k], name+"/"+k)
			}
		}
	}
	add(n, path.Base(p))
	m.mu.Unlock()
	tw.Close()
}

// mkdirs creates the missing folders of p (as root, 0755), like MkdirAll.
func (m *memFS) mkdirs(p string, now time.Time) {
	cur := "/"
	for _, part := range strings.Split(strings.Trim(p, "/"), "/") {
		if part == "" {
			continue
		}
		d, _, err := m.walk(cur, true)
		if err != nil || !d.isDir() {
			return
		}
		if d.kids[part] == nil {
			d.kids[part] = &node{mode: sIFDIR | 0o755, kids: map[string]*node{}, mtime: now}
		}
		cur = path.Join(cur, part)
	}
}

func (m *memFS) put(w http.ResponseWriter, r *http.Request, dir string, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, _, err := m.walk(dir, true)
	if err != nil || !d.isDir() {
		fail(w, 404, "Could not find the file "+dir+" in container")
		return
	}
	tr := tar.NewReader(r.Body)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		name := path.Clean("/" + h.Name)
		m.mkdirs(path.Dir(path.Join(dir, name)), now) // Docker makes missing parents
		parent, base, err := m.parent(path.Join(dir, name))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		old := parent.kids[base]
		n := &node{mode: uint32(h.Mode) & 0o7777, uid: h.Uid, gid: h.Gid, mtime: h.ModTime}
		switch h.Typeflag {
		case tar.TypeDir:
			if old != nil && old.isDir() {
				continue
			}
			n.mode |= sIFDIR
			n.kids = map[string]*node{}
		case tar.TypeLink:
			t, _, err := m.walk(path.Join(dir, path.Clean("/"+h.Linkname)), false)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			n = t // the same node: a hard link
		case tar.TypeSymlink:
			// Like Docker: a relative link may not climb above the folder unpacked into.
			if t := path.Join(path.Dir(path.Join(dir, name)), h.Linkname); !path.IsAbs(h.Linkname) && dir != "/" && t != dir && !strings.HasPrefix(t, strings.TrimSuffix(dir, "/")+"/") {
				fail(w, 400, fmt.Sprintf("invalid symlink %q -> %q", path.Join(dir, name), h.Linkname))
				return
			}
			n.mode, n.link = sIFLNK|0o777, h.Linkname
		default:
			if old != nil && old.isDir() {
				fail(w, 400, "cannot overwrite directory \""+path.Join(dir, name)+"\" with non-directory")
				return
			}
			n.mode |= sIFREG
			n.data, _ = io.ReadAll(tr)
		}
		parent.kids[base] = n
	}
	w.WriteHeader(200)
}

// chmodSpec is the mode chmod gives n: octal, or symbolic clauses like
// "a-rw,u+rw,g+X,o-x", applied in order. X is Run for folders and for files
// that have Run for someone at that point, as GNU and BusyBox chmod do with + and -.
func chmodSpec(spec string, n *node) uint32 {
	if v, err := strconv.ParseUint(spec, 8, 32); err == nil {
		return uint32(v)
	}
	m := n.mode &^ sIFMT
	for _, part := range strings.Split(spec, ",") {
		i := strings.IndexAny(part, "+-=")
		if i < 0 {
			continue
		}
		who, op, perms := part[:i], part[i], part[i+1:]
		if who == "" || who == "a" {
			who = "ugo"
		}
		var v uint32
		for _, b := range perms {
			switch b {
			case 'r':
				v |= 4
			case 'w':
				v |= 2
			case 'x':
				v |= 1
			case 'X':
				if n.isDir() || m&0o111 != 0 {
					v |= 1
				}
			}
		}
		for _, w := range who {
			shift := map[rune]uint{'u': 6, 'g': 3, 'o': 0}[w]
			switch op {
			case '+':
				m |= v << shift
			case '-':
				m &^= v << shift
			case '=':
				m = m&^(7<<shift) | v<<shift
			}
		}
	}
	return m
}
