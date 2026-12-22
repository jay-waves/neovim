package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

var (
	normal    = tcell.StyleDefault
	selected  = tcell.StyleDefault.Reverse(true)
	directory = tcell.StyleDefault.Foreground(tcell.ColorBlue).Bold(true)
	dim       = tcell.StyleDefault.Foreground(tcell.ColorGray)
	warning   = tcell.StyleDefault.Foreground(tcell.ColorYellow)
	searchHit = tcell.StyleDefault.Foreground(tcell.ColorYellow).Bold(true)
)

func displayText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

func printLine(s tcell.Screen, x, y, width int, style tcell.Style, text string) {
	cells := uniseg.NewGraphemes(displayText(text))
	end := x + width
	for cells.Next() {
		size := cells.Width()
		if x+size > end {
			break
		}
		if size == 0 {
			continue
		}
		cluster := cells.Runes()
		s.SetContent(x, y, cluster[0], cluster[1:], style)
		x += size
	}
	if style == selected {
		for ; x < end; x++ {
			s.SetContent(x, y, ' ', nil, style)
		}
	}
}

func topRow(index, total, height int) int {
	return max(0, min(index-height/2, total-height))
}

func divider(s tcell.Screen, x, from, to int) {
	for y := from; y < to; y++ {
		s.SetContent(x, y, '│', nil, dim)
	}
}

type lineInput struct {
	text []rune
	pos  int
}

func inputOf(text string) lineInput {
	runes := []rune(text)
	return lineInput{runes, len(runes)}
}

func (in *lineInput) edit(key *tcell.EventKey) bool {
	switch key.Key() {
	case tcell.KeyRune:
		in.text = append(in.text, 0)
		copy(in.text[in.pos+1:], in.text[in.pos:])
		in.text[in.pos] = key.Rune()
		in.pos++
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if in.pos > 0 {
			in.pos--
			in.text = append(in.text[:in.pos], in.text[in.pos+1:]...)
		}
	case tcell.KeyDelete:
		if in.pos < len(in.text) {
			in.text = append(in.text[:in.pos], in.text[in.pos+1:]...)
		}
	case tcell.KeyCtrlU:
		in.text = in.text[in.pos:]
		in.pos = 0
	case tcell.KeyHome, tcell.KeyCtrlA:
		in.pos = 0
	case tcell.KeyEnd, tcell.KeyCtrlE:
		in.pos = len(in.text)
	case tcell.KeyLeft:
		in.pos = max(0, in.pos-1)
	case tcell.KeyRight:
		in.pos = min(len(in.text), in.pos+1)
	default:
		return false
	}
	return true
}

func (in lineInput) draw(s tcell.Screen, y, width int, prompt string, cursor bool) {
	in.drawAt(s, 0, y, width, prompt, cursor)
}

func (in lineInput) drawAt(s tcell.Screen, x, y, width int, prompt string, cursor bool) {
	offset := uniseg.StringWidth(prompt)
	printLine(s, x, y, width, normal, prompt)
	if width <= offset {
		return
	}
	start := 0
	if cursor {
		for uniseg.StringWidth(string(in.text[start:in.pos])) >= width-offset {
			start++
		}
		s.ShowCursor(x+offset+uniseg.StringWidth(string(in.text[start:in.pos])), y)
	}
	printLine(s, x+offset, y, width-offset, normal, string(in.text[start:]))
}

type preview struct {
	path  string
	lines []string
}

func (p *preview) read(path string, isDir bool) {
	if p.path == path {
		return
	}
	p.path, p.lines = path, nil
	if path == "" {
		return
	}
	if isDir {
		entries, err := readDir(path)
		if err != nil {
			p.lines = []string{err.Error()}
			return
		}
		for _, entry := range entries {
			name := entry.name
			if entry.dir {
				name += "/"
			}
			p.lines = append(p.lines, name)
		}
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 32<<10))
	if err != nil {
		return
	}
	if bytes.IndexByte(data, 0) >= 0 {
		p.lines = []string{"Binary file"}
		return
	}
	text := strings.ToValidUTF8(string(data), "�")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\t", "    ")
	p.lines = strings.Split(text, "\n")
}

func (p preview) draw(s tcell.Screen, x, y, width, height int) {
	for i, line := range p.lines[:min(height, len(p.lines))] {
		printLine(s, x, y+i, width, normal, line)
	}
}

func errorLine(err error) string {
	first, _, _ := strings.Cut(err.Error(), "\n")
	return first
}
