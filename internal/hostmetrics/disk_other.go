//go:build !linux

package hostmetrics

import "errors"

func statfs(string) (uint64, uint64, error) {
	return 0, 0, errors.New("disk free is only read on Linux")
}
