//go:build !windows

package main

import (
	"errors"
	"github.com/neovim/go-client/nvim"
	"syscall"
)

func dialEditor(addr string) (*nvim.Nvim, error) { return nvim.Dial(addr) }

func crossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }

func longDirectoryPath(path string) string { return path }
