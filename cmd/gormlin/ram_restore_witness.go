package main

// ram_restore_witness.go -- the Go half of the scratch RAM-restore witness
// (contracts/ram-witness.md); inert unless GORMLIN_RAM_DIR is set. It proves, once
// per stage, that the selected saved tab holds the exact restored document
// (address, server nonce, shaped buffer canaries) and publishes that nonce as
// result-<stage>, or one fixed failure token. It only reads; the arm owns the rest.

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

	// Fixed names and one fixed failure value: no path, address or error text.
	ramRestoreFailureFile   = "failure"
	ramRestoreFailureToken  = "ram-restore-failed"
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

// ramRestoreEager reports whether this child restores every saved tab at startup:
// a witness directory and the exact eager mode. deferSavedTab returns false first.
func ramRestoreEager() bool {
	return os.Getenv(ramRestoreDirEnv) != "" && os.Getenv(ramRestoreModeEnv) == ramRestoreEagerMode
}

// runRAMRestoreWitness publishes one proved nonce per stage, or the fixed failure
// token. The tracked caller starts it after phase B and bounds it; no dir, no-op.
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

// ramRestorePin is the first proof of one tab: the renderer context, the exact
// browser key it was read through, and the document's nonce. A revisit matches all.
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

// ramRestoreReady looks the tab up under b.mu and names why it cannot be read as the selected,
// attached, exact-key tab. Nothing waits with the lock held.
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

// ramRestoreProbe reads the tab once and reports the proof only when the read
// answered at that exact key, kept it across the read, and the document matched.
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

// ramRestoreProve proves one tab. Without a pin it polls for the first document
// readiness (bounded); with a pin it makes exactly one read, so a reload cannot hide.
func ramRestoreProve(ctx context.Context, b *browserWiring, base, tabID string, index int,
	pinned *ramRestorePin) (ramRestorePin, string) {
	deadline := time.Now()
	if pinned == nil {
		deadline = deadline.Add(ramRestoreReadBudget)
		if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
			deadline = limit
		}
	}
	for {
		pin, cause, ok := ramRestoreProbe(ctx, b, base, tabID, index, pinned)
		if ok {
			return pin, ""
		}
		if !time.Now().Before(deadline) {
			return ramRestorePin{}, cause
		}
		select {
		case <-ctx.Done():
			return ramRestorePin{}, cause
		case <-time.After(ramRestorePollInterval):
		}
	}
}

// ramRestoreNonceValid is the fixed nonce shape: 32 lowercase hex characters.
func ramRestoreNonceValid(nonce string) bool {
	return len(nonce) == ramRestoreNonceLength && strings.Trim(nonce, "0123456789abcdef") == ""
}

// ramRestoreWaitValue waits, bounded, for one small file to hold want; it accepts one value only.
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
			switch signal := strings.TrimSpace(string(text)); {
			case signal == want:
				return nil
			case signal != "":
				return errors.New("ram restore: signal is not the expected value")
			}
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

// ramRestoreFail publishes the fixed failure token; the log names only a stage and a cause token.
func (w *windowStartup) ramRestoreFail(dir string, stage int, cause string) {
	if w != nil && w.log != nil {
		w.log.Warn("ram restore witness failed", "module", ramRestoreModule, "receipt", true,
			"stage", stage, "cause", cause, "effect", "the arm's restore evidence is incomplete")
	}
	_ = ramRestorePublish(dir, ramRestoreFailureFile, ramRestoreFailureToken) // best effort
}

// ramRestoreNote logs a witness receipt of synthetic tokens only.
func (w *windowStartup) ramRestoreNote(msg string, args ...any) {
	if w == nil || w.log == nil {
		return
	}
	w.log.Info(msg, append([]any{"module", ramRestoreModule, "receipt", true}, args...)...)
}
