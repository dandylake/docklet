// Package cli runs the bundled Docker command-line tools (`docker` and its Compose
// plugin) for the Run dialog and redeploys.
//
// Arguments are always a list and nothing goes through a shell. The child gets a
// small, fixed environment: the agent's DOCKER_HOST and a DOCKER_CONFIG of Docklet's
// own, and none of Docklet's settings, so a Compose file can't interpolate
// ${DOCKLET_SECRET}. Output is read line by line, stdout and stderr apart. Cancelling
// kills the whole process group, so `docker compose` (a child of `docker`) goes too.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Streams a Line can come from.
const (
	Stdout = "out"
	Stderr = "err"
)

// MaxLine is the longest line passed on; the rest of a longer one is dropped.
const MaxLine = 16 << 10

// Line is one line of output, without its line ending.
type Line struct {
	Stream string `json:"s"` // Stdout or Stderr
	Text   string `json:"t"`
}

// ErrNoCLI means the docker binary isn't installed where it's looked for.
var ErrNoCLI = errors.New("the docker command-line tool isn't installed here")

// Runner runs docker against one engine.
type Runner struct {
	// Docker is the docker binary: a path, or a name looked up in PATH. Default "docker".
	Docker string
	// DockerHost is the engine, as DOCKER_HOST.
	DockerHost string
	// ConfigDir is DOCKER_CONFIG: the CLI's own settings and plugins, created on first
	// use. It keeps the CLI from reading or writing anything else.
	ConfigDir string
}

// passEnv are the variables of Docklet's own environment the CLI still gets.
var passEnv = []string{"PATH", "HOME", "TMPDIR", "TZ", "LANG", "LC_ALL"}

// env is the child's whole environment.
func (r *Runner) env() []string {
	var out []string
	for _, k := range passEnv {
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	return append(out,
		"DOCKER_HOST="+r.DockerHost,
		"DOCKER_CONFIG="+r.ConfigDir,
		"DOCKER_CLI_HINTS=false",    // no "What's next:" adverts after a run
		"COMPOSE_ANSI=never",        // no colour codes in Compose's output
		"COMPOSE_STATUS_STDOUT=1",   // Compose's progress on stdout, its errors on stderr
		"DOCKER_SCAN_SUGGEST=false", // older CLIs' scan hint
	)
}

// Path is the docker binary Run would use.
func (r *Runner) Path() (string, error) {
	name := r.Docker
	if name == "" {
		name = "docker"
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", ErrNoCLI
	}
	return p, nil
}

// Run runs docker with args in dir (Docklet's working folder when empty), calling
// onLine for each line of output. Calls to onLine don't overlap; lines of one stream
// come in order. It returns the exit code once the process has ended and its output
// is read. The error is set only when docker couldn't start, or when ctx ended first:
// then the process group was killed and the error is ctx's.
func (r *Runner) Run(ctx context.Context, dir string, args []string, onLine func(Line)) (int, error) {
	path, err := r.Path()
	if err != nil {
		return -1, err
	}
	if r.ConfigDir != "" {
		if err := os.MkdirAll(r.ConfigDir, 0o700); err != nil {
			return -1, fmt.Errorf("docker config folder: %w", err)
		}
	}
	if onLine == nil {
		onLine = func(Line) {}
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Env = r.env()
	cmd.Stdin = nil // reads from /dev/null: nothing waits for input
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// The negative pid is the process group: docker and the plugins it started.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	// A grandchild that outlived the kill could hold the pipes open; stop waiting then.
	cmd.WaitDelay = 5 * time.Second

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return -1, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return -1, err
	}
	if err := cmd.Start(); err != nil {
		return -1, fmt.Errorf("start docker: %w", err)
	}

	var mu sync.Mutex
	emit := func(l Line) {
		mu.Lock()
		defer mu.Unlock()
		onLine(l)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); readLines(stdout, Stdout, emit) }()
	go func() { defer wg.Done(); readLines(stderr, Stderr, emit) }()
	wg.Wait() // before Wait, which closes the pipes
	err = cmd.Wait()

	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	case errors.Is(err, exec.ErrWaitDelay):
		return cmd.ProcessState.ExitCode(), nil
	default:
		return -1, err
	}
}

// readLines splits r into lines. A carriage return inside a line (a progress bar
// redrawn in place) keeps only what follows it. Lines over MaxLine are cut.
func readLines(r io.Reader, stream string, emit func(Line)) {
	br := bufio.NewReaderSize(r, 4096)
	var buf []byte
	long := false
	flush := func() {
		s := strings.TrimRight(string(buf), "\r")
		if i := strings.LastIndexByte(s, '\r'); i >= 0 {
			s = s[i+1:]
		}
		emit(Line{Stream: stream, Text: s})
		buf, long = buf[:0], false
	}
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			body := chunk
			end := body[len(body)-1] == '\n'
			if end {
				body = body[:len(body)-1]
			}
			if room := MaxLine - len(buf); len(body) > room {
				body, long = body[:max(room, 0)], true
			}
			buf = append(buf, body...)
			if end {
				flush()
			}
		}
		switch {
		case err == nil, errors.Is(err, bufio.ErrBufferFull):
			continue
		default: // EOF or a closed pipe: pass on the unfinished last line
			if len(buf) > 0 || long {
				flush()
			}
			return
		}
	}
}
