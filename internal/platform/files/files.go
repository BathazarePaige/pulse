// Package files keeps what's too big for a database row or a workflow's
// history: a customer's copy of their data, for now. On a laptop it's a
// folder. In production an object store stands here, behind the same four
// methods, and hands out its own signed links.
package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A Store keeps named files. A name is a relative path with slashes.
type Store interface {
	// Write keeps everything r gives under name: all of it, or nothing.
	Write(ctx context.Context, name string, r io.Reader) (int64, error)
	// Open reads a file back, and says how big it is.
	Open(ctx context.Context, name string) (io.ReadCloser, int64, error)
	// Delete removes a file, or everything under a name that ends in a slash.
	Delete(ctx context.Context, name string) error
	// List is every file whose name starts with prefix.
	List(ctx context.Context, prefix string) ([]string, error)
}

// ErrName is a name that would reach outside the store.
var ErrName = errors.New("files: a name is a relative path, with no dot-dot in it")

// Local is a Store in a folder on this disk.
type Local struct {
	root string
}

// NewLocal returns a store that keeps its files under root.
func NewLocal(root string) (*Local, error) {
	return &Local{root: root}, os.MkdirAll(root, 0o700)
}

// Write writes under a temporary name first, then renames it into place. A
// rename in one folder is atomic, so nobody ever reads half a file.
func (l *Local) Write(_ context.Context, name string, r io.Reader) (int64, error) {
	path, err := l.path(name)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".writing-*")
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(tmp, r)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return 0, err
	}
	return n, nil
}

// Open opens a file for reading.
func (l *Local) Open(_ context.Context, name string) (io.ReadCloser, int64, error) {
	path, err := l.path(name)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, info.Size(), nil
}

// Delete removes a file, or a whole folder for a name ending in a slash.
func (l *Local) Delete(_ context.Context, name string) error {
	path, err := l.path(strings.TrimSuffix(name, "/"))
	if err != nil {
		return err
	}
	if strings.HasSuffix(name, "/") {
		return os.RemoveAll(path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// List walks the folder, and leaves out files still being written.
func (l *Local) List(_ context.Context, prefix string) ([]string, error) {
	var names []string
	err := filepath.WalkDir(l.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".writing-") {
			return err
		}
		rel, err := filepath.Rel(l.root, path)
		if name := filepath.ToSlash(rel); err == nil && strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
		return err
	})
	return names, err
}

// path is where a name lives on disk, or ErrName.
func (l *Local) path(name string) (string, error) {
	if !filepath.IsLocal(filepath.FromSlash(name)) {
		return "", ErrName
	}
	return filepath.Join(l.root, filepath.FromSlash(name)), nil
}
