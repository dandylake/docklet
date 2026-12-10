package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
)

// ErrProtected is what a protected location returns for every change.
var ErrProtected = errors.New("protected")

// Protected wraps a location so it can be read but nothing in it changed.
func Protected(l Location) Location { return protected{l} }

type protected struct{ Location }

// IsProtected says whether l was wrapped by Protected, so a long job can be refused
// before it starts rather than at its first change.
func IsProtected(l Location) bool {
	_, ok := l.(protected)
	return ok
}

func (protected) Write(context.Context, string, io.Reader, WriteOptions) (Entry, error) {
	return Entry{}, ErrProtected
}
func (protected) Mkdir(context.Context, string) error          { return ErrProtected }
func (protected) Rename(context.Context, string, string) error { return ErrProtected }
func (protected) Remove(context.Context, string) error         { return ErrProtected }
func (protected) Chmod(context.Context, string, fs.FileMode, bool) error {
	return ErrProtected
}
func (protected) Chown(context.Context, string, int, int, bool) error { return ErrProtected }
func (protected) TarIn(context.Context, string, io.Reader, TarInOptions) (TarInResult, error) {
	return TarInResult{}, ErrProtected
}
