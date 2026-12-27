package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// startAfterPublish starts everything that was taken off the path to the first
// painted chat. The page has just been told the host is ready (postNormal), so
// these only compete with the chat for disk and CPU after it can paint:
//
//   - the browser's paint gate starts its timeout, and the browser's phase B
//     (restore_tabs, initial_navigation, ready) waits on it (browser_startup_deferred.go);
//   - the jobs index and the full child assignments load (cmd/gormlin/boot_background.go);
//   - the review history loads (cmd/gormlin/review_load.go);
//   - the job-result recovery pass reads the parent transcripts of finished jobs
//     (jobcomposition.go);
//   - the native toast, taskbar badge and Discord alert deliveries prime and start
//     (alerts_start.go);
//   - the Palace index's boot recovery scan, which decodes every Palace file
//     (palace_index_recovery; internal/palace/index_resume_boot.go).
//   - the storage cleanup's scheduled passes (first one a few minutes in, then hourly;
//     storage_sweep.go).
//   - the archive month mover, which files what earlier versions archived flat into
//     month folders (archive_months.go).
//
// To add more, call w.afterPublishTask(name, fn): it tracks the goroutine with
// the window's workers and logs how long it took, so the next boot's log says
// what ran after the chat and for how long.
//
// The pumps that wait on publishedCh (dagcontrol, workexecution, the goal check-in
// loop, recoverGoalContinuations) are not started here: they still start when
// the whole composition has published. Each goroutine logs its own outcome.
func (w *windowStartup) startAfterPublish(normal *windowNormal, c *normalComposition) {
	if gate := normal.browser.startupState.paint; gate != nil {
		gate.Arm()
	}
	w.log.Info("window after-publish work started", "module", "cli",
		"browser_phase_b_deferred", normal.browser.startupDeferred(),
		"conversation_id", string(w.d.standing.ConversationID),
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	if normal.browser.startupDeferred() {
		w.workers.Add(1)
		go func() {
			defer w.workers.Done()
			normal.browser.runDeferredStartup(w.ctx)
			// Phase B cleared its held flag only when it finished; the probe
			// needs the browser past restore/navigation, so it follows here.
			if !normal.browser.startupDeferred() {
				w.runNativeTabProbe(w.ctx, normal)
			}
		}()
	} else {
		w.afterPublishTask("native_tab_probe", func() { w.runNativeTabProbe(w.ctx, normal) })
	}
	w.startBootBackground() // jobs index + full child assignments (boot_background.go)
	// nil keeps the worktree age policy off (worktree_sweep.go)
	var storageSettings seam.StorageSettingsReader
	if c.d.configAuthority != nil {
		storageSettings = c.d.configAuthority
	}
	startReviewLoad(w.log, normal.review, w.ctx, w.dagStore, storageSettings)
	if c.jobResults != nil {
		w.workers.Add(1)
		go func() {
			defer w.workers.Done()
			recoverCommandJobResults(w.ctx, c.jobResults, w.log)
		}()
	}
	w.afterPublishTask("alert_deliveries", func() { c.toastDelivery.startAfterPublish(w.ctx, w.log) })
	if normal.palaceIndex != nil {
		w.afterPublishTask("palace_index_recovery", normal.palaceIndex.RecoverAtBoot) // settles runs a previous owner left live; logs reconcile_ms/resume_ms/auto_scan_ms
	}
	w.startStorageSweep(c)      // storage cleanup: first pass a few minutes from now, then hourly (storage_sweep.go)
	w.startArchiveMonthMover(c) // files flat archived jobs and chats into month folders (archive_months.go)
}

// nativeTabProbeTimeout bounds the witness probe's install plus its one tab,
// so a hung Chrome step cannot hold a window worker past this budget.
const nativeTabProbeTimeout = 45 * time.Second

// nativeTabProbeInputs reads the two variables the witness runner sets and
// checks each names its exact thing: an absolute extension folder, and this
// run's own loopback tab URL (http://127.0.0.1:<port>/native/<32 hex>/A). A
// cause is returned for a value the probe refuses; empty cause with an empty
// folder means the probe was not requested at all.
func nativeTabProbeInputs() (folder, rawURL, cause string) {
	folder, rawURL = os.Getenv("GORMLIN_TAB_FIXTURE"), os.Getenv("GORMLIN_TAB_URL")
	if folder == "" && rawURL == "" {
		return "", "", ""
	}
	if folder == "" || rawURL == "" {
		return folder, rawURL, "GORMLIN_TAB_FIXTURE and GORMLIN_TAB_URL must both be set"
	}
	if !filepath.IsAbs(folder) {
		return folder, rawURL, "GORMLIN_TAB_FIXTURE is not an absolute path"
	}
	if !nativeTabProbeURL(rawURL) {
		return folder, rawURL, "GORMLIN_TAB_URL is not http://127.0.0.1:<port>/native/<32 lowercase hex>/A"
	}
	return folder, rawURL, ""
}

// nativeTabProbeURL accepts only the witness server's own A-page address, so
// a stray variable cannot make the running app navigate anywhere else.
func nativeTabProbeURL(raw string) bool {
	// Match the raw address: decoding or trimming would accept aliases that
	// neither the server nor the CEF load tag recognizes.
	match := regexp.MustCompile(`^http://127\.0\.0\.1:([1-9][0-9]{0,4})/native/[0-9a-f]{32}/A$`).FindStringSubmatch(raw)
	if match == nil {
		return false
	}
	_, err := strconv.ParseUint(match[1], 10, 16)
	return err == nil
}

// runNativeTabProbe answers one feasibility question from inside the shipped
// app: can an extension's tabs.create target the same embedded Chrome child
// without replacing either browser? With both variables unset it does
// nothing, so ordinary Home startup is untouched. When they are set it
// installs the witness extension through the composed authority and asks for
// tab A once, logging each stage with its own receipt. The caller runs it off
// the UI thread, after the browser finished phase B.
func (w *windowStartup) runNativeTabProbe(lifetime context.Context, normal *windowNormal) {
	folder, rawURL, cause := nativeTabProbeInputs()
	if cause == "" && folder == "" {
		return
	}
	started := time.Now()
	receipt := func(stage string, attrs ...any) {
		attrs = append([]any{"module", "browser", "receipt", true, "stage", stage,
			"elapsed_ms", time.Since(started).Milliseconds()}, attrs...)
		w.log.Info("native tab probe", attrs...)
	}
	if cause != "" {
		w.log.Warn("native tab probe refused", "module", "browser", "receipt", true, "cause", cause,
			"fixture", folder, "url", rawURL, "effect", "ordinary startup continues without the probe")
		return
	}
	receipt("input", "fixture", folder, "url", rawURL)
	if lifetime == nil || lifetime.Err() != nil {
		w.log.Warn("native tab probe skipped", "module", "browser", "receipt", true, "cause", "window is closing",
			"effect", "no witness extension installed and no witness tab created")
		return
	}
	if normal == nil || normal.browser == nil {
		w.log.Warn("native tab probe skipped", "module", "browser", "receipt", true, "cause", "browser is not composed",
			"effect", "no witness tab created")
		return
	}
	authority := normal.deps.BrowserExtensions
	if authority == nil {
		w.log.Warn("native tab probe skipped", "module", "browser", "receipt", true,
			"cause", "the browser extension system is not connected", "effect", "no witness tab created")
		return
	}
	// The runner's proof of embedding is that both tagged loads sit directly
	// under this exact window; zero means the shell exposed no handle.
	var shellHWND uintptr
	if w.sh != nil {
		shellHWND = w.sh.HWND()
	}
	receipt("shell", "shell_hwnd", strconv.FormatUint(uint64(shellHWND), 10))
	ctx, cancel := context.WithTimeout(lifetime, nativeTabProbeTimeout)
	defer cancel()
	installed, err := authority.InstallExtensionFolder(ctx, folder)
	if err != nil {
		w.log.Warn("native tab probe stopped", "module", "browser", "receipt", true, "stage", "install",
			"cause", err.Error(), "elapsed_ms", time.Since(started).Milliseconds(),
			"effect", "no witness tab created")
		return
	}
	receipt("install", "extension_id", installed.ID, "extension_state", string(installed.State), "managed", installed.Managed)
	tabID, err := normal.browser.createTab(ctx, rawURL, false)
	if err != nil {
		w.log.Warn("native tab probe stopped", "module", "browser", "receipt", true, "stage", "create",
			"tab_id", tabID, "extension_id", installed.ID, "cause", err.Error(),
			"elapsed_ms", time.Since(started).Milliseconds(), "effect", "witness cannot answer the tab-target question")
		return
	}
	receipt("create", "tab_id", tabID, "extension_id", installed.ID)
}

// afterPublishTask runs fn on its own goroutine, owned by the window's workers,
// and logs its elapsed time.
func (w *windowStartup) afterPublishTask(name string, fn func()) {
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		started := time.Now()
		fn()
		w.log.Info("window after-publish task done", "module", "cli", "task", name,
			"elapsed_ms", time.Since(started).Milliseconds(),
			"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	}()
}
