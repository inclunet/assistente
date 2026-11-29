package pluginpackage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// Materialize creates a private working copy of the captured revision. The caller
// owns its lifetime and must remove the returned directory after the process exits.
// executable is an optional package entry that must be directly launchable on Unix.
func (s *LocalSnapshot) Materialize(ctx context.Context, cacheName, executable string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsLocal(cacheName) || filepath.Base(cacheName) != cacheName || cacheName == "." {
		return "", os.ErrInvalid
	}
	parent := filepath.Join(cache, "assistente", cacheName)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, "revision-")
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err == nil {
		err = errors.Join(s.writeRevision(ctx, root, executable), root.Close())
	}
	if err != nil {
		return "", errors.Join(err, os.RemoveAll(dir))
	}
	return dir, nil
}

func (s *LocalSnapshot) writeRevision(ctx context.Context, root *os.Root, executable string) error {
	if executable != "" {
		if _, ok := s.Files[executable]; !ok {
			return os.ErrNotExist
		}
	}
	for name, data := range s.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		local, err := filepath.Localize(name)
		if err != nil {
			return err
		}
		if err := root.MkdirAll(filepath.Dir(local), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if name == executable {
			mode = 0700
		}
		f, err := root.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		_, writeErr := f.Write(data)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return err
		}
	}
	return ctx.Err()
}
