//go:build !windows && !linux && !darwin

package main

import (
	"errors"
	"io/fs"
	"os"
)

func renameEntry(old, new string) error {
	if _, err := os.Lstat(new); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			return fs.ErrExist
		}
		return err
	}
	return os.Rename(old, new)
}
