//go:build !unix

package files

import "io/fs"

func ownerOf(fs.FileInfo) (uid, gid int)          { return -1, -1 }
func statfs(string) (free, total uint64, ok bool) { return 0, 0, false }
