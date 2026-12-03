package main

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Microsoft/go-winio"
	"github.com/neovim/go-client/nvim"
	"golang.org/x/sys/windows"
)

func dialEditor(addr string) (*nvim.Nvim, error) {
	if strings.HasPrefix(addr, `\\.\pipe\`) || strings.HasPrefix(addr, "//./pipe/") {
		addr = strings.ReplaceAll(addr, "/", `\`)
		return nvim.Dial(addr, nvim.DialNetDial(func(ctx context.Context, _, address string) (net.Conn, error) {
			return winio.DialPipeContext(ctx, address)
		}))
	}
	return nvim.Dial(addr)
}

func renameEntry(old, new string) error {
	from, err := windows.UTF16PtrFromString(old)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(new)
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}

func crossDevice(err error) bool { return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) }

// Expand DOS short names so paths sent to Neovim match its buffer names.
func longDirectoryPath(path string) string {
	input, err := windows.UTF16PtrFromString(filepath.Clean(path))
	if err != nil {
		return path
	}
	size, err := syscall.GetLongPathName(input, nil, 0)
	if err != nil || size == 0 {
		return path
	}
	buffer := make([]uint16, size)
	written, err := syscall.GetLongPathName(input, &buffer[0], size)
	if err != nil || written >= size {
		return path
	}
	return windows.UTF16ToString(buffer)
}
