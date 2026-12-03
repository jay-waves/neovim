package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/sahilm/fuzzy"
)

type pickerItem struct {
	Location grepLocation
	Label    string
	Path     string
}

type fileScan struct {
	items   []pickerItem
	limited bool
	err     error
}

func scanFiles(ctx context.Context, cwd string) <-chan fileScan {
	results := make(chan fileScan, 1)
	go func() {
		cmd := exec.CommandContext(ctx, "rg", "--files", "-0", "--hidden", "-g", "!.git", "-g", "!node_modules")
		cmd.Dir = cwd
		data, err := cmd.Output()
		var status *exec.ExitError
		if err != nil && !(errors.As(err, &status) && status.ExitCode() == 1 && len(status.Stderr) == 0) {
			if status != nil && len(status.Stderr) != 0 {
				err = fmt.Errorf("rg: %s", strings.TrimSpace(string(status.Stderr)))
			}
			results <- fileScan{err: err}
			return
		}
		items := make([]pickerItem, 0, bytes.Count(data, []byte{0}))
		for record := range bytes.SplitSeq(data, []byte{0}) {
			if len(record) == 0 {
				continue
			}
			label := string(record)
			items = append(items, pickerItem{Label: label, Path: filepath.Join(cwd, label)})
		}
		results <- fileScan{items: items}
	}()
	return results
}

type pickerView struct {
	editor           editor
	mode             string
	query            lineInput
	editing          bool
	items, matches   []pickerItem
	index, top, rows int
	message          string
	limited          bool
	preview          preview
	grepPreview      grepPreview
}

func newPicker(e editor, query, mode string) *pickerView {
	return &pickerView{editor: e, mode: mode, query: inputOf(query), editing: true, index: -1}
}

func (p *pickerView) report(err error) {
	p.message = errorLine(err)
}

type pickerSource []pickerItem

func (items pickerSource) Len() int                { return len(items) }
func (items pickerSource) String(index int) string { return items[index].Label }

func (p *pickerView) filter() {
	var before pickerItem
	hadSelection := p.index >= 0 && p.index < len(p.matches)
	if hadSelection {
		before = p.matches[p.index]
	}
	query := []rune(strings.ToLower(strings.TrimSpace(string(p.query.text))))
	p.matches = p.matches[:0]
	switch {
	case len(query) == 0:
		p.matches = append(p.matches, p.items...)
	default:
		for _, match := range fuzzy.FindFrom(string(query), pickerSource(p.items)) {
			p.matches = append(p.matches, p.items[match.Index])
		}
	}

	p.index = min(max(0, p.index), len(p.matches)-1)
	for i, item := range p.matches {
		if hadSelection && item.Path == before.Path {
			p.index = i
			break
		}
	}
}

func (p *pickerView) draw(screen tcell.Screen) {
	width, height := screen.Size()
	if width < 1 || height < 1 {
		return
	}
	p.query.draw(screen, 0, width, "/ ", p.editing)
	p.rows = height - 1
	message := p.message
	if message == "" && p.mode == "grep" && len(p.matches) > 0 {
		message = "Ctrl-Q → Quickfix"
		if p.limited {
			message = fmt.Sprintf("First %d matches · %s", len(p.matches), message)
		}
	}
	if message != "" && height > 1 {
		p.rows--
		printLine(screen, 0, height-1, width, dim, message)
	}
	if p.rows >= 12 && (p.mode == "files" || p.mode == "grep") {
		previewRows := p.rows / 2
		p.rows -= previewRows + 1
		dividerRow := p.rows + 1
		for col := 0; col < width; col++ {
			screen.SetContent(col, dividerRow, '─', nil, dim)
		}
		if p.index >= 0 {
			item := p.matches[p.index]
			switch p.mode {
			case "grep":
				p.grepPreview.draw(screen, item.Location, dividerRow+1, width, previewRows)
			default:
				p.preview.read(item.Path, false)
				p.preview.draw(screen, 0, dividerRow+1, width, previewRows)
			}
		}
	}
	p.top = topRow(p.index, len(p.matches), p.rows)
	for i := p.top; i < min(len(p.matches), p.top+p.rows); i++ {
		item := p.matches[i]
		style := normal
		if i == p.index {
			style = selected
		}
		printLine(screen, 0, i-p.top+1, width, style, item.Label)
	}
}

func (p *pickerView) move(delta int) {
	p.index = min(max(0, p.index+delta), len(p.matches)-1)
}

func (p *pickerView) accept() (bool, error) {
	if p.index < 0 {
		return false, nil
	}
	item := p.matches[p.index]
	action := map[string]any{"path": item.Path}
	if p.mode == "grep" {
		action["line"] = item.Location.Line
		action["column"] = item.Location.Column
	}
	err := p.editor.call("accept", nil, action)
	return err == nil, err
}

func (p *pickerView) event(event tcell.Event) (bool, error) {
	switch input := event.(type) {
	case *tcell.EventMouse:
		x, y := input.Position()
		switch input.Buttons() {
		case tcell.WheelUp:
			p.move(-1)
		case tcell.WheelDown:
			p.move(1)
		case tcell.Button1:
			if y == 0 {
				p.editing = true
			} else if x >= 0 && y > 0 && y <= p.rows && p.top+y-1 < len(p.matches) {
				p.index = p.top + y - 1
				return p.accept()
			}
		}
	case *tcell.EventKey:
		p.message = ""
		switch input.Key() {
		case tcell.KeyCtrlQ:
			if p.mode == "grep" && len(p.matches) != 0 {
				items := make([]grepLocation, 0, len(p.matches))
				for _, item := range p.matches {
					items = append(items, item.Location)
				}
				err := p.editor.call("accept", nil, map[string]any{
					"quickfix": items, "title": "rg: " + string(p.query.text),
				})
				return err == nil, err
			}
		case tcell.KeyCtrlC, tcell.KeyEscape:
			return true, nil
		case tcell.KeyEnter:
			return p.accept()
		case tcell.KeyDown, tcell.KeyCtrlN:
			p.move(1)
			return false, nil
		case tcell.KeyUp, tcell.KeyCtrlP:
			p.move(-1)
			return false, nil
		}
		if p.editing {
			if p.query.edit(input) {
				p.index = -1
				if p.mode != "grep" {
					p.filter()
				}
			}
			return false, nil
		}
		if input.Key() != tcell.KeyRune {
			return false, nil
		}
		switch input.Rune() {
		case 'i', '/':
			p.editing = true
		case 'q':
			return true, nil
		case 'l':
			return p.accept()

		}
	}
	return false, nil
}
