package main

import (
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
	Cache  string `msgpack:"cache"`
}

type view interface {
	draw(tcell.Screen)
	event(tcell.Event) (bool, error)
	report(error)
}

func run() error {
	if len(os.Args) != 3 {
		return fmt.Errorf("usage: finder browse SESSION")
	}
	mode := os.Args[1]
	if mode != "browse" {
		return fmt.Errorf("unknown mode %q", mode)
	}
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

	var opts options
	if err := e.call("attach", &opts); err != nil {
		return err
	}

	browser, err := newBrowser(e, opts)
	if err != nil {
		return err
	}
	defer browser.cleanup()
	var v view = browser

	screen, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err := screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	screen.EnableMouse(tcell.MouseButtonEvents)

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
		case event, ok := <-events:
			if !ok {
				return nil
			}
			if _, resized := event.(*tcell.EventResize); resized {
				screen.Sync()
				continue
			}
			done, err := v.event(event)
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
