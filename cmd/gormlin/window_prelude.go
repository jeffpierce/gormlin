package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/assets"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// artifactsFolder is the folder the shell maps as the artifacts virtual host.
// The tool registry (toolwiring.go) puts artifacts in the same place.
func artifactsFolder(dataRoot string) string { return filepath.Join(dataRoot, "artifacts") }

// windowPrelude is the part of window startup that needs only the data root:
// the packaged assets and the native CEF window with its hidden Browser view
// and page channel. Boot starts it beside the store stages (boot_parallel.go),
// so the window exists while the stores load. The page itself is not loaded
// here: NavigateCEFShell stays in runWindow, after the startup session has
// installed the handlers that retain the page's first requests.
//
// The fields below done are written by the prelude goroutine once and are read
// only after <-done, which is how runWindow (or abandon) joins it.
type windowPrelude struct {
	ctx     context.Context
	cancel  context.CancelCauseFunc
	started time.Time
	done    chan struct{}
	log     *slog.Logger

	folder, hash string
	artifactsDir string
	objects      *objects.Store
	sh           *shell.Shell // non-nil as soon as the native window exists, even when a later step failed
	host         *cef.Host
	shellHandle  cef.Handle
	initialURL   string
	failStage    string // the window-* stage runWindow reports; "" when err is nil
	err          error
}

// startBootWindowPrelude starts the prelude for a windowed launch whose engine is
// present; it returns nil for headless launches and a missing engine, which
// never create a window.
func startBootWindowPrelude(ctx context.Context, flags cliFlags, gate Gate, authority *config.Authority, log *slog.Logger) *windowPrelude {
	if flags.noWindow || flags.dumpTranscript || gate.EngineMissing {
		return nil
	}
	return startWindowPrelude(ctx, windowDeps{cfg: authority.Current().Config, autorunStage: flags.autorunStage}, log)
}

// abandonBootWindowPrelude releases the prelude's window when boot fails before
// runWindow adopts it, and says so if the release itself failed.
func abandonBootWindowPrelude(p *windowPrelude, log *slog.Logger) {
	if err := p.abandon(); err != nil {
		log.Error("window prelude cleanup failed", "module", "cli", "receipt", true,
			"cause", err.Error(), "effect", "native_window_resources_retained_until_exit")
	}
}

// startWindowPrelude starts the prelude goroutine. The context mirrors the one
// runWindow always derived: independent of the run deadline and of an interrupt
// (a quit is handled by the window lifetime), cancelled when runWindow returns.
func startWindowPrelude(boot context.Context, d windowDeps, log *slog.Logger) *windowPrelude {
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(boot))
	p := &windowPrelude{ctx: ctx, cancel: cancel, started: time.Now(), done: make(chan struct{}), log: log}
	startedAt := bootClock.sinceProcessStart()
	go func() {
		defer close(p.done)
		p.run(d)
		logBootSpan(log, "window-prelude-ready", startedAt, p.started, p.err, "failed_stage", p.failStage)
	}()
	return p
}

func (p *windowPrelude) run(d windowDeps) {
	log := p.log
	folder, hash, err := assets.Materialize(p.ctx, d.cfg.DataRoot, log)
	if err != nil {
		p.failStage, p.err = "window-assets", err
		return
	}
	p.folder, p.hash = folder, hash
	log.Info("window receipt", "module", "cli", "receipt", true, "stage", "assets-materialize",
		"folder", folder, "hash", hash, "build_version", assets.BuildVersion)
	p.artifactsDir = artifactsFolder(d.cfg.DataRoot)
	if err := os.MkdirAll(p.artifactsDir, 0o700); err != nil {
		p.failStage, p.err = "window-tools", fmt.Errorf("tools: create artifact store: %w", err)
		return
	}
	if p.objects, err = openImageObjects(d.cfg.DataRoot); err != nil {
		p.failStage, p.err = "window-objects", err
		return
	}
	// The shell owns the packaged app document. BrowserHomepage belongs to its
	// separate CEF Browser child and never replaces this shell origin.
	p.initialURL = cef.ShellURL + autorunQuery(d)
	cefLogPath := filepath.Join(d.cfg.DataRoot, "logs", "cef.log")
	rotateCEFLog(log, cefLogPath) // CEF truncates log_file on open; keep the previous run's.
	p.sh, err = shell.StartCEFWindow(p.ctx, shell.Options{
		ArtifactsHost: artifactsVirtualHost, ArtifactsFolder: p.artifactsDir, ObjectsFolder: p.objects.Root,
		BrowserCachePath: filepath.Join(d.cfg.DataRoot, "browser"),
		BrowserLogPath:   cefLogPath,
		WindowStatePath:  filepath.Join(d.cfg.DataRoot, "window-layout.json"),
		Title:            "Gormlin " + assets.BuildVersion,
	})
	if err != nil {
		recordWindowStartupFailure(log, "window-shell-start", err)
		p.failStage, p.err = "window-shell-start", err
		return
	}
	var handle cef.Handle
	p.host, handle, err = p.sh.AttachCEFShell(p.ctx, log, p.initialURL)
	attachStage := "window-shell-attach"
	if err == nil {
		attachStage = "window-page-channel"
		err = p.sh.AttachCEFPageChannel()
	}
	if err != nil {
		recordWindowStartupFailure(log, attachStage, err)
		stopCtx, stop := context.WithTimeout(context.Background(), windowCloseTimeout)
		_ = p.sh.Stop(stopCtx)
		stop()
		p.failStage, p.err = "window-shell-attach", err
		return
	}
	p.shellHandle = handle
	log.Info("window receipt", "module", "cli", "receipt", true, "stage", "shell-start",
		"renderer", "cef", "shell_handle", handle, "content_folder", folder,
		"initial_url", shell.RedactNavigationURL(p.initialURL))
}

// join waits for the prelude and says how long runWindow had to wait for it.
func (p *windowPrelude) join() {
	waited := time.Now()
	<-p.done
	p.log.Info("boot stage timing", "module", "cli", "receipt", true, "stage", "window-prelude-join",
		"elapsed_ms", time.Since(waited).Milliseconds(), "elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
}

// abandon is for a boot that fails before runWindow adopts the prelude: it
// waits for the prelude to finish, then releases the native window the same
// way runWindow's own teardown does, so a failed boot never leaves a window
// behind. The returned error is the cleanup's, already logged by its owner.
func (p *windowPrelude) abandon() error {
	if p == nil {
		return nil
	}
	<-p.done
	p.cancel(errors.New("boot failed before the window was adopted"))
	if p.sh == nil {
		return nil
	}
	return retainWindowNativeOwner(p.sh, p.log)
}
