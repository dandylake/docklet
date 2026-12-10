package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// selfAgent is a files and run agent that takes the fake postgres for Docklet's own
// container: Compose project cloud, its state folder the pg_data volume.
func selfAgent(t *testing.T) *Agent {
	t.Helper()
	a, _ := filesAgent(t)
	a.EnableRun(RunConfig{CLI: &stubCLI{}, Self: "postgres", TempDir: t.TempDir()})
	a.SetSelf(Self{Ref: "postgres", StateDir: "/var/lib/postgresql/data"})
	return a
}

func code(t *testing.T, a *Agent, method, target, body string) (int, string) {
	t.Helper()
	w, m := req(t, a, method, target, body)
	c, _ := m["code"].(string)
	return w.Code, c
}

func TestSelfDockerCalls(t *testing.T) {
	a := selfAgent(t)
	ins, _ := a.dc.Inspect(context.Background(), "postgres")
	refused := []struct{ method, path, body string }{
		{"POST", "/docker/containers/postgres/stop", ""},
		{"POST", "/docker/v1.45/containers/postgres/kill", ""},
		{"POST", "/docker/containers/" + ins.ID[:12] + "/pause", ""}, // by the ID's start
		{"POST", "/docker/containers/" + ins.ID + "/stop", ""},
		{"DELETE", "/docker/containers/postgres?force=1", ""},
		{"POST", "/docker/containers/postgres/rename?name=x", ""},
		{"POST", "/docker/containers/postgres/update", `{"Memory":1}`},
		{"POST", "/docker/containers/postgres/exec", `{"Cmd":["kill","1"]}`},
		{"PUT", "/docker/containers/postgres/archive?path=/", ""},
		{"POST", "/docker/networks/cloud_default/disconnect", `{"Container":"postgres"}`},
		{"POST", "/containers/postgres/exec", `{"cmd":"kill 1"}`}, // the console
	}
	for _, c := range refused {
		if got, why := code(t, a, c.method, c.path, c.body); got != 403 || why != "docklet_self" {
			t.Errorf("%s %s: %d %s, want it refused", c.method, c.path, got, why)
		}
	}
	// Docker brings it back from a restart; other containers are untouched.
	for _, p := range []string{"/docker/containers/postgres/restart", "/docker/containers/redis/stop", "/docker/networks/cloud_default/disconnect"} {
		body := ""
		if strings.HasSuffix(p, "disconnect") {
			body = `{"Container":"redis"}`
		}
		if _, why := code(t, a, "POST", p, body); why == "docklet_self" {
			t.Errorf("%s was refused", p)
		}
	}
	w := call(t, a, "GET", "/status", "")
	var st Status
	if json.Unmarshal(w.Body.Bytes(), &st); st.Self != ins.ID {
		t.Errorf("status self %q, want %q", st.Self, ins.ID)
	}
}

func TestSelfNotSet(t *testing.T) {
	a, _ := filesAgent(t)
	if _, why := code(t, a, "POST", "/docker/containers/postgres/stop", ""); why == "docklet_self" {
		t.Error("nothing is guarded outside a container")
	}
}

func TestSelfFiles(t *testing.T) {
	a := selfAgent(t)
	// Read, yes: its files and its state volume.
	for _, l := range []string{"/fs/list?t=ctr:postgres&path=/var/lib/postgresql/data", "/fs/list?t=vol:pg_data&path=/"} {
		if got, _ := code(t, a, "GET", l, ""); got != 200 {
			t.Fatalf("%s: %d", l, got)
		}
	}
	// Change, no.
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/fs/newfile?t=ctr:postgres&path=/tmp/x", ""},
		{"POST", "/fs/newfile?t=vol:pg_data&path=/x", ""},
		{"POST", "/fs/delete", `{"t":"vol:pg_data","dir":"/","names":["PG_VERSION"]}`},
		{"POST", "/fs/move", `{"t":"vol:pg_data","dir":"/","names":["PG_VERSION"],"to":{"t":"host:files","dir":"/"}}`},
		{"POST", "/fs/copy", `{"t":"host:files","dir":"/","names":["big.log"],"to":{"t":"vol:pg_data","dir":"/"}}`},
		{"POST", "/fs/upload", `{"t":"vol:pg_data","dir":"/","name":"x","size":3}`},
		{"POST", "/fs/compress", `{"t":"vol:pg_data","dir":"/","names":["PG_VERSION"],"name":"x.zip","format":"zip"}`},
		{"POST", "/fs/extract", `{"t":"host:files","dir":"/","names":["a.zip"],"to":{"t":"vol:pg_data","dir":"/"}}`},
	} {
		if got, why := code(t, a, c.method, c.path, c.body); got != 403 || why != "docklet_self" {
			t.Errorf("%s %s: %d %s, want it refused", c.method, c.path, got, why)
		}
	}
	// Saving an edit, with the version it was opened at.
	_, rd := req(t, a, "GET", "/fs/read?t=vol:pg_data&path=/PG_VERSION", "")
	version, _ := rd["version"].(string)
	if version == "" {
		t.Fatalf("read: %v", rd)
	}
	if w, m := req(t, a, "PUT", "/fs/write?t=vol:pg_data&path=/PG_VERSION", `{"text":"17"}`, "If-Match", `"`+version+`"`); w.Code != 403 || m["code"] != "docklet_self" {
		t.Errorf("write: %d %v", w.Code, m)
	}
	// A copy out of it is fine.
	if got, why := code(t, a, "POST", "/fs/copy", `{"t":"vol:pg_data","dir":"/","names":["PG_VERSION"],"to":{"t":"host:files","dir":"/"}}`); why == "docklet_self" {
		t.Errorf("copy out: %d %s", got, why)
	}
	// Another volume is writable.
	if got, why := code(t, a, "POST", "/fs/newfile?t=ctr:redis&path=/tmp/x", ""); why == "docklet_self" {
		t.Errorf("another container: %d %s", got, why)
	}
}

func TestSelfUpdatesAndDeploys(t *testing.T) {
	a := selfAgent(t)
	for _, c := range []struct{ path, body string }{
		{"/updates/apply", `{"container":"postgres","to":"postgres:17"}`},
		{"/updates/rollback", `{"container":"postgres","from":"postgres:16"}`},
		{"/updates/unpin", `{"container":"postgres"}`},
		{"/stacks/cloud/up", ""},
		{"/run/exec", `{"mode":"compose","project":"cloud","yaml":"services: {}\n","replace":true}`},
	} {
		if got, why := code(t, a, "POST", c.path, c.body); got != 403 || why != "docklet_self" {
			t.Errorf("%s: %d %s, want it refused", c.path, got, why)
		}
	}
}

func TestSelfNotChecked(t *testing.T) {
	a, _ := updatesAgent(t)
	a.SetSelf(Self{Ref: "postgres"})
	res, err := a.CheckUpdates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range res.Updates {
		if u.Container == "postgres" {
			t.Fatal("Docklet's own container is offered an update")
		}
	}
	found := false
	for _, n := range res.NotChecked {
		found = found || n.Container == "postgres" && n.Reason == "docklet"
	}
	if !found {
		t.Errorf("not checked: %+v", res.NotChecked)
	}
}

func TestOwnContainerMount(t *testing.T) {
	line := "1234 1200 8:1 /var/lib/docker/containers/" + strings.Repeat("ab", 32) + "/hostname /etc/hostname rw,relatime - ext4 /dev/sda1 rw\n"
	if m := containerMount.FindStringSubmatch(line); m == nil || m[1] != strings.Repeat("ab", 32) {
		t.Errorf("mountinfo: %v", m)
	}
}
