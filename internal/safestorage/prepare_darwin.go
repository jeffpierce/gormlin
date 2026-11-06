//go:build darwin

package safestorage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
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
// from the canonical copy, before CEF starts. It shows Keychain UI only for a
// root whose cookies and logins predate per-root items: that root adopts the
// password of Chromium's default item once, with the old prompts, and then no
// build asks again. When the result names an account the caller hands it to
// CEF even if err is set: err then names a degraded path (Chromium reads that
// item itself and may ask) and the outcome its cause.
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
	if err != nil {
		p.res.Outcome = "record_unusable"
		return err
	}
	legacy := !found && profileHasData(p.root)
	if !found {
		// A fresh root's record is saved at once, so even if the holder fails
		// below it stays a per-root one. A legacy root's record is saved with
		// its holder, so an adoption that did not finish is tried again.
		if st, err = newState(); err == nil && !legacy {
			err = saveState(p.root, st)
		}
		if err != nil {
			p.res.Outcome = "record_unusable"
			return err
		}
	}
	p.st, p.res.Account = st, st.Account
	password, err := p.readHolder()
	if err != nil {
		p.res.Outcome = "holder_unreadable"
		return err
	}
	if password == nil {
		if password, err = p.firstPassword(found, legacy); err != nil {
			return err
		}
		if err := p.writeHolder(password); err != nil {
			p.res.Outcome = "holder_unwritable"
			if legacy {
				// No record yet: Chromium stays on the item its data is under,
				// and the next boot tries the adoption again.
				p.res.Service, p.res.Account = LegacyService, ""
			}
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

// firstPassword chooses the password when the canonical copy is missing: for
// a legacy root, the password of Chromium's default item, which encrypted its
// data; else this build's own item if it is still there; else a new one.
func (p *prep) firstPassword(found, legacy bool) ([]byte, error) {
	if legacy {
		// An earlier build created that item, so this one read may show the
		// Keychain's two prompts (its ACL, then its partition). It is never
		// changed: earlier builds still running on other roots keep using it.
		value, a := readItem(LegacyService, LegacyAccount, true)
		observe(p.log, a)
		if a.status == statusOK && len(value) > 0 {
			p.res.Outcome = "adopted_legacy"
			return value, nil
		}
		p.res.Outcome = "created_legacy_unreadable"
		p.log.Warn("browser.safe_storage.legacy_unreadable", "module", "browser",
			"service", LegacyService, "status", a.status,
			"effect", "cookies and saved logins from earlier builds stay unreadable; sites ask to sign in again")
		return newPassword()
	}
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
	value, a := readItem(service, account, false)
	observe(p.log, a)
	return value, a
}
