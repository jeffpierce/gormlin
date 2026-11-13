//go:build darwin

package safestorage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/secretstore"
	"github.com/zalando/go-keyring"
)

type prep struct {
	root, self string
	log        *slog.Logger
	st         state
	res        Result
}

// Prepare makes Chromium's item for the data root at root this build's own,
// from the canonical copy, before CEF starts. It never shows Keychain UI and
// never reads Chromium's default "Chromium Safe Storage" item: a root whose
// cookies and logins predate per-root items starts a fresh key, and its
// sites ask to sign in again once (project lead, 2026-11-06). When the result names
// an account the caller hands it to CEF even if err is set: err then names a
// degraded path (Chromium reads that item itself and may ask) and the
// outcome its cause.
func Prepare(root string, log *slog.Logger) (Result, error) {
	started := time.Now()
	p := &prep{root: root, self: selfCDHash(), log: log,
		res: Result{Service: ServiceName, StateFile: statePath(root)}}
	err := p.run()
	p.res.Holder = p.st.Holder
	cause := ""
	level := slog.LevelInfo
	if err != nil {
		cause, level = err.Error(), slog.LevelWarn
	}
	log.Log(context.Background(), level, "browser.safe_storage.ready", "module", "browser", "receipt", true,
		"service", p.res.Service, "account", p.res.Account, "holder", p.res.Holder,
		"outcome", p.res.Outcome, "self_cdhash", p.self, "item_cdhash", p.st.ItemCDHash,
		"state_file", p.res.StateFile, "ms", time.Since(started).Milliseconds(), "cause", cause)
	return p.res, err
}

func (p *prep) run() error {
	st, found, err := loadState(p.root)
	setAside := err != nil
	if setAside {
		// Its key is lost either way; set it aside (never deleted) and start
		// fresh rather than ever falling back to Chromium's shared item.
		if err = p.setRecordAside(err); err != nil {
			return err
		}
	}
	// A root with no record but with browser data predates per-root items.
	legacy := !found && !setAside && profileHasData(p.root)
	if !found {
		// Saved at once, so even if the holder fails below the root stays a
		// per-root one.
		if st, err = newState(); err == nil {
			err = saveState(p.root, st)
		}
		if err != nil {
			p.res.Account, p.res.Outcome = unrecordedAccount(p.root), "record_unwritable"
			return err
		}
	}
	p.st, p.res.Account = st, st.Account
	if legacy {
		p.legacyStoreIgnored()
	}
	password, err := p.readHolder()
	if err != nil {
		p.res.Outcome = "holder_unreadable"
		return err
	}
	if password == nil {
		if password, err = p.firstPassword(found); err != nil {
			return err
		}
		if err := p.writeHolder(password); err != nil {
			p.res.Outcome = "holder_unwritable"
			return err
		}
	}
	if p.self != "" && p.st.ItemCDHash == p.self {
		value, a := p.read(ServiceName, p.st.Account)
		switch {
		case a.status == statusOK && bytes.Equal(value, password):
			p.outcome("reused")
			return nil
		case a.status == statusOK:
			// This build's item is what Chromium has been encrypting with.
			p.outcome("holder_resynced")
			return p.writeHolder(value)
		}
	}
	return p.recreate(password)
}

// recreate replaces whatever item an earlier build left with one this process
// creates, then reads it back the way Chromium will. It never reads the
// earlier build's item: that read is the one the Keychain would ask about.
func (p *prep) recreate(password []byte) error {
	d := observe(p.log, deleteItem(ServiceName, p.st.Account))
	if d.status != statusOK {
		p.res.Outcome = "item_not_replaced"
		return fmt.Errorf("delete earlier build's item: OSStatus %d", d.status)
	}
	if a := observe(p.log, addItem(ServiceName, p.st.Account, password)); a.status != statusOK {
		p.res.Outcome = "item_not_created"
		return fmt.Errorf("add item: OSStatus %d", a.status)
	}
	value, a := p.read(ServiceName, p.st.Account)
	if a.status != statusOK || !bytes.Equal(value, password) {
		p.res.Outcome = "item_unverified"
		return fmt.Errorf("read back item: OSStatus %d", a.status)
	}
	p.st.ItemCDHash = p.self
	if d.deleted > 0 {
		p.outcome("replaced")
	}
	p.outcome("created")
	return saveState(p.root, p.st)
}

// firstPassword chooses the password when the canonical copy is missing:
// this build's own item if it is still there, otherwise a new one.
func (p *prep) firstPassword(found bool) ([]byte, error) {
	if p.self != "" && p.st.ItemCDHash == p.self {
		if value, a := p.read(ServiceName, p.st.Account); a.status == statusOK {
			p.res.Outcome = "adopted_item"
			return value, nil
		}
	}
	if found {
		p.res.Outcome = "created_holder_lost"
	}
	return newPassword()
}

// legacyStoreIgnored records a root whose cookies and logins were encrypted
// under Chromium's default item by earlier builds. That item is never read
// (reading it is what prompted), so this root starts a fresh key and those
// rows stay unreadable: its sites ask to sign in again, once.
func (p *prep) legacyStoreIgnored() {
	p.res.Outcome = "fresh_key_legacy_store_ignored"
	c := countLegacyStore(p.root)
	p.log.Info("browser.safe_storage.legacy_store_ignored", "module", "browser", "receipt", true,
		"ignored_service", LegacyService, "service", ServiceName, "account", p.st.Account,
		"cookie_rows_unreadable", c.cookies, "login_rows_unreadable", c.logins, "count_cause", c.cause,
		"effect", "sites signed in under earlier builds ask to sign in again once")
}

func (p *prep) readHolder() ([]byte, error) {
	if p.st.Holder == "" {
		return nil, nil
	}
	plain, protected, err := secretstore.Unprotect(p.st.Holder)
	switch {
	case errors.Is(err, keyring.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read canonical copy: %w", err)
	case !protected:
		return nil, errors.New("safe storage record names no protected holder")
	}
	return plain, nil
}

func (p *prep) writeHolder(password []byte) error {
	wire, err := secretstore.Protect(holderPrefix+p.st.Account, password)
	if err != nil {
		return fmt.Errorf("write canonical copy: %w", err)
	}
	p.st.Holder = wire
	return saveState(p.root, p.st)
}

func (p *prep) outcome(word string) {
	if p.res.Outcome == "" {
		p.res.Outcome = word
	}
}

// read is a silent read of an item this build created.
func (p *prep) read(service, account string) ([]byte, access) {
	value, a := readItem(service, account)
	observe(p.log, a)
	return value, a
}

// setRecordAside moves an unusable record out of the way so the root can
// start a fresh key. If even that fails the root gets an unrecorded account.
func (p *prep) setRecordAside(cause error) error {
	aside := fmt.Sprintf("%s.unusable-%d", statePath(p.root), time.Now().Unix())
	if err := os.Rename(statePath(p.root), aside); err != nil {
		p.res.Account, p.res.Outcome = unrecordedAccount(p.root), "record_unusable"
		return fmt.Errorf("%v; set aside: %w", cause, err)
	}
	p.res.Outcome = "fresh_key_record_set_aside"
	p.log.Warn("browser.safe_storage.record_set_aside", "module", "browser", "receipt", true,
		"cause", cause.Error(), "moved_to", aside,
		"effect", "this root starts a fresh key; its sites ask to sign in again")
	return nil
}

// unrecordedAccount names a root whose record cannot be kept. Chromium reads
// or creates that per-root item itself, so the shared item is never touched;
// a later build may ask about it, and the receipt names the cause.
func unrecordedAccount(root string) string {
	sum := sha256.Sum256([]byte(root))
	return "unrecorded-" + hex.EncodeToString(sum[:12])
}
