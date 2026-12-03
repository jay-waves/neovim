package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

type dirEntry struct {
	name string
	dir  bool
}

func readDir(path string) ([]dirEntry, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	result := make([]dirEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), cutPrefix) {
			continue
		}
		isDir := entry.IsDir()
		if !isDir && entry.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(filepath.Join(path, entry.Name()))
			isDir = err == nil && info.IsDir()
		}
		result = append(result, dirEntry{entry.Name(), isDir})
	}
	slices.SortStableFunc(result, func(a, b dirEntry) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	return result, nil
}

const cutPrefix = ".finder-cut-"

type clipboard struct {
	Originals []string `msgpack:"originals"`
	Paths     []string `msgpack:"paths"`
	Cut       bool     `msgpack:"cut"`
}

type browserView struct {
	editor       editor
	cwd, dir     string
	parent       []dirEntry
	entries      []dirEntry
	index        int
	marked       map[string]bool
	preview      preview
	status       string
	prefix       rune
	prompt       string
	input        lineInput
	stemSelected bool
	search       string
}

func newBrowser(e editor, opts options) (*browserView, error) {
	b := &browserView{editor: e, cwd: opts.Cwd, marked: make(map[string]bool)}
	dir := opts.Dir
	if dir == "" {
		dir = opts.Cwd
	}
	return b, b.openDir(dir, opts.Reveal, 0)
}

func (b *browserView) openDir(dir, reveal string, fallback int) error {
	dir = longDirectoryPath(dir)
	entries, err := readDir(dir)
	if err != nil {
		return err
	}
	b.dir, b.entries = dir, entries
	b.index = min(fallback, max(0, len(entries)-1))
	if i := slices.IndexFunc(entries, func(e dirEntry) bool { return e.name == filepath.Base(reveal) }); reveal != "" && i >= 0 {
		b.index = i
	}
	b.parent = nil
	if parent := filepath.Dir(dir); parent != dir {
		b.parent, _ = readDir(parent)
	}
	b.preview = preview{}
	return nil
}

func (b *browserView) current() (dirEntry, string) {
	if len(b.entries) == 0 {
		return dirEntry{}, ""
	}
	entry := b.entries[b.index]
	return entry, filepath.Join(b.dir, entry.name)
}

func (b *browserView) report(err error) { b.status = errorLine(err) }

func (b *browserView) draw(s tcell.Screen) {
	width, height := s.Size()
	if height < 2 {
		return
	}
	printLine(s, 0, 0, width, normal, b.dir)
	parentWidth, listWidth := width/5, width*2/5
	if width < 45 {
		parentWidth, listWidth = 0, width
	}
	rows := height - 2
	if parentWidth > 0 {
		parentIndex := slices.IndexFunc(b.parent, func(e dirEntry) bool { return e.name == filepath.Base(b.dir) })
		start := topRow(parentIndex, len(b.parent), rows)
		for row := 0; row < rows && row+start < len(b.parent); row++ {
			i := start + row
			style := dim
			if i == parentIndex {
				style = selected
			}
			printLine(s, 0, row+1, parentWidth-1, style, b.parent[i].name)
		}
		divider(s, parentWidth-1, 1, height-1)
	}

	count, focus := len(b.entries), b.index
	insert := -1
	if b.prompt == "create" {
		insert = min(b.index+1, count)
		focus = insert
		count++
	}
	start := topRow(focus, count, rows)
	for row := 0; row < rows && row+start < count; row++ {
		i := start + row
		if i == insert || (i == b.index && b.prompt == "rename") {
			b.input.drawAt(s, parentWidth+2, row+1, max(0, listWidth-3), "", true)
			if b.stemSelected {
				stem := string(b.input.text[:b.input.pos])
				printLine(s, parentWidth+2, row+1, min(max(0, listWidth-3), uniseg.StringWidth(stem)), selected, stem)
			}
			continue
		}
		if insert >= 0 && i > insert {
			i--
		}
		entry := b.entries[i]
		style := normal
		if entry.dir {
			style = directory
		}
		if i == b.index {
			style = selected
		}
		name := entry.name
		if entry.dir {
			name += "/"
		}
		printLine(s, parentWidth, row+1, listWidth-1, style, "  "+name)
		if b.marked[filepath.Join(b.dir, entry.name)] {
			s.SetContent(parentWidth, row+1, '▌', nil, style)
		}
	}

	if previewStart := parentWidth + listWidth; previewStart < width {
		divider(s, previewStart-1, 1, height-1)
		entry, path := b.current()
		b.preview.read(path, entry.dir)
		b.preview.draw(s, previewStart+1, 1, width-previewStart-1, rows)
	}
	if b.prompt == "/" {
		b.input.draw(s, height-1, width, "/ ", true)
	} else if b.status != "" {
		printLine(s, 0, height-1, width, warning, b.status)
	}

}

func (b *browserView) move(delta int) {
	b.index = min(max(0, b.index+delta), max(0, len(b.entries)-1))
}

func (b *browserView) event(event tcell.Event) (bool, error) {
	key, ok := event.(*tcell.EventKey)
	if !ok {
		return false, nil
	}
	if key.Key() == tcell.KeyEscape {
		return true, nil
	}
	if b.prompt != "" {
		b.status = ""
		switch key.Key() {
		case tcell.KeyCtrlC:
			b.prompt, b.stemSelected = "", false
		case tcell.KeyEnter:
			return false, b.submit()
		default:
			if b.stemSelected {
				switch key.Key() {
				case tcell.KeyRune, tcell.KeyBackspace, tcell.KeyBackspace2, tcell.KeyDelete:
					b.input.text = b.input.text[b.input.pos:]
					b.input.pos = 0
					b.stemSelected = false
					if key.Key() != tcell.KeyRune {
						return false, nil
					}
				case tcell.KeyLeft:
					b.input.pos = 0
					b.stemSelected = false
					return false, nil
				case tcell.KeyRight:
					b.stemSelected = false
					return false, nil
				}
			}
			if b.input.edit(key) {
				b.stemSelected = false
			}
		}
		return false, nil
	}

	entry, path := b.current()
	previous := b.prefix
	b.prefix, b.status = 0, ""
	switch key.Key() {
	case tcell.KeyCtrlC:
		return true, nil
	case tcell.KeyEnter:
		return b.openEntry(entry, path)
	case tcell.KeyUp:
		b.move(-1)
	case tcell.KeyDown:
		b.move(1)
	case tcell.KeyLeft:
		return false, b.openDir(filepath.Dir(b.dir), b.dir, 0)
	case tcell.KeyRight:
		if entry.dir {
			return false, b.openDir(path, "", 0)
		}
	case tcell.KeyRune:
		switch key.Rune() {
		case 'q':
			return true, nil
		case 'j':
			b.move(1)
		case 'k':
			b.move(-1)
		case 'h':
			return false, b.openDir(filepath.Dir(b.dir), b.dir, 0)
		case 'l':
			return b.openEntry(entry, path)
		case 'g':
			if previous == 'g' {
				b.index = 0
			} else {
				b.prefix = 'g'
			}
		case 'G':
			b.index = max(0, len(b.entries)-1)
		case '?':
			if previous == 'g' {
				b.status = "Space select  dd cut  yy copy  p paste  r rename  o create  Enter open"
			}
		case ' ':
			if path != "" {
				if b.marked[path] {
					delete(b.marked, path)
				} else {
					b.marked[path] = true
				}
				b.move(1)
			}
		case 'd':
			if previous == 'd' {
				return false, b.yank(path, true)
			}
			b.prefix = 'd'
		case 'y':
			if previous == 'y' || len(b.marked) > 0 {
				return false, b.yank(path, false)
			}
			b.prefix = 'y'
		case 'p':
			return false, b.paste()
		case 'o':
			b.prompt, b.input = "create", inputOf("")
		case 'r':
			if path != "" {
				b.prompt, b.input = "rename", inputOf(entry.name)
				if ext := filepath.Ext(entry.name); !entry.dir && ext != entry.name {
					b.input.pos -= len([]rune(ext))
				}
				b.stemSelected = true
			}
		case '/':
			b.prompt, b.input = "/", inputOf("")
		case 'n':
			b.find(1)
		case 'N':
			b.find(-1)
		case '=':
			return false, b.openDir(b.dir, path, b.index)
		case '@':
			return false, b.openDir(b.cwd, "", 0)
		case 'L':
			if path != "" {
				err := b.editor.call("accept", nil, map[string]string{"system": path})
				return err == nil, err
			}
		}
	}
	return false, nil
}

func (b *browserView) openEntry(entry dirEntry, path string) (bool, error) {
	if path == "" {
		return false, nil
	}
	if entry.dir {
		return false, b.openDir(path, "", 0)
	}
	err := b.editor.call("accept", nil, map[string]string{"path": path})
	return err == nil, err
}

func (b *browserView) find(direction int) {
	if b.search == "" {
		return
	}
	total := len(b.entries)
	for step := 1; step <= total; step++ {
		i := (b.index + direction*step + total) % total
		if strings.Contains(strings.ToLower(b.entries[i].name), b.search) {
			b.index = i
			return
		}
	}
	b.status = "No matches"
}

func (b *browserView) submit() error {
	prompt, name := b.prompt, string(b.input.text)
	b.stemSelected = false
	if prompt == "/" {
		b.prompt, b.search = "", strings.ToLower(name)
		b.find(1)
		return nil
	}
	mkdir := strings.HasSuffix(name, "/") || strings.HasSuffix(name, string(filepath.Separator))
	if prompt != "rename" && mkdir {
		name = strings.TrimRight(name, "/"+string(filepath.Separator))
	}
	if name == "" || name == "." || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return fmt.Errorf("enter a single file name")
	}
	target := filepath.Join(b.dir, name)
	if prompt == "rename" {
		_, source := b.current()
		if source == target {
			b.prompt = ""
			return nil
		}
		if err := b.editor.call("rename_prepare", nil, source, target); err != nil {
			return err
		}
		if err := renameEntry(source, target); err != nil {
			return err
		}
		if b.marked[source] {
			delete(b.marked, source)
			b.marked[target] = true
		}
		b.prompt = ""
		return errors.Join(
			b.editor.call("rename_done", nil, source, target),
			b.openDir(b.dir, target, b.index),
		)
	}
	if mkdir {
		if err := os.Mkdir(target, 0777); err != nil {
			return err
		}
	} else {
		file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	b.prompt = ""
	return b.openDir(b.dir, target, b.index)
}

func (b *browserView) yank(current string, cut bool) error {
	paths := make([]string, 0, len(b.marked))
	for path := range b.marked {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	if len(paths) == 0 && current != "" {
		paths = append(paths, current)
	}
	if len(paths) == 0 {
		return nil
	}
	if cut {
		return b.cut(paths)
	}
	if err := b.editor.call("clipboard_set", nil, paths, false, []string{}); err != nil {
		return err
	}
	clear(b.marked)
	b.status = fmt.Sprintf("Copied %d", len(paths))
	return nil
}

func (b *browserView) cut(paths []string) error {
	staged := make([]string, 0, len(paths))
	originals := make([]string, 0, len(paths))
	var failures []error
	for _, path := range paths {
		// A selected ancestor already carries its selected descendants.
		covered := false
		for _, original := range originals {
			rel, err := filepath.Rel(original, path)
			if err == nil && filepath.IsLocal(rel) {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		folder, err := os.MkdirTemp(filepath.Dir(path), cutPrefix)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		target := filepath.Join(folder, filepath.Base(path))
		if err := renameEntry(path, target); err != nil {
			_ = os.Remove(folder)
			failures = append(failures, err)
			continue
		}
		staged = append(staged, target)
		originals = append(originals, path)
	}
	if len(staged) == 0 {
		return errors.Join(failures...)
	}
	if err := b.editor.call("clipboard_set", nil, staged, true, originals); err != nil {
		failures = append(failures, err)
		for index, source := range staged {
			if err := renameEntry(source, originals[index]); err != nil {
				failures = append(failures, fmt.Errorf("cut item retained at %s: %w", source, err))
			} else {
				_ = os.Remove(filepath.Dir(source))
			}
		}
	} else {
		clear(b.marked)
		b.status = fmt.Sprintf("Cut %d", len(staged))
	}
	return errors.Join(append(failures, b.openDir(b.dir, "", b.index))...)
}

func (b *browserView) paste() error {
	var clip clipboard
	if err := b.editor.call("clipboard_get", &clip); err != nil {
		return err
	}
	if len(clip.Paths) == 0 {
		b.status = "Clipboard is empty"
		return nil
	}
	pending := make([]string, 0, len(clip.Paths))
	pendingOriginals := make([]string, 0, len(clip.Paths))
	var failures []error
	var reveal string
	for index, source := range clip.Paths {
		original := source
		if clip.Cut && index < len(clip.Originals) {
			original = clip.Originals[index]
		}
		target := filepath.Join(b.dir, filepath.Base(source))
		if clip.Cut {
			if err := b.editor.call("rename_prepare", nil, original, target); err != nil {
				pending = append(pending, source)
				pendingOriginals = append(pendingOriginals, original)
				failures = append(failures, err)
				continue
			}
		}
		if err := pasteEntry(source, target, clip.Cut); err != nil {
			pending = append(pending, source)
			pendingOriginals = append(pendingOriginals, original)
			failures = append(failures, err)
			continue
		}
		if clip.Cut {
			if original != source {
				_ = os.Remove(filepath.Dir(source))
			}
			failures = append(failures, b.editor.call("rename_done", nil, original, target))
		}
		reveal = target
	}
	if clip.Cut {
		failures = append(failures, b.editor.call("clipboard_set", nil, pending, true, pendingOriginals))
	}
	failures = append(failures, b.openDir(b.dir, reveal, b.index))
	if err := errors.Join(failures...); err != nil {
		return err
	}
	b.status = fmt.Sprintf("Pasted %d", len(clip.Paths))
	return nil
}
