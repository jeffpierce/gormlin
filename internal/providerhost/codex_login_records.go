package providerhost

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
)

// codexLoginRecordsFile sits in the data root's codex-signin folder. Its
// leading underscore can never be a per-account sign-in folder name
// (codexHomeSegment), so erasing an account's folder never touches it.
const codexLoginRecordsFile = "_observed-logins.json"

// codexLoginEntry is the durable, non-secret record of one Codex source's
// sign-in: its last observed state and the fingerprint of the ChatGPT login
// it held. Fingerprints are truncated salted hashes; no account identifier
// or token is stored.
type codexLoginEntry struct {
	AccountID        string     `json:"account_id"`
	SignInHome       string     `json:"sign_in_home"`
	State            string     `json:"state"`
	Cause            string     `json:"cause,omitempty"`
	LoginFP          string     `json:"login_fp,omitempty"`
	LoginSince       *time.Time `json:"login_since,omitempty"`
	PreviousLoginFP  string     `json:"previous_login_fp,omitempty"`
	ChangedAt        *time.Time `json:"changed_at,omitempty"`
	SignInLaunchedAt *time.Time `json:"sign_in_launched_at,omitempty"`
	ObservedAt       time.Time  `json:"observed_at"`
}

type codexLoginFile struct {
	Version int                        `json:"version"`
	Sources map[string]codexLoginEntry `json:"sources"`
}

// codexLoginRecords implements credentialsource.CodexLoginRecords over one
// small JSON file, written atomically.
type codexLoginRecords struct {
	mu    sync.Mutex
	path  string
	log   *slog.Logger
	data  codexLoginFile
	dirty bool // an identical observation must retry a failed durable save
	// observed holds the sources observed by this process. An observer runs
	// only for a configured source, so a record left by a source that is no
	// longer configured is never observed and never counts as another account.
	observed map[string]bool
}

func openCodexLoginRecords(dataRoot string, log *slog.Logger) *codexLoginRecords {
	if dataRoot == "" || !filepath.IsAbs(dataRoot) {
		log.Warn("codex login records unavailable: no data root; a Codex login change after a restart will not be noticed", "effect", "a Codex login change after a restart is not noticed", "module", "credential", "cause", "data_root_missing")
		return nil
	}
	r := &codexLoginRecords{path: filepath.Join(dataRoot, codexSignInDirectory, codexLoginRecordsFile), log: log,
		data: codexLoginFile{Version: 1, Sources: map[string]codexLoginEntry{}}, observed: map[string]bool{}}
	raw, err := os.ReadFile(r.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		log.Warn("codex login records could not be read; starting without them", "effect", "starting without the login records; a login change after a restart is not noticed", "module", "credential", "path", r.path, "cause", "read_failed", "error", boundedDetail(err))
	default:
		var loaded codexLoginFile
		if json.Unmarshal(raw, &loaded) != nil || loaded.Sources == nil {
			aside := r.path + ".unreadable-" + time.Now().UTC().Format("20060102T150405Z")
			renameErr := os.Rename(r.path, aside)
			log.Warn("codex login records were unreadable; kept aside and starting fresh", "effect", "starting with empty login records; the unreadable file was set aside", "module", "credential", "path", r.path,
				"kept_as", aside, "cause", "decode_failed", "kept", renameErr == nil)
		} else {
			r.data = loaded
		}
	}
	log.Info("codex login records opened", "module", "credential", "path", r.path, "sources", len(r.data.Sources))
	return r
}

// ObserveCodexLogin records one observation. The ChatGPT login changes only
// when a ChatGPT login is observed that differs from the recorded one; a
// missing or non-ChatGPT sign-in keeps the last known login for comparison.
func (r *codexLoginRecords) ObserveCodexLogin(obs credentialsource.CodexLoginObservation) (credentialsource.CodexLoginRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.data.Sources[obs.SourceID]
	before := entry
	entry.AccountID, entry.SignInHome, entry.State, entry.Cause, entry.ObservedAt = obs.AccountID, obs.SignInHome, obs.State, obs.Cause, obs.At
	out := credentialsource.CodexLoginRecord{LoginFP: entry.LoginFP, PreviousLoginFP: entry.PreviousLoginFP}
	if obs.State == credentialsource.CodexSignInChatGPT && obs.LoginFP != "" && obs.LoginFP != entry.LoginFP {
		at := obs.At
		if entry.LoginFP != "" {
			entry.PreviousLoginFP, entry.ChangedAt, out.ChangedNow = entry.LoginFP, &at, true
		}
		entry.LoginFP, entry.LoginSince = obs.LoginFP, &at
		out.LoginFP, out.PreviousLoginFP = entry.LoginFP, entry.PreviousLoginFP
	}
	r.data.Sources[obs.SourceID] = entry
	r.observed[obs.SourceID] = true
	for id, other := range r.data.Sources {
		if id != obs.SourceID && r.observed[id] && entry.LoginFP != "" && other.LoginFP == entry.LoginFP {
			out.SharedWith = append(out.SharedWith, id)
		}
	}
	sort.Strings(out.SharedWith)
	before.ObservedAt = entry.ObservedAt
	if before == entry && !out.ChangedNow && !r.dirty {
		return out, nil // only the observation time moved; skip the write
	}
	return out, r.saveLocked()
}

// markSignInLaunched records that Admin's Sign in was opened for a source, so
// the login change it is meant to cause is not reported as unexpected.
func (r *codexLoginRecords) markSignInLaunched(sourceID, accountID, home string, at time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.data.Sources[sourceID]
	entry.AccountID, entry.SignInHome, entry.SignInLaunchedAt = accountID, home, &at
	r.data.Sources[sourceID] = entry
	if err := r.saveLocked(); err != nil {
		r.log.Warn("codex sign-in launch could not be recorded", "effect", "a Codex login change after a restart may not be noticed", "module", "credential", "source_id", sourceID, "cause", "login_record_write_failed")
	}
}

func (r *codexLoginRecords) forget(sourceID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.data.Sources[sourceID]; !ok {
		if r.dirty {
			_ = r.saveLocked()
		}
		return
	}
	delete(r.data.Sources, sourceID)
	if err := r.saveLocked(); err != nil {
		r.log.Warn("removed account codex login record could not be dropped", "effect", "a stale login record remains for the removed account", "module", "credential", "source_id", sourceID, "cause", "login_record_write_failed")
	}
}

func (r *codexLoginRecords) entries() map[string]codexLoginEntry {
	out := map[string]codexLoginEntry{}
	if r == nil {
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, entry := range r.data.Sources {
		out[id] = entry
	}
	return out
}

func (r *codexLoginRecords) saveLocked() error {
	r.dirty = true
	raw, err := json.MarshalIndent(r.data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(r.path), codexLoginRecordsFile+".*.tmp")
	if err != nil {
		return err
	}
	name := temp.Name()
	_, writeErr := temp.Write(raw)
	if writeErr == nil {
		writeErr = temp.Sync()
	}
	closeErr := temp.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(name)
		return errors.Join(writeErr, closeErr)
	}
	if err := os.Rename(name, r.path); err != nil {
		_ = os.Remove(name)
		return err
	}
	r.dirty = false
	return nil
}

// openHostCodexLoginRecords opens the records under the configured data root.
func openHostCodexLoginRecords(ctx context.Context, authority *config.Authority, log *slog.Logger) *codexLoginRecords {
	snapshot, err := authority.Read(ctx)
	if err != nil {
		log.Warn("codex login records unavailable: configuration unreadable; a Codex login change after a restart will not be noticed", "effect", "a Codex login change after a restart is not noticed", "module", "credential", "cause", "configuration_unavailable")
		return nil
	}
	return openCodexLoginRecords(snapshot.Config.DataRoot, log)
}

// asRecords keeps a nil store a nil interface.
func (r *codexLoginRecords) asRecords() credentialsource.CodexLoginRecords {
	if r == nil {
		return nil
	}
	return r
}

func (r *Resources) forgetCodexLogin(sourceID string) {
	if r != nil {
		r.codexLogins.forget(sourceID)
	}
}
