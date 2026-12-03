package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type rgText struct {
	Text  string
	Bytes []byte
}

func (t rgText) value() string {
	if t.Bytes != nil {
		return string(t.Bytes)
	}
	return t.Text
}

type grepLocation struct {
	Filename string `msgpack:"filename"`
	Line     int    `msgpack:"lnum"`
	Column   int    `msgpack:"col"`
	Text     string `msgpack:"text"`
}

const grepDebounce = 250 * time.Millisecond

func scanGrep(ctx context.Context, cwd, query string) <-chan fileScan {
	results := make(chan fileScan, 1)
	go func() {
		timer := time.NewTimer(grepDebounce)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		items, limited, err := grep(ctx, cwd, query)
		results <- fileScan{items: items, limited: limited, err: err}
	}()
	return results
}

func grepLimit(query string) int {
	switch utf8.RuneCountInString(strings.TrimSpace(query)) {
	case 1:
		return 40
	case 2:
		return 120
	case 3:
		return 400
	default:
		return 2000
	}
}

func grep(ctx context.Context, cwd, query string) ([]pickerItem, bool, error) {
	if strings.TrimSpace(query) == "" {
		return nil, false, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	command := exec.CommandContext(ctx, "rg", "--json", "--smart-case", "--", query, ".")
	command.Dir = cwd
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := command.Start(); err != nil {
		return nil, false, err
	}
	decoder := json.NewDecoder(output)
	limit := grepLimit(query)
	var results []pickerItem
	for {
		var event struct {
			Type string
			Data struct {
				Path       rgText
				Lines      rgText
				Line       int `json:"line_number"`
				Submatches []struct{ Start int }
			}
		}
		if err = decoder.Decode(&event); err != nil {
			break
		}
		if event.Type != "match" {
			continue
		}
		name := filepath.Clean(event.Data.Path.value())
		text := strings.TrimRight(event.Data.Lines.value(), "\r\n")
		for _, match := range event.Data.Submatches {
			if len(results) == limit {
				cancel()
				_ = command.Wait()
				return results, true, nil
			}
			location := grepLocation{filepath.Join(cwd, name), event.Data.Line, match.Start + 1, text}
			results = append(results, pickerItem{
				Path: location.Filename, Location: location,
				Label: fmt.Sprintf("%s:%d:%d  %s", name, location.Line, location.Column, text),
			})
		}
	}
	if !errors.Is(err, io.EOF) {
		cancel()
		_ = command.Wait()
		return nil, false, err
	}
	if err := command.Wait(); err != nil {
		var status *exec.ExitError
		if len(bytes.TrimSpace(stderr.Bytes())) != 0 {
			return nil, false, fmt.Errorf("rg: %s", strings.TrimSpace(stderr.String()))
		}
		if !errors.As(err, &status) || status.ExitCode() != 1 {
			return nil, false, err
		}
	}
	return results, false, nil
}
