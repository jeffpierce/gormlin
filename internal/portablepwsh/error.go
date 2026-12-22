//go:build windows

package portablepwsh

import (
	"errors"
	"fmt"
	"net/url"
)

// ErrCode is the code the exec tool uses for a runtime that cannot be had.
const ErrCode = "ERR-TOOL-RUNTIME-UNRESOLVED"

// Stage names the step an install stopped at.
type Stage string

const (
	StagePlatform Stage = "platform"
	StageFolder   Stage = "folder"
	StageDownload Stage = "download"
	StageVerify   Stage = "verify"
	StageExtract  Stage = "extract"
	StageHook     Stage = "startup_hook"
	StagePublish  Stage = "publish"
	StageRegistry Stage = "registry"
)

// Error says why there is no usable PowerShell and what to do about it.
type Error struct {
	Version string
	Stage   Stage
	Cause   error
	Action  string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: the command was not run: Project commands use Gormlin's own PowerShell %s and it is not available (%s: %v). %s No other PowerShell is used instead.",
		ErrCode, e.Version, e.Stage, e.Cause, e.Action)
}

func (e *Error) Unwrap() error { return e.Cause }

var actions = map[Stage]string{
	StagePlatform: "Use runtime cmd, or run Gormlin on x64 or arm64 Windows.",
	StageFolder:   "Check that the folder can be written and the disk has 500 MB free, then run the command again.",
	StageDownload: "Check that this computer can reach github.com and has 500 MB of free disk, then run the command again.",
	StageVerify:   "Something changed the file on the way (a proxy or a security product can); run the command again on a direct connection.",
	StageExtract:  "Check that the disk has 500 MB free, then run the command again.",
	StageHook:     "A security product may be blocking the new PowerShell; allow it, then run the command again.",
	StagePublish:  "Close programs that use the install folder, then run the command again.",
	StageRegistry: "Check that this account can write HKEY_CURRENT_USER\\Software, then run the command again.",
}

func (m *Manager) failure(stage Stage, cause error) *Error {
	return &Error{Version: m.release.Version, Stage: stage, Cause: withoutURL(cause), Action: actions[stage]}
}

// withoutURL drops the address from an HTTP client error: GitHub redirects a
// download to an address that carries a signed query.
func withoutURL(err error) error {
	var u *url.Error
	if !errors.As(err, &u) {
		return err
	}
	host := "the server"
	if parsed, parseErr := url.Parse(u.URL); parseErr == nil && parsed.Host != "" {
		host = parsed.Host
	}
	return fmt.Errorf("%s %s: %w", u.Op, host, u.Err)
}
