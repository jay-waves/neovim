package main

import (
	"context"
	"fmt"
	"os"

	"github.com/gdamore/tcell/v2"
	"github.com/neovim/go-client/nvim"
)

type editor struct {
	client  *nvim.Nvim
	session string
}

func (e editor) call(method string, result any, args ...any) error {
	return e.client.ExecLua("return require('finder_tui').rpc(...)", result,
		append([]any{e.session, method}, args...)...)
}

type options struct {
	Cwd    string `msgpack:"cwd"`
	Dir    string `msgpack:"dir"`
	Reveal string `msgpack:"reveal"`
	Query  string `msgpack:"query"`
}

type view interface {
	draw(tcell.Screen)
	event(tcell.Event) (bool, error)
	report(error)
}

func run() error {
	if len(os.Args) != 3 {
		return fmt.Errorf("usage: finder browse|files|grep SESSION")
	}
	mode := os.Args[1]
	addr := os.Getenv("NVIM")
	if addr == "" {
		return fmt.Errorf("missing Neovim address")
	}
	client, err := dialEditor(addr)
	if err != nil {
		return err
	}
	defer client.Close()
	e := editor{client, os.Args[2]}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var opts options
	if err := e.call("attach", &opts); err != nil {
		return err
	}

	var v view
	var picker *pickerView
	if mode == "browse" {
		browser, err := newBrowser(e, opts)
		if err != nil {
			return err
		}
		v = browser
	} else if mode == "files" || mode == "grep" {
		picker = newPicker(e, opts.Query, mode)
		v = picker

	} else {
		return fmt.Errorf("unknown mode %q", mode)
	}

	screen, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err := screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	screen.EnableMouse(tcell.MouseButtonEvents)

	var scan <-chan fileScan
	var cancelGrep context.CancelFunc
	defer func() {
		if cancelGrep != nil {
			cancelGrep()
		}
	}()
	search := func() {
		if cancelGrep != nil {
			cancelGrep()
		}
		var request context.Context
		request, cancelGrep = context.WithCancel(ctx)
		scan = scanGrep(request, opts.Cwd, string(picker.query.text))
	}
	if mode == "grep" && opts.Query != "" {
		search()
	}
	if mode == "files" {
		scan = scanFiles(ctx, opts.Cwd)
	}
	events := make(chan tcell.Event)
	quit := make(chan struct{})
	defer close(quit)
	go screen.ChannelEvents(events, quit)

	for {
		screen.Clear()
		screen.HideCursor()
		v.draw(screen)
		screen.Show()
		select {
		case result := <-scan:
			scan = nil
			if result.err != nil {
				v.report(result.err)
			} else {
				if mode == "grep" {
					picker.matches = result.items
					picker.limited = result.limited
					picker.index = min(0, len(result.items)-1)
					if len(result.items) == 0 && len(picker.query.text) > 0 {
						picker.message = "No matches"
					}
				} else {
					picker.items = result.items
					picker.filter()
				}
			}
		case event, ok := <-events:
			if !ok {
				return nil
			}
			if _, resized := event.(*tcell.EventResize); resized {
				screen.Sync()
				continue
			}
			var previous string
			if mode == "grep" {
				previous = string(picker.query.text)
			}
			done, err := v.event(event)
			if mode == "grep" && previous != string(picker.query.text) {
				picker.matches = nil
				picker.limited = false
				picker.index = -1
				search()
			}
			if err != nil {
				v.report(err)
			} else if done {
				return nil
			}
		}
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
