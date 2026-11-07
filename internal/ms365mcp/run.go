package ms365mcp

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

const maxCaptured = 64 << 10

// helperKeep are the host variables a helper (npm, or the server signing in)
// needs to find its tools, the user's profile and the desktop that owns the
// system browser. Provider and secret variables never cross.
var helperKeep = map[string]bool{
	"PATH": true, "HOME": true, "LANG": true, "TMPDIR": true, "DISPLAY": true, "WAYLAND_DISPLAY": true,
	"XDG_RUNTIME_DIR": true, "XDG_SESSION_TYPE": true, "XDG_CURRENT_DESKTOP": true, "XDG_CONFIG_HOME": true,
	"DBUS_SESSION_BUS_ADDRESS": true, "BROWSER": true, "SSH_CONNECTION": true, "SSH_CLIENT": true, "SSH_TTY": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true,
	"SYSTEMROOT": true, "SYSTEMDRIVE": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true, "TEMP": true, "TMP": true,
	"PROGRAMFILES": true, "PROGRAMFILES(X86)": true, "PROGRAMDATA": true, "USERNAME": true, "HOMEDRIVE": true, "HOMEPATH": true,
}

func helperEnv(extra ...string) []string {
	var out []string
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if ok && helperKeep[strings.ToUpper(name)] {
			out = append(out, entry)
		}
	}
	return append(out, extra...)
}

// capped keeps the first maxCaptured bytes of a helper stream and records when it had to drop the rest, so a
// cause built from the capture can say it is partial (implementation directive 7: report a reached bound).
type capped struct {
	buf  bytes.Buffer
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := maxCaptured - c.buf.Len()
	if room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	if len(p) > max(room, 0) {
		c.over = true
	}
	return len(p), nil
}

type childResult struct {
	stdout, stderr string
	truncated      bool // either stream passed maxCaptured; the capture is its first maxCaptured bytes
	exit           int
	duration       time.Duration
	err            error // start failure or context end; nil when the process exited
}

// runChild runs one helper to completion with a bounded capture. Callers must
// not log stdout or stderr: a sign-in's output may carry an authorize URL.
func runChild(ctx context.Context, dir, executable string, args []string, env []string) childResult {
	var out, errOut capped
	command := procspawn.CommandContext(ctx, executable, args...)
	command.Dir, command.Env, command.Stdout, command.Stderr = dir, env, &out, &errOut
	hide(command)
	started := time.Now()
	err := command.Run()
	result := childResult{stdout: out.buf.String(), stderr: errOut.buf.String(), duration: time.Since(started), truncated: out.over || errOut.over}
	if err != nil {
		if exit := exitCode(err); exit >= 0 {
			result.exit = exit
		} else {
			result.err, result.exit = err, -1
		}
	}
	return result
}

var (
	jwtPattern  = regexp.MustCompile(`[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)
	codePattern = regexp.MustCompile(`(?i)(code|state|token|secret|password)=[^&\s"']+`)
	aadsts      = regexp.MustCompile(`AADSTS\d{4,7}`)
)

// redactLine keeps one short line of output for a cause with every token-,
// code- and state-shaped value removed.
func redactLine(text string) string {
	text = jwtPattern.ReplaceAllString(text, "[redacted]")
	text = codePattern.ReplaceAllString(text, "$1=[redacted]")
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 200 {
		text = text[:200] + "..."
	}
	return text
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

// overflowNote is appended to a cause built from the capture when a stream passed maxCaptured.
func (r childResult) overflowNote() string {
	if !r.truncated {
		return ""
	}
	return " (helper output exceeded 64 KiB; this cause comes from its first 64 KiB)"
}
