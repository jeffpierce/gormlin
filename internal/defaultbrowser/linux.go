//go:build linux

package defaultbrowser

// Linux registration is a freedesktop.org Desktop Entry that declares the
// browser MIME types, and the default is the desktop's own preference store:
//
//	https://specifications.freedesktop.org/desktop-entry-spec/latest/  (Exec quoting, %u, MimeType)
//	https://specifications.freedesktop.org/mime-apps-spec/latest/      (mimeapps.list)
//	https://portland.freedesktop.org/doc/xdg-settings.html            (xdg-settings get/set default-web-browser)
//
// The file lives in $XDG_DATA_HOME/applications (default ~/.local/share), so it
// needs no root and a packaged install can ship the same file system-wide.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const toolDeadline = 8 * time.Second

// setDeadline bounds a change: xdg-settings on GNOME-family desktops sleeps 4 s
// after each local .desktop MimeType it has to add (about and unknown, which
// Gormlin does not declare), so a first set legitimately takes over 8 s.
const setDeadline = 30 * time.Second

// about and unknown are declared because xdg-settings on GNOME-family desktops
// requires them in the local .desktop and rewrites the file (sleeping 4 s each)
// when they are missing.
var browserMIME = []string{"x-scheme-handler/http", "x-scheme-handler/https", "text/html", "x-scheme-handler/about", "x-scheme-handler/unknown"}

func desktopID() string { return strings.ToLower(identity()) + ".desktop" }

func applicationsDir() (string, error) {
	if base := os.Getenv("XDG_DATA_HOME"); base != "" {
		return filepath.Join(base, "applications"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "applications"), nil
}

// execQuote quotes one Exec argument as the Desktop Entry spec requires:
// double quotes, with backslash, quote, backtick and dollar escaped, and a
// literal percent doubled so it is not read as a field code.
//
// An argument with no reserved character is written bare: the spec only requires
// quoting for those, and xdg-open's generic fallback (no desktop environment
// detected) cannot run an Exec whose program is quoted, so a plain path must not be.
func execQuote(arg string) string {
	if !strings.ContainsAny(arg, " \t\n\"'\\><~|&;$*?#()`") {
		return strings.ReplaceAll(arg, "%", "%%")
	}
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range arg {
		switch r {
		case '\\':
			out.WriteString(`\\\\`) // the spec: a literal backslash in a quoted argument is four
		case '"', '`', '$':
			out.WriteString(`\\`)
			out.WriteRune(r)
		case '%':
			out.WriteString("%%")
		default:
			out.WriteRune(r)
		}
	}
	out.WriteByte('"')
	return out.String()
}

func desktopEntry(executable, dataRoot string) string {
	cmdline := execQuote(executable)
	if root := strings.TrimSpace(dataRoot); root != "" {
		cmdline += " " + execQuote("--data-root="+root)
	}
	cmdline += " %u"
	return "[Desktop Entry]\nVersion=1.0\nType=Application\nName=Gormlin\nGenericName=Web Browser\n" +
		"Comment=An agent workbench with a built-in web browser\nExec=" + cmdline + "\nIcon=gormlin\n" +
		"Terminal=false\nStartupNotify=true\nCategories=Network;WebBrowser;\nMimeType=" +
		strings.Join(browserMIME, ";") + ";\nStartupWMClass=gormlin\n"
}

// Register writes the .desktop file when it differs and refreshes the desktop
// MIME cache with update-desktop-database when that tool exists.
func Register(executable, dataRoot string) (Registration, error) {
	if strings.TrimSpace(executable) == "" {
		return Registration{}, errors.New("defaultbrowser: registration needs this host's executable path")
	}
	dir, err := applicationsDir()
	if err != nil {
		return Registration{}, fmt.Errorf("defaultbrowser: resolve applications dir: %w", err)
	}
	path := filepath.Join(dir, desktopID())
	form := "bare"
	if strings.HasPrefix(execQuote(executable), "\"") {
		form = "quoted"
	}
	out := Registration{Where: path, Detail: "exec_program_path=" + form}
	want := []byte(desktopEntry(executable, dataRoot))
	if have, readErr := os.ReadFile(path); readErr == nil && bytes.Equal(have, want) {
		return out, nil
	}
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return out, fmt.Errorf("defaultbrowser: create %s: %w", dir, err)
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, want, 0o644); err != nil {
		return out, fmt.Errorf("defaultbrowser: write %s: %w", tmp, err)
	}
	if err = os.Rename(tmp, path); err != nil {
		return out, fmt.Errorf("defaultbrowser: install %s: %w", path, err)
	}
	out.Changed = true
	if tool, lookErr := exec.LookPath("update-desktop-database"); lookErr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), toolDeadline)
		defer cancel()
		_ = exec.CommandContext(ctx, tool, dir).Run() // a stale cache only delays the menu entry
	}
	return out, nil
}

// Unregister removes the .desktop file. A missing file is not an error.
func Unregister() error {
	dir, err := applicationsDir()
	if err != nil {
		return err
	}
	if err = os.Remove(filepath.Join(dir, desktopID())); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Read observes the .desktop file and asks the desktop's tool who the default is.
func Read(ctx context.Context) State {
	state := newState("linux", seam.DefaultBrowserDirect)
	if err := ctxErr(ctx); err != nil {
		state.Cause = err.Error()
		return state
	}
	if dir, err := applicationsDir(); err == nil {
		_, statErr := os.Stat(filepath.Join(dir, desktopID()))
		state.Registered = statErr == nil
		if state.Registered && quotedExecWithoutDesktop(filepath.Join(dir, desktopID())) {
			state.Cause = quotedExecNote
		}
	}
	handler, err := currentHandler(ctx)
	if err != nil {
		state.Cause = strings.TrimSpace(state.Cause + " " + err.Error())
		return state
	}
	state.IsDefault = state.Registered && handler == desktopID()
	name, err := desktopName(handler)
	if err != nil {
		state.Cause = strings.TrimSpace(state.Cause + " default_browser_unnamed: " + err.Error())
	}
	state.Handler = name
	return state
}

// desktopName is the Name= the desktop shows for a desktop file ID, read from
// the first data directory that holds it, in the XDG Base Directory order
// ($XDG_DATA_HOME, then $XDG_DATA_DIRS, default /usr/local/share:/usr/share).
// IDs that map to subdirectories (vendor-app.desktop as vendor/app.desktop)
// are not searched; such a handler is reported unnamed.
func desktopName(id string) (string, error) {
	if id == "" || strings.ContainsRune(id, filepath.Separator) {
		return "", fmt.Errorf("desktop file ID %q is not a file name", id)
	}
	dirs := []string{}
	if home, err := applicationsDir(); err == nil {
		dirs = append(dirs, home)
	}
	data := os.Getenv("XDG_DATA_DIRS")
	if data == "" {
		data = "/usr/local/share:/usr/share"
	}
	for _, base := range filepath.SplitList(data) {
		dirs = append(dirs, filepath.Join(base, "applications"))
	}
	for _, dir := range dirs {
		body, err := os.ReadFile(filepath.Join(dir, id))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		group := ""
		for _, line := range strings.Split(string(body), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				group = line
			} else if name, ok := strings.CutPrefix(line, "Name="); ok && group == "[Desktop Entry]" {
				return name, nil
			}
		}
		return "", fmt.Errorf("%s has no Name in [Desktop Entry]", filepath.Join(dir, id))
	}
	return "", fmt.Errorf("desktop file %s not found in %v", id, dirs)
}

// currentHandler asks the one tool the declared desktop selects (see chooseTool);
// its failure is the answer, with its cause.
func currentHandler(ctx context.Context) (string, error) {
	desktop, tool := chooseTool()
	out, err := readVia(ctx, tool)
	logTool(ctx, "read", desktop, tool, err, out)
	if err != nil {
		return "", fmt.Errorf("default_browser_unreadable: %w", err)
	}
	if out == "" {
		err = fmt.Errorf("%s reported no default browser", tool)
		return "", fmt.Errorf("default_browser_unreadable: %w", err)
	}
	return out, nil
}

// MakeDefault sets the default through the tool the declared desktop selects,
// then reads the result back: success is what the desktop reports, not what the
// tool's exit status implied. A set failure is the result; no other tool runs.
func MakeDefault(ctx context.Context) (string, error) {
	if state := Read(ctx); state.IsDefault {
		return OutcomeAlreadyDefault, nil
	} else if !state.Registered {
		return "", errors.New("defaultbrowser: Gormlin is not registered as a browser yet")
	}
	desktop, tool := chooseTool()
	setErr := setVia(ctx, tool)
	logTool(ctx, "set", desktop, tool, setErr, "")
	if setErr != nil {
		return "", fmt.Errorf("defaultbrowser: %w", setErr)
	}
	if state := Read(ctx); !state.IsDefault {
		return "", fmt.Errorf("defaultbrowser: the desktop still reports %q as the default browser", state.Handler)
	}
	return OutcomeSet, nil
}

func run(ctx context.Context, tool string, args ...string) (string, error) {
	return runWithin(ctx, toolDeadline, tool, args...)
}

func runWithin(ctx context.Context, deadline time.Duration, tool string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s", tool, err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// quotedExecNote is the Admin cause when the written entry has a quoted program
// path (an install path with a space) and no desktop environment is detected:
// xdg-open's generic fallback cannot launch that form. Desktop environments
// that follow the Desktop Entry spec can.
const quotedExecNote = "exec_path_quoted: the install path contains a space; xdg-open without a desktop environment cannot launch it, so links may not reach Gormlin"

func quotedExecWithoutDesktop(path string) bool {
	if os.Getenv("XDG_CURRENT_DESKTOP") != "" {
		return false
	}
	have, err := os.ReadFile(path)
	return err == nil && bytes.Contains(have, []byte("\nExec=\""))
}
