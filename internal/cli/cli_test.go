package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The test binary doubles as the stand-in docker: run through a symlink named
// "docker", it acts out the command in its arguments instead of running tests. The
// CLI's environment is scrubbed, so the name is the only signal that reaches it.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "docker" {
		// Not os.Exit: under -race that waits a second for the detector's report.
		syscall.Exit(fake(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fake(args []string) int {
	if len(args) == 0 {
		return 2
	}
	switch args[0] {
	case "args":
		for _, a := range args[1:] {
			fmt.Printf("%q\n", a)
		}
	case "env":
		env := os.Environ()
		slices.Sort(env)
		for _, e := range env {
			fmt.Println(e)
		}
	case "pwd":
		wd, _ := os.Getwd()
		fmt.Println(wd)
	case "lines":
		for i := range 50 {
			fmt.Fprintf(os.Stdout, "out-%d\n", i)
			fmt.Fprintf(os.Stderr, "err-%d\n", i)
		}
	case "exit":
		n, _ := strconv.Atoi(args[1])
		fmt.Println("bye")
		return n
	case "hang": // starts a child that hangs too, says its pid, then waits forever
		child := exec.Command(os.Args[0], "sleep")
		if err := child.Start(); err != nil {
			return 3
		}
		fmt.Println(child.Process.Pid)
		select {}
	case "sleep":
		time.Sleep(time.Minute)
	case "long":
		fmt.Println(strings.Repeat("x", MaxLine+5000))
		fmt.Println("after")
	case "cr":
		fmt.Print("10%\r50%\r100%\r\nnext\n")
	case "nonl":
		fmt.Print("first\npartial")
	case "stdin":
		b := make([]byte, 1)
		n, err := os.Stdin.Read(b)
		fmt.Println(n, err)
	}
	return 0
}

// runner returns a Runner whose docker is the test binary under the name "docker".
func runner(t *testing.T) *Runner {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "docker")
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	return &Runner{Docker: link, DockerHost: "unix:///run/test.sock", ConfigDir: filepath.Join(dir, "config")}
}

// collect runs args and returns the output lines as "out:text" / "err:text".
func collect(t *testing.T, r *Runner, args ...string) ([]string, int) {
	t.Helper()
	var lines []string
	code, err := r.Run(context.Background(), "", args, func(l Line) { lines = append(lines, l.Stream+":"+l.Text) })
	if err != nil {
		t.Fatalf("run %v: %v", args, err)
	}
	return lines, code
}

func TestArgsPassedAsGiven(t *testing.T) {
	r := runner(t)
	args := []string{"args", "run", "-e", "A=b c", "--name=x", `$(rm -rf /)`, "a;b", "'q'", "", "ü"}
	lines, code := collect(t, r, args...)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var want []string
	for _, a := range args[1:] {
		want = append(want, "out:"+strconv.Quote(a))
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("got\n%q\nwant\n%q", lines, want)
	}
}

func TestEnvironment(t *testing.T) {
	t.Setenv("DOCKLET_SECRET", "do-not-pass-this-on")
	t.Setenv("DOCKLET_PASSWORD", "nor-this")
	t.Setenv("DOCKER_CONTEXT", "elsewhere")
	t.Setenv("TZ", "Europe/Warsaw")
	r := runner(t)
	lines, _ := collect(t, r, "env")
	env := map[string]string{}
	for _, l := range lines {
		k, v, _ := strings.Cut(strings.TrimPrefix(l, "out:"), "=")
		env[k] = v
	}
	for k, want := range map[string]string{
		"DOCKER_HOST":      "unix:///run/test.sock",
		"DOCKER_CONFIG":    r.ConfigDir,
		"DOCKER_CLI_HINTS": "false",
		"COMPOSE_ANSI":     "never",
		"TZ":               "Europe/Warsaw",
		"PATH":             os.Getenv("PATH"),
	} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
	for k := range env {
		if strings.HasPrefix(k, "DOCKLET_") || k == "DOCKER_CONTEXT" {
			t.Errorf("%s reached the CLI", k)
		}
	}
	if fi, err := os.Stat(r.ConfigDir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Errorf("config folder: %v %v", fi, err)
	}
}

func TestWorkingFolder(t *testing.T) {
	r := runner(t)
	dir := t.TempDir()
	var got string
	if _, err := r.Run(context.Background(), dir, []string{"pwd"}, func(l Line) { got = l.Text }); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(dir)
	if got != want && got != dir {
		t.Fatalf("ran in %q, want %q", got, dir)
	}
}

func TestLinesInOrderPerStream(t *testing.T) {
	lines, _ := collect(t, runner(t), "lines")
	var out, errs []string
	for _, l := range lines {
		s, text, _ := strings.Cut(l, ":")
		if s == Stdout {
			out = append(out, text)
		} else {
			errs = append(errs, text)
		}
	}
	if len(out) != 50 || len(errs) != 50 {
		t.Fatalf("%d out and %d err lines", len(out), len(errs))
	}
	for i := range 50 {
		if out[i] != fmt.Sprintf("out-%d", i) || errs[i] != fmt.Sprintf("err-%d", i) {
			t.Fatalf("line %d: %q, %q", i, out[i], errs[i])
		}
	}
}

func TestExitCodes(t *testing.T) {
	r := runner(t)
	for _, n := range []int{0, 1, 125, 255} {
		lines, code := collect(t, r, "exit", strconv.Itoa(n))
		if code != n || !slices.Equal(lines, []string{"out:bye"}) {
			t.Errorf("exit %d: got code %d, lines %q", n, code, lines)
		}
	}
}

func TestLineShapes(t *testing.T) {
	r := runner(t)
	lines, _ := collect(t, r, "long")
	if len(lines) != 2 || len(lines[0]) != len("out:")+MaxLine || lines[1] != "out:after" {
		t.Errorf("long line: %d lines, first %d long, then %q", len(lines), len(lines[0]), lines[len(lines)-1])
	}
	lines, _ = collect(t, r, "cr")
	if !slices.Equal(lines, []string{"out:100%", "out:next"}) {
		t.Errorf("carriage returns: %q", lines)
	}
	lines, _ = collect(t, r, "nonl")
	if !slices.Equal(lines, []string{"out:first", "out:partial"}) {
		t.Errorf("no final newline: %q", lines)
	}
	lines, _ = collect(t, r, "stdin")
	if !slices.Equal(lines, []string{"out:0 EOF"}) {
		t.Errorf("stdin: %q", lines)
	}
}

func TestCancelKillsTheProcessGroup(t *testing.T) {
	r := runner(t)
	ctx, cancel := context.WithCancel(context.Background())
	pid := make(chan int, 1)
	var once sync.Once
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := r.Run(ctx, "", []string{"hang"}, func(l Line) {
			if n, err := strconv.Atoi(l.Text); err == nil {
				once.Do(func() { pid <- n })
			}
		})
		done <- err
	}()
	var child int
	select {
	case child = <-pid:
	case <-time.After(10 * time.Second):
		t.Fatal("the stand-in never started its child")
	}
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run didn't return after cancel")
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("Run took %v to return: the pipes were held open", time.Since(start))
	}
	// The grandchild was in the same group, so it's gone too (or a zombie, about to be).
	deadline := time.Now().Add(3 * time.Second)
	for alive(child) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d still running after cancel", child)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func alive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	// The state follows the command name in parentheses: "123 (docker) Z ...".
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	return i < 0 || i+2 >= len(s) || s[i+2] != 'Z'
}

func TestMissingCLI(t *testing.T) {
	r := &Runner{Docker: filepath.Join(t.TempDir(), "docker")}
	if _, err := r.Run(context.Background(), "", []string{"version"}, nil); err != ErrNoCLI {
		t.Fatalf("err = %v, want ErrNoCLI", err)
	}
}

func TestRealDockerCompose(t *testing.T) {
	if os.Getenv("DOCKLET_TEST_DOCKER") == "" {
		t.Skip("set DOCKLET_TEST_DOCKER=1 to run against the local docker CLI")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	r := &Runner{DockerHost: host, ConfigDir: filepath.Join(t.TempDir(), "docker")}
	lines, code := collect(t, r, "compose", "version", "--short")
	if code != 0 || len(lines) == 0 {
		t.Fatalf("docker compose version: %d %q", code, lines)
	}
}
