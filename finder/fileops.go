package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Stage copies beside the destination so a failed copy never publishes a partial entry.
func pasteEntry(source, dest string, cut bool) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return err
	}
	if info.IsDir() {
		for dir := parent; ; dir = filepath.Dir(dir) {
			candidate, err := os.Stat(dir)
			if err != nil {
				return err
			}
			if os.SameFile(info, candidate) {
				return errors.New("cannot paste a directory inside itself")
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	if cut {
		err := renameEntry(source, dest)
		if err == nil || !crossDevice(err) {
			return err
		}
	}
	stage, err := os.MkdirTemp(parent, ".finder-paste-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	staged := filepath.Join(stage, "entry")
	if err := copyEntry(source, staged, info); err != nil {
		return err
	}
	if err := renameEntry(staged, dest); err != nil {
		return err
	}
	if cut {
		if err := os.RemoveAll(source); err != nil {
			return errors.Join(errors.New("destination copied but source cleanup failed"), err)
		}
	}
	return nil
}

func copyEntry(source, dest string, info fs.FileInfo) error {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(source)
		if err != nil {
			return err
		}
		return os.Symlink(target, dest)
	case info.IsDir():
		if err := os.Mkdir(dest, 0700); err != nil {
			return err
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			child, err := entry.Info()
			if err != nil {
				return err
			}
			if err := copyEntry(filepath.Join(source, entry.Name()), filepath.Join(dest, entry.Name()), child); err != nil {
				return err
			}
		}
	case info.Mode().IsRegular():
		if err := copyRegular(source, dest); err != nil {
			return err
		}
	default:
		return errors.New("unsupported filesystem entry: " + source)
	}
	if err := os.Chtimes(dest, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	return os.Chmod(dest, info.Mode().Perm())
}

func copyRegular(source, dest string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return errors.Join(err, output.Close())
}
