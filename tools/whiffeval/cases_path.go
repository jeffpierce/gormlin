package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// The labeled cases quote Jeff's own prompts and Palace memories, so they stay
// on this machine and out of the repository (jeff:222, 2026-12-01 17:51 PT:
// 'It should stay local'). -cases names the file; by default it is
// %LOCALAPPDATA%\gormlin\whiffeval\cases.json on Windows and
// $XDG_DATA_HOME/gormlin/whiffeval/cases.json (~/.local/share when unset)
// elsewhere. tool_call_cases.json beside this file is the exception: tool calls
// and memory ids only, no quotes (-cases tools/whiffeval/tool_call_cases.json).
func defaultCasesPath() string {
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return filepath.Join(dir, "gormlin", "whiffeval", "cases.json")
		}
	}
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".local", "share")
		}
	}
	return filepath.Join(dir, "gormlin", "whiffeval", "cases.json")
}

// readCases reads the cases file, naming the path and where it should live
// when it is missing.
func readCases(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no labeled cases at %s: the cases stay local and are not in the repository; put cases.json there or pass -cases <path>", path)
	}
	if err != nil {
		return nil, fmt.Errorf("read labeled cases %s: %w", path, err)
	}
	return raw, nil
}
