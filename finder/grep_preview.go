package main

import (
	"bufio"
	"errors"
	"os"
	"strings"

	"github.com/gdamore/tcell/v2"
)

type grepPreview struct {
	path                string
	line, height, first int
	lines               []string
}

func (p *grepPreview) draw(screen tcell.Screen, location grepLocation, row, width, height int) {
	if p.path != location.Filename || p.line != location.Line || p.height != height {
		p.path, p.line, p.height = location.Filename, location.Line, height
		p.first = max(1, p.line-height/2)
		p.lines = readPreviewLines(p.path, p.first, height)
		if len(p.lines) <= p.line-p.first {
			p.first = p.line
			p.lines = []string{location.Text}
		}
	}
	for index, line := range p.lines {
		printLine(screen, 0, row+index, width, normal, strings.ReplaceAll(line, "\t", "    "))
	}
}

func readPreviewLines(path string, first, height int) []string {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	lines := make([]string, 0, height)
	for number := 1; number < first+height; number++ {
		text, err := reader.ReadSlice('\n')
		if len(text) == 0 && err != nil {
			break
		}
		if number >= first {
			lines = append(lines, strings.TrimRight(string(text), "\r\n"))
		}
		for errors.Is(err, bufio.ErrBufferFull) {
			_, err = reader.ReadSlice('\n')
		}
		if err != nil {
			break
		}
	}
	return lines
}
