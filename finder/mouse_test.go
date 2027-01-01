package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestMouseNavigation(t *testing.T) {
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	defer s.Fini()
	root := longDirectoryPath(t.TempDir())
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	b := &browserView{}
	if err := b.openDir(root, "", 0); err != nil {
		t.Fatal(err)
	}
	click := func(x, y int, button tcell.ButtonMask, dir string, index int) {
		t.Helper()
		b.draw(s)
		done, err := b.event(tcell.NewEventMouse(x, y, button, 0))
		if err != nil || done || b.dir != dir || b.index != index {
			t.Fatalf("dir=%q index=%d done=%v err=%v", b.dir, b.index, done, err)
		}
	}
	s.SetSize(80, 5)
	click(20, 1, tcell.WheelDown, root, 1)
	click(20, 1, tcell.WheelDown, root, 2)
	click(15, 1, tcell.ButtonPrimary, root, 2)
	click(20, 2, tcell.ButtonPrimary, root, 2)
	click(20, 3, tcell.ButtonPrimary, root, 3)
	click(20, 3, tcell.ButtonNone, root, 3)
	click(20, 3, tcell.ButtonPrimary, filepath.Join(root, "d"), 0)
	click(1, 1, tcell.ButtonPrimary, root, 3)
	click(20, 1, tcell.ButtonPrimary, root, 2)
	click(20, 1, tcell.ButtonPrimary, filepath.Join(root, "c"), 0)
	click(1, 1, tcell.ButtonSecondary, root, 2)
	s.SetSize(40, 5)
	b.prompt = "create"
	click(1, 1, tcell.ButtonPrimary, root, 2)
	b.prompt = ""
	click(1, 1, tcell.ButtonPrimary, root, 1)
	click(1, 1, tcell.ButtonPrimary, filepath.Join(root, "b"), 0)
}
