package applink

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	queryTimeout     = 3 * time.Second
	openTimeout      = 10 * time.Second
	desktopReadLimit = 64 << 10
	openOutputLimit  = 256
)

// handler asks xdg-mime for the desktop file registered for scheme and reads
// the Name= of that desktop entry.
func handler(scheme string) (app string, found bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "xdg-mime", "query", "default", "x-scheme-handler/"+scheme).Output()
	if err != nil {
		return "", false, fmt.Errorf("applink: xdg-mime query for %q: %w", scheme, err)
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return "", false, nil
	}
	name, err := desktopName(id)
	if err != nil {
		return "", false, err
	}
	return name, true, nil
}

// desktopName returns the Name= of the first desktop file called id found in
// the XDG application directories, or id without its .desktop suffix when that
// file has no Name=.
func desktopName(id string) (string, error) {
	path := findDesktopFile(id)
	if path == "" {
		return strings.TrimSuffix(id, ".desktop"), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("applink: open %s: %w", path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, desktopReadLimit))
	if err != nil {
		return "", fmt.Errorf("applink: read %s: %w", path, err)
	}
	if name := entryName(string(data)); name != "" {
		return name, nil
	}
	return strings.TrimSuffix(id, ".desktop"), nil
}

// findDesktopFile returns the path of id in $XDG_DATA_HOME/applications and then
// each $XDG_DATA_DIRS/applications, or "" when none exists.
func findDesktopFile(id string) string {
	home := os.Getenv("XDG_DATA_HOME")
	if home == "" {
		if userHome, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(userHome, ".local", "share")
		}
	}
	dirs := []string{home}
	dataDirs := os.Getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(dataDirs)...)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		path := filepath.Join(dir, "applications", id)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// entryName returns the Name= value inside the [Desktop Entry] group of data.
func entryName(data string) string {
	inEntry := false
	scanner := bufio.NewScanner(strings.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if inEntry && strings.HasPrefix(line, "Name=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "Name="))
		}
	}
	return ""
}

// open hands rawURL to xdg-open.
func open(rawURL string) error {
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "xdg-open", rawURL).CombinedOutput()
	if err != nil {
		text := string(out)
		if len(text) > openOutputLimit {
			text = text[:openOutputLimit]
		}
		return fmt.Errorf("applink: xdg-open: %w: %s", err, strings.TrimSpace(text))
	}
	return nil
}
