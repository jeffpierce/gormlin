// runCEFProcessGate MUST be the first statement in main. Nothing — no flag
// parsing, configuration, homes, shell, logging setup, or signal context — may
// run before it. CEF renderer, GPU, and utility subprocesses re-execute this
// same gormlin.exe, so CEF must see the original argv before the host consumes
// or changes anything.
// Linux CEF children first enter a native constructor before Go runtime threads
// start. Only a static-TLS loader retry may reach this Go gate in those children;
// they must exit through CEF or a loader failure, never ordinary application boot.
package main

import (
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/browser/capture"
	"github.com/jeffpierce/gormlin/internal/jobguard"
	"github.com/jeffpierce/gormlin/internal/nativeui"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	cefReleaseDirEnv            = "GORMLIN_CEF_DIR"
	ErrCodeBrowserEngineMissing = "ERR-BROWSER-ENGINE-MISSING"
)

// EngineMissing means the CEF release cannot
// load. The window is a CEF host, so the windowed boot stops with
// ERR-BROWSER-ENGINE-MISSING; headless modes (--no-window, --dump-transcript)
// still run.
type Gate struct {
	ReleaseDir    string
	EngineMissing bool
	Reason        string
}

// Receipt returns slog attributes for the join's durable cli receipt.
func (g Gate) Receipt() []any {
	return []any{
		seam.LogKeyModule, string(seam.ModuleCLI),
		"receipt", true,
		"stage", "cef-gate",
		"release_dir", g.ReleaseDir,
		"engine_missing", g.EngineMissing,
		"reason", g.Reason,
	}
}

// ErrBrowserEngineMissing reports that the CEF release cannot provide
// the platform CEF library. Cause is retained for errors.Is/errors.As; Error remains an
// operator-safe, typed summary for the boot log.
type ErrBrowserEngineMissing struct {
	Code       string
	ReleaseDir string
	Reason     string
	Cause      error
}

func (e *ErrBrowserEngineMissing) Error() string {
	if e == nil {
		return ErrCodeBrowserEngineMissing
	}
	code := e.Code
	if code == "" {
		code = ErrCodeBrowserEngineMissing
	}
	if e.Reason == "" {
		return code
	}
	return fmt.Sprintf("%s: %s", code, e.Reason)
}

func (e *ErrBrowserEngineMissing) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// runCEFProcessGate performs the process gate before normal application boot.
// The packaged default is platform-specific. A non-empty GORMLIN_CEF_DIR
// explicitly overrides that default. A missing or unusable CEF library is
// reported to boot: headless work may proceed, while a windowed launch fails
// before creating the CEF-owned shell.
//
// Bootstrap returns -1 for the browser process and a non-negative subprocess
// exit code after CEF has handled renderer/gpu/utility process startup. The
// latter path exits immediately: no application initialization may run in a
// CEF child.
func runCEFProcessGate() (Gate, error, *int) {
	lockCEFMainThread()
	if handled, code := computerUseWorkerMain(os.Args[1:], os.Stdout, os.Stderr); handled {
		return Gate{}, nil, &code
	}
	if handled, code := computerUsePermissionsMain(os.Args[1:], os.Stdout); handled {
		return Gate{}, nil, &code
	}
	// Explicit capture-only process mode: no CEF/config/homes/shell startup.
	// All normal host and CEF child arguments continue through the usual gate.
	if handled, code := capture.WorkerMain(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
		return Gate{}, nil, &code
	}
	if handled, code := nativeui.WorkerMain(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
		return Gate{}, nil, &code
	}
	if handled, code := jobguard.WorkerMain(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
		return Gate{}, nil, &code
	}
	// Classify before any preflight: a CEF child must never fall through into
	// ordinary startup, whichever step fails (cefchild.go).
	child := isCEFChildProcess()
	releaseDir, err := cefReleaseDir()
	if err != nil {
		if child {
			return Gate{}, nil, exitFailedCEFChild("release_dir", err)
		}
		return Gate{}, err, nil
	}

	libcefPath := cefLibraryPath(releaseDir)
	info, err := os.Stat(libcefPath)
	if err == nil && info.IsDir() {
		err = fmt.Errorf("%s is a directory", libcefPath)
	}
	if err != nil {
		if child {
			return Gate{}, nil, exitFailedCEFChild("engine_preflight", err)
		}
		gate, gateErr := missingEngineGate(releaseDir, libcefPath, err)
		return gate, gateErr, nil
	}

	// JOIN: the landed cef.Bootstrap
	// returns (rc, error) -- the cefgate_standin.go seam this file was written
	// against returned a bare int. rc >= 0 is a finished CEF subprocess (exit
	// NOW, unconditionally); an ErrEngineMissing error is returned to boot, where
	// windowed boot stops with ERR-BROWSER-ENGINE-MISSING. Headless modes
	// (--no-window, --dump-transcript) still run.
	rc, bootErr := bootstrapCEF(releaseDir)
	if rc >= 0 {
		return Gate{}, nil, &rc
	}
	if child {
		if bootErr == nil {
			bootErr = fmt.Errorf("cef bootstrap returned %d (browser process) for a process classified as a CEF child", rc)
		}
		return Gate{}, nil, exitFailedCEFChild("bootstrap", bootErr)
	}
	if bootErr != nil {
		gate := Gate{ReleaseDir: releaseDir, EngineMissing: true, Reason: bootErr.Error()}
		return gate, &ErrBrowserEngineMissing{
			Code:       ErrCodeBrowserEngineMissing,
			ReleaseDir: releaseDir,
			Reason:     bootErr.Error(),
			Cause:      bootErr,
		}, nil
	}
	if rc != -1 {
		return Gate{}, fmt.Errorf("cef gate: Bootstrap(%q) returned unexpected code %d", releaseDir, rc), nil
	}
	return Gate{ReleaseDir: releaseDir}, nil, nil
}

func missingEngineGate(releaseDir, libcefPath string, cause error) (Gate, error) {
	reason := fmt.Sprintf("%s is unavailable", libcefPath)
	gate := Gate{
		ReleaseDir:    releaseDir,
		EngineMissing: true,
		Reason:        reason,
	}
	return gate, &ErrBrowserEngineMissing{
		Code:       ErrCodeBrowserEngineMissing,
		ReleaseDir: releaseDir,
		Reason:     reason,
		Cause:      cause,
	}
}

// ## Amendment record (2026-09-24)
// - Replaced cmd/gormlin/cefgate.go:22-23:
//   // Gate is the result of the CEF process gate. EngineMissing is a deliberate
//   // degraded mode: the rest of the application may continue without a browser.
// - Replaced cmd/gormlin/cefgate.go:104-110:
//   // JOIN: the landed cef.Bootstrap returns (rc, error) -- the
//   // cefgate_standin.go seam this file was written against returned a bare
//   // int. rc >= 0 is a finished CEF subprocess (exit NOW, unconditionally);
//   // an ErrEngineMissing error (rc <= -1000) degrades to the same
//   // non-fatal missing-engine gate as an absent libcef.dll, because chat
//   // and non-browser tools must keep working (sibling liveness).
