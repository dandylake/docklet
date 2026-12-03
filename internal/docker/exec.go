package docker

import (
	"context"
	"net/http"
	"net/url"
)

// ExecConfig is a one-shot command to run in a container.
type ExecConfig struct {
	Cmd        []string
	User       string
	WorkingDir string
}

// Exec runs cmd in container id, streaming output frames to fn, and returns the exit
// code. Stdin is not attached and no TTY is allocated, so output stays demultiplexed.
func (c *Client) Exec(ctx context.Context, id string, cfg ExecConfig, fn func(Frame) error) (int, error) {
	var created struct {
		ID string `json:"Id"`
	}
	err := c.JSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/exec", nil, map[string]any{
		"AttachStdout": true,
		"AttachStderr": true,
		"AttachStdin":  false,
		"Tty":          false,
		"Cmd":          cfg.Cmd,
		"User":         cfg.User,
		"WorkingDir":   cfg.WorkingDir,
	}, &created)
	if err != nil {
		return -1, err
	}
	res, err := c.Do(ctx, http.MethodPost, "/exec/"+created.ID+"/start", nil,
		jsonBody(map[string]any{"Detach": false, "Tty": false}), "application/json")
	if err != nil {
		return -1, err
	}
	go func() { <-ctx.Done(); res.Body.Close() }()
	derr := Demux(res.Body, false, fn)
	res.Body.Close()
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	if derr != nil {
		return -1, derr
	}
	// The exec has finished once its output closes; read the exit code.
	var ins struct {
		Running  bool `json:"Running"`
		ExitCode int  `json:"ExitCode"`
	}
	if err := c.JSON(context.WithoutCancel(ctx), http.MethodGet, "/exec/"+created.ID+"/json", nil, nil, &ins); err != nil {
		return -1, err
	}
	return ins.ExitCode, nil
}
