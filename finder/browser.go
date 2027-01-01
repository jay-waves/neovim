package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
		group := func(entry dirEntry) int {
			if entry.dir {
				return 0
			}
			if strings.HasPrefix(entry.name, ".") {
				return 1
			}
			first, _ := utf8.DecodeRuneInString(entry.name)
			if unicode.IsUpper(first) {
				return 2
			}
			return 3
		}
		if ag, bg := group(a), group(b); ag != bg {
			return ag - bg
		}
		if cmp := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.name, b.name)
	})
	return result, nil
}

const cutPrefix = ".finder-cut-"

type clipboard struct {
	Paths []string `msgpack:"paths"`
}

type undoAction struct {
	label string
	apply func() error
}

type browserView struct {
	listPane      pane
	mouseSelected bool

	editor        editor
	cwd, dir      string
	parent        []dirEntry
	entries       []dirEntry
	index         int
	marked        map[string]bool
	cutPaths      []string
	replaceCut    []string
	confirmCut    bool
	confirmDelete bool
	preview       preview
	status        string
	prefix        rune
	quickFind     bool
	prompt        string
	input         lineInput
	stemSelected  bool
	search        string
	undoStack     []undoAction
	trashDir      string
}

func (b *browserView) cleanup() {
	_ = os.RemoveAll(b.trashDir)
}

func (b *browserView) pushUndo(label string, apply func() error) {
	b.undoStack = append(b.undoStack, undoAction{label, apply})
}

func (b *browserView) undo() error {
	if len(b.cutPaths) > 0 {
		count := len(b.cutPaths)
		b.cutPaths = nil
		b.status = fmt.Sprintf("Cancelled cut of %d item(s)", count)
		return b.openDir(b.dir, "", b.index)
	}
	if len(b.undoStack) == 0 {
		b.status = "Nothing to undo"
		return nil
	}
	action := b.undoStack[len(b.undoStack)-1]
	if err := action.apply(); err != nil {
		return err
	}
	b.undoStack = b.undoStack[:len(b.undoStack)-1]
	b.status = "Undid " + action.label
	return b.openDir(b.dir, "", b.index)
}

func newBrowser(e editor, opts options) (*browserView, error) {
	b := &browserView{editor: e, cwd: opts.Cwd, marked: make(map[string]bool)}
	if err := os.MkdirAll(opts.Cache, 0700); err != nil {
		return nil, err
	}
	trashDir, err := os.MkdirTemp(opts.Cache, "session-")
	if err != nil {
		return nil, err
	}
	b.trashDir = trashDir
	dir := opts.Dir
	if dir == "" {
		dir = opts.Cwd
	}
	if err := b.openDir(dir, opts.Reveal, 0); err != nil {
		b.cleanup()
		return nil, err
	}
	return b, nil
}

func (b *browserView) openDir(dir, reveal string, fallback int) error {
	dir = longDirectoryPath(dir)
	entries, err := readDir(dir)
	if err != nil {
		return err
	}
	entries = b.withoutCutEntries(dir, entries)
	b.dir, b.entries = dir, entries
	b.mouseSelected = false
	b.index = min(fallback, max(0, len(entries)-1))
	if i := slices.IndexFunc(entries, func(e dirEntry) bool { return e.name == filepath.Base(reveal) }); reveal != "" && i >= 0 {
		b.index = i
	}
	b.parent = nil
	if parent := filepath.Dir(dir); parent != dir {
		b.parent, _ = readDir(parent)
		b.parent = b.withoutCutEntries(parent, b.parent)
	}
	b.preview = preview{}
	return nil
}

func (b *browserView) withoutCutEntries(dir string, entries []dirEntry) []dirEntry {
	return slices.DeleteFunc(entries, func(entry dirEntry) bool {
		return slices.Contains(b.cutPaths, filepath.Join(dir, entry.name))
	})
}

func (b *browserView) current() (dirEntry, string) {
	if len(b.entries) == 0 {
		return dirEntry{}, ""
	}
	entry := b.entries[b.index]
	return entry, filepath.Join(b.dir, entry.name)
}

func (b *browserView) report(err error) { b.status = errorLine(err) }

type pane struct {
	left, right, rows, start int
}

func (p pane) hit(x, y, count int) (int, bool) {
	i := p.start + y - 1
	return i, x >= p.left && x < p.right && y >= 1 && y <= p.rows && i < count
}

func (b *browserView) draw(s tcell.Screen) {
	width, height := s.Size()
	if height < 2 {
		b.listPane = pane{}
		b.mouseSelected = false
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
	// Keep the clicked row under the pointer for the next click.
	if b.mouseSelected && b.listPane.rows == rows {
		start = b.listPane.start
	}
	b.listPane = pane{parentWidth, parentWidth + listWidth - 1, rows, start}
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
		if b.search != "" && strings.Contains(strings.ToLower(entry.name), b.search) {
			style = searchHit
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
	status := b.status
	if b.confirmCut {
		status = fmt.Sprintf("Cut %d pending item(s) will be lost. Replace with %d item(s)? [y/N]", len(b.cutPaths), len(b.replaceCut))
	} else if count := len(b.cutPaths); count > 0 {
		cut := fmt.Sprintf("Cut %d", count)
		if b.confirmDelete {
			cut += "  Delete permanently? [y/N]"
		}
		if status != "" {
			cut += "  " + status
		}
		status = cut
	}
	if b.prompt == "/" && !b.confirmDelete {
		prefix := "/ "
		if status != "" {
			prefix = status + "  / "
		}
		b.input.draw(s, height-1, width, prefix, true)
	} else if status != "" {
		printLine(s, 0, height-1, width, warning, status)
	}

}

func (b *browserView) move(delta int) {
	b.index = min(max(0, b.index+delta), max(0, len(b.entries)-1))
}

func (b *browserView) event(event tcell.Event) (bool, error) {
	if b.confirmCut {
		key, ok := event.(*tcell.EventKey)
		if !ok {
			return false, nil
		}
		switch {
		case key.Rune() == 'y' || key.Rune() == 'Y':
			b.cutPaths = b.replaceCut
			b.replaceCut = nil
			b.confirmCut = false
			clear(b.marked)
			b.status = fmt.Sprintf("Cut %d", len(b.cutPaths))
			return false, b.openDir(b.dir, "", b.index)
		case key.Rune() == 'n' || key.Rune() == 'N', key.Key() == tcell.KeyEnter,
			key.Key() == tcell.KeyEscape, key.Key() == tcell.KeyCtrlC:
			b.replaceCut = nil
			b.confirmCut = false
		}
		return false, nil
	}
	if b.confirmDelete {
		key, ok := event.(*tcell.EventKey)
		if !ok {
			return false, nil
		}
		switch {
		case key.Rune() == 'y' || key.Rune() == 'Y':
			b.confirmDelete = false
			pending := make([]string, 0, len(b.cutPaths))
			deleted := make([]string, 0, len(b.cutPaths))
			var staged []struct{ original, stored string }
			var failures []error
			for _, path := range b.cutPaths {
				stage, err := os.MkdirTemp(b.trashDir, "delete-")
				if err == nil {
					stored := filepath.Join(stage, filepath.Base(path))
					err = pasteEntry(path, stored, true)
					if err == nil {
						staged = append(staged, struct{ original, stored string }{path, stored})
						deleted = append(deleted, path)
					}
				}
				if err != nil {
					if stage != "" {
						_ = os.RemoveAll(stage)
					}
					pending = append(pending, path)
					failures = append(failures, fmt.Errorf("%s: %w", path, err))
				}
			}
			b.cutPaths = pending
			failures = append(failures, b.editor.call("delete_done", nil, deleted))
			if len(staged) > 0 {
				b.pushUndo("delete", func() error {
					for i := len(staged) - 1; i >= 0; i-- {
						if err := pasteEntry(staged[i].stored, staged[i].original, true); err != nil {
							return err
						}
					}
					return nil
				})
				b.status = fmt.Sprintf("Deleted %d. Press u to undo", len(staged))
			}
			return false, errors.Join(append(failures, b.openDir(b.dir, "", b.index))...)
		case key.Rune() == 'n' || key.Rune() == 'N', key.Key() == tcell.KeyEnter,
			key.Key() == tcell.KeyEscape, key.Key() == tcell.KeyCtrlC:
			return true, nil
		}
		return false, nil
	}
	done, err := b.handleEvent(event)
	if done && len(b.cutPaths) > 0 {
		b.confirmDelete = true
		b.status = ""
		return false, err
	}
	return done, err
}

func (b *browserView) mouse(m *tcell.EventMouse) (bool, error) {
	if b.prompt != "" || m.Buttons() == tcell.ButtonNone {
		return false, nil
	}
	b.prefix, b.quickFind, b.status = 0, false, ""
	selected := b.mouseSelected
	b.mouseSelected = false
	switch m.Buttons() {
	case tcell.WheelUp:
		b.move(-1)
	case tcell.WheelDown:
		b.move(1)
	case tcell.ButtonSecondary:
		return false, b.openDir(filepath.Dir(b.dir), b.dir, 0)
	case tcell.ButtonPrimary:
		x, y := m.Position()
		if x >= 0 && x < b.listPane.left-1 && y >= 1 && y <= b.listPane.rows {
			return false, b.openDir(filepath.Dir(b.dir), b.dir, 0)
		}
		if i, ok := b.listPane.hit(x, y, len(b.entries)); ok {
			if selected && i == b.index {
				return b.openEntry(b.current())
			}
			b.index, b.mouseSelected = i, true
		}
	}
	return false, nil
}

func (b *browserView) handleEvent(event tcell.Event) (bool, error) {
	if m, ok := event.(*tcell.EventMouse); ok {
		return b.mouse(m)
	}
	b.mouseSelected = false
	key, ok := event.(*tcell.EventKey)
	if !ok {
		return false, nil
	}
	if b.quickFind {
		b.quickFind = false
		if key.Key() == tcell.KeyEscape {
			return false, nil
		}
		if key.Key() == tcell.KeyRune {
			b.findRune(key.Rune())
			return false, nil
		}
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
		case 'f':
			b.quickFind = true
		case '?':
			if previous == 'g' {
				b.status = "Space select  d/dd cut  yy copy  p paste  u undo  r rename  o create  Enter open"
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
			if previous == 'd' || len(b.marked) > 0 {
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
		case 'u':
			return false, b.undo()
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
	if b.search == "" || len(b.entries) == 0 {
		return
	}
	total := len(b.entries)
	for step := 1; step <= total; step++ {
		i := (b.index + direction*step + total) % total
		if strings.Contains(strings.ToLower(b.entries[i].name), b.search) {
			b.index = i
			b.status = ""
			return
		}
	}
	b.status = "No matches"
}

func (b *browserView) findRune(r rune) {
	if len(b.entries) == 0 {
		return
	}
	query := strings.ToLower(string(r))
	for step := 1; step <= len(b.entries); step++ {
		i := (b.index + step) % len(b.entries)
		if strings.HasPrefix(strings.ToLower(b.entries[i].name), query) {
			b.index = i
			return
		}
	}
	b.status = "No item starts with " + string(r)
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
		b.pushUndo("rename", func() error {
			if err := b.editor.call("rename_prepare", nil, target, source); err != nil {
				return err
			}
			if err := renameEntry(target, source); err != nil {
				return err
			}
			if err := b.editor.call("rename_done", nil, target, source); err != nil {
				return err
			}
			if b.marked[target] {
				delete(b.marked, target)
				b.marked[source] = true
			}
			return nil
		})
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
	b.pushUndo("create", func() error { return os.Remove(target) })
	b.prompt = ""
	return b.openDir(b.dir, target, b.index)
}

func (b *browserView) yank(current string, cut bool) error {
	if len(b.cutPaths) > 0 && !cut {
		return errors.New("Paste pending items first")
	}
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
		if len(b.cutPaths) > 0 {
			b.replaceCut = slices.Clone(paths)
			b.confirmCut = true
			return nil
		}
		return b.cut(paths)
	}
	if err := b.editor.call("clipboard_set", nil, paths); err != nil {
		return err
	}
	clear(b.marked)
	b.status = fmt.Sprintf("Copied %d", len(paths))
	return nil
}

func (b *browserView) cut(paths []string) error {
	for _, path := range paths {
		// Moving or deleting an ancestor already includes its selected descendants.
		covered := slices.ContainsFunc(b.cutPaths, func(ancestor string) bool {
			rel, err := filepath.Rel(ancestor, path)
			return err == nil && filepath.IsLocal(rel)
		})
		if !covered {
			b.cutPaths = append(b.cutPaths, path)
		}
	}
	clear(b.marked)
	return b.openDir(b.dir, "", b.index)
}

func (b *browserView) paste() error {
	cutting := len(b.cutPaths) > 0
	paths := b.cutPaths
	if !cutting {
		var clip clipboard
		if err := b.editor.call("clipboard_get", &clip); err != nil {
			return err
		}
		paths = clip.Paths
	}
	if len(paths) == 0 {
		b.status = "Clipboard is empty"
		return nil
	}
	pending := make([]string, 0, len(paths))
	var failures []error
	var reveal string
	for _, source := range paths {
		target := filepath.Join(b.dir, filepath.Base(source))
		if cutting && source == target {
			reveal = target
			continue
		}
		if err := b.pastePath(source, target, cutting); err != nil {
			pending = append(pending, source)
			failures = append(failures, err)
			continue
		}
		if cutting {
			from, to := source, target
			b.pushUndo("move", func() error {
				if err := b.editor.call("rename_prepare", nil, to, from); err != nil {
					return err
				}
				if err := pasteEntry(to, from, true); err != nil {
					return err
				}
				return b.editor.call("rename_done", nil, to, from)
			})
		} else {
			to := target
			b.pushUndo("paste", func() error { return os.RemoveAll(to) })
		}
		reveal = target
		if cutting {
			failures = append(failures, b.editor.call("rename_done", nil, source, target))
		}
	}
	if cutting {
		b.cutPaths = pending
	}
	failures = append(failures, b.openDir(b.dir, reveal, b.index))
	b.status = fmt.Sprintf("Pasted %d", len(paths)-len(pending))
	return errors.Join(failures...)
}

func (b *browserView) pastePath(source, target string, cutting bool) error {
	if cutting {
		if err := b.editor.call("rename_prepare", nil, source, target); err != nil {
			return err
		}
	}
	return pasteEntry(source, target, cutting)
}
