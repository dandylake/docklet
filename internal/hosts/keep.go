package hosts

import "net/http"

// keptAnswer is a list read's last good answer.
type keptAnswer struct{}

// keep passes res through.
func (r *Remote) keep(req *http.Request, res *http.Response) *http.Response { return res }

// kept is the last good answer to req while the host is offline; nil if none.
func (r *Remote) kept(req *http.Request) *http.Response { return nil }
