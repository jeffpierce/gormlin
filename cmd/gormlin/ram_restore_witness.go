package main

// ram_restore_witness.go -- the Go half of the scratch RAM-restore witness
// (contracts/ram-witness.md); inert unless GORMLIN_RAM_DIR is set. Per stage, read-only,
// it proves the selected tab's address, nonce and buffer canaries, then publishes the nonce.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	ramRestoreModule = "ram-witness" // log name; not a product module

	// The child-only environment the arm sets (contracts/ram-witness.md).
	ramRestoreDirEnv    = "GORMLIN_RAM_DIR"
	ramRestoreBaseEnv   = "GORMLIN_RAM_BASE"
	ramRestoreModeEnv   = "GORMLIN_RAM_MODE"
	ramRestoreEagerMode = "eager"

	// Fixed names; the failure file contains only the stage and a literal cause.
	ramRestoreFailureFile   = "failure"
	ramRestoreResultPrefix  = "result-"
	ramRestoreReleasePrefix = "release-"

	ramRestoreBufferBytes  = 8388608 // the page's one 8 MiB buffer...
	ramRestoreCanary       = 73      // ...filled with 73.
	ramRestoreNonceLength  = 32
	ramRestoreSmallFileCap = 256

	// The caller's 55 s budget bounds the loop; these bound one poll and one read.
	ramRestoreOverallBudget = 55 * time.Second
	ramRestoreReadBudget    = 10 * time.Second
	ramRestorePollInterval  = 50 * time.Millisecond
)

// ramRestoreStages is the fixed stage plan: stage S proves tab-<N>.
var ramRestoreStages = [...]int{1, 0, 1, 0}

// ramRestoreEager: a witness directory and the exact eager mode. deferSavedTab returns false first.
func ramRestoreEager() bool {
	return os.Getenv(ramRestoreDirEnv) != "" && os.Getenv(ramRestoreModeEnv) == ramRestoreEagerMode
}

// runRAMRestoreWitness publishes one proved nonce per stage, or the fixed failure token; bounded by its caller.
func (w *windowStartup) runRAMRestoreWitness(ctx context.Context, b *browserWiring) {
	dir := os.Getenv(ramRestoreDirEnv)
	if dir == "" {
		return
	}
	base := os.Getenv(ramRestoreBaseEnv)
	if b == nil || base == "" {
		w.ramRestoreFail(dir, 0, "configuration")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, ramRestoreOverallBudget)
	defer cancel()
	w.ramRestoreNote("ram restore witness started", "stages", len(ramRestoreStages))
	pins := make(map[string]ramRestorePin, len(ramRestoreStages)) // bounded: one per stage
	for stage, index := range ramRestoreStages {
		stageAt := time.Now()
		tabID := "tab-" + strconv.Itoa(index)
		if stage > 0 {
			if err := ramRestoreWaitValue(ctx, filepath.Join(dir, ramRestoreReleasePrefix+strconv.Itoa(stage)), "1"); err != nil {
				w.ramRestoreFail(dir, stage, "release")
				return
			}
			if err := b.switchTab(ctx, tabID); err != nil { // the real human switch, once
				w.ramRestoreFail(dir, stage, "switch")
				return
			}
		}
		known, revisit := pins[tabID]
		var pinned *ramRestorePin
		if revisit {
			pinned = &known
		}
		pin, cause := ramRestoreProve(ctx, b, base, tabID, index, pinned)
		if cause != "" {
			w.ramRestoreFail(dir, stage, cause)
			return
		}
		if err := ramRestorePublish(dir, ramRestoreResultPrefix+strconv.Itoa(stage), pin.nonce); err != nil {
			w.ramRestoreFail(dir, stage, "publish")
			return
		}
		pins[tabID] = pin
		w.ramRestoreNote("ram restore witness stage proved", "stage", stage, "tab_id", tabID,
			"revisit", revisit, "elapsed_ms", time.Since(stageAt).Milliseconds())
	}
	w.ramRestoreNote("ram restore witness finished")
}

// ramRestorePin is the first proof of a tab: its context, exact key and nonce; a revisit matches all three.
type ramRestorePin struct {
	context seam.BrowserReadContext
	key     cef.BrowserKey
	nonce   string
}

// ramRestoreObservation is the fixed measurement read out of a restored page.
type ramRestoreObservation struct {
	Href  string `json:"href"`
	Nonce string `json:"nonce"`
	Bytes int    `json:"bytes"`
	First int    `json:"first"`
	Last  int    `json:"last"`
}

// ramRestoreExpression is fixed and only reads the document's own address, nonce and buffer bytes.
const ramRestoreExpression = `(function(){var o={href:"",nonce:"",bytes:-1,first:-1,last:-1};` +
	`if(typeof location!=="undefined"&&location&&typeof location.href==="string"){o.href=location.href;}` +
	`var n=globalThis.ramNonce;if(typeof n==="string"){o.nonce=n;}` +
	`var b=globalThis.ramBytes;` +
	`if(b&&typeof b.length==="number"){o.bytes=b.length;if(b.length>0){o.first=b[0];o.last=b[b.length-1];}}` +
	`return JSON.stringify(o);})()`

// ramRestoreReady names why the tab cannot be read as the selected attached exact-key tab; no wait under b.mu.
func (b *browserWiring) ramRestoreReady(tabID string) (*cef.Host, cef.BrowserKey, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	tab := b.tabByIDLocked(tabID)
	switch {
	case tab == nil:
		return nil, cef.BrowserKey{}, "tab_missing"
	case b.adapter == nil || b.adapter.host == nil:
		return nil, cef.BrowserKey{}, "host_missing"
	case !tab.Key.Valid() || !b.attached || b.activeHandle != tab.Handle || b.activeTabID != tab.ID:
		return nil, cef.BrowserKey{}, "not_selected"
	}
	return b.adapter.host, tab.Key, ""
}

// ramRestoreProbe reads once; proof needs the exact key, a matching document, and an unexpired deadline.
func ramRestoreProbe(ctx context.Context, b *browserWiring, base, tabID string, index int,
	pinned *ramRestorePin) (ramRestorePin, string, bool) {
	host, key, cause := b.ramRestoreReady(tabID)
	if cause != "" {
		return ramRestorePin{}, cause, false
	}
	if pinned != nil && key != pinned.key {
		return ramRestorePin{}, "identity_changed", false
	}
	var expected *cef.ReadContext
	if pinned != nil {
		expected = &pinned.context
	}
	result, err := host.ReadContextEval(ctx, key.Handle(), expected, ramRestoreExpression)
	if err != nil {
		return ramRestorePin{}, "read_failed", false
	}
	if !result.Context.Valid() {
		return ramRestorePin{}, "context_invalid", false
	}
	if pinned != nil && result.Context != pinned.context {
		return ramRestorePin{}, "context_changed", false
	}
	var value ramRestoreObservation
	if err := json.Unmarshal([]byte(result.Value), &value); err != nil {
		return ramRestorePin{}, "value_malformed", false
	}
	if value.Href != base+"/"+strconv.Itoa(index) {
		return ramRestorePin{}, "url", false
	}
	if !ramRestoreNonceValid(value.Nonce) {
		return ramRestorePin{}, "nonce_shape", false
	}
	if pinned != nil && value.Nonce != pinned.nonce {
		return ramRestorePin{}, "nonce_changed", false
	}
	if value.Bytes != ramRestoreBufferBytes || value.First != ramRestoreCanary || value.Last != ramRestoreCanary {
		return ramRestorePin{}, "buffer", false
	}
	// The key and the selection must not have moved under the read.
	if _, after, moved := b.ramRestoreReady(tabID); moved != "" || after != key {
		return ramRestorePin{}, "identity_changed", false
	}
	if pinned != nil {
		return *pinned, "", true
	}
	return ramRestorePin{context: result.Context, key: key, nonce: value.Nonce}, "", true
}

// ramRestoreProve proves one tab. Unpinned, it polls under a child deadline (the read
// budget or an earlier parent, bounding each read); pinned, it makes exactly one read.
func ramRestoreProve(ctx context.Context, b *browserWiring, base, tabID string, index int,
	pinned *ramRestorePin) (ramRestorePin, string) {
	readCtx := ctx
	if pinned == nil {
		deadline := time.Now().Add(ramRestoreReadBudget)
		if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
			deadline = limit // the earlier parent deadline wins
		}
		var cancel context.CancelFunc
		readCtx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	for {
		pin, cause, ok := ramRestoreProbe(readCtx, b, base, tabID, index, pinned)
		if ok { // the timer may lag its own deadline, so compare it: an answer past it proves nothing
			if until, has := readCtx.Deadline(); readCtx.Err() != nil || (has && !time.Now().Before(until)) {
				return ramRestorePin{}, "late_success"
			}
			return pin, ""
		}
		if pinned != nil || readCtx.Err() != nil { // pinned proves once; unpinned stops at its bound
			return ramRestorePin{}, cause
		}
		select {
		case <-readCtx.Done():
			return ramRestorePin{}, cause
		case <-time.After(ramRestorePollInterval):
		}
	}
}

// ramRestoreNonceValid is the fixed nonce shape: 32 lowercase hex characters.
func ramRestoreNonceValid(nonce string) bool {
	return len(nonce) == ramRestoreNonceLength && strings.Trim(nonce, "0123456789abcdef") == ""
}

// ramRestoreWaitValue waits, bounded, for one small file to hold exactly want bytes: no trimming, no over-cap.
func ramRestoreWaitValue(ctx context.Context, path, want string) error {
	for {
		file, err := os.Open(path)
		switch {
		case err == nil:
			text, readErr := io.ReadAll(io.LimitReader(file, ramRestoreSmallFileCap+1))
			file.Close()
			if readErr != nil {
				return readErr
			}
			// Publishing is atomic, so only a missing file is polled: an empty or longer file is a
			// malformed signal, never a writer mid-publish.
			if string(text) != want { // exact bytes: a newline or a space is a different signal
				return errors.New("ram restore: signal is not the expected value")
			}
			return nil
		case !errors.Is(err, os.ErrNotExist):
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(ramRestorePollInterval):
		}
	}
}

// ramRestorePublish writes one plain value (UTF-8, no BOM, no newline) via a unique temp file renamed into place.
func ramRestorePublish(dir, name, value string) error {
	file, err := os.CreateTemp(dir, "."+name+".*.tmp")
	if err != nil {
		return err
	}
	path := file.Name()
	if _, err := file.WriteString(value); err != nil {
		file.Close() // a temp left behind is not evidence
		os.Remove(path)
		return err
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return err
	}
	if err := os.Rename(path, filepath.Join(dir, name)); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// Get-RestoreGoDetail accepts only this exact wire shape and the fixed causes above.
func (w *windowStartup) ramRestoreFail(dir string, stage int, cause string) {
	token := "go_stage=" + strconv.Itoa(stage) + " go_cause=" + cause
	err := ramRestorePublish(dir, ramRestoreFailureFile, token)
	if w != nil && w.log != nil {
		w.log.Warn("ram restore witness failed", "module", ramRestoreModule, "receipt", true,
			"stage", stage, "cause", cause, "failure_published", err == nil,
			"effect", "the arm's restore evidence is incomplete")
	}
}

// ramRestoreNote logs a witness receipt of synthetic tokens only.
func (w *windowStartup) ramRestoreNote(msg string, args ...any) {
	if w == nil || w.log == nil {
		return
	}
	w.log.Info(msg, append([]any{"module", ramRestoreModule, "receipt", true}, args...)...)
}
