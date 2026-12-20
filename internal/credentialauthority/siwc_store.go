package credentialauthority

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/secretstore"
	"github.com/jeffpierce/gormlin/internal/siwc"
)

const siwcSection = "siwc_sessions"
const siwcMaxRows = 64
const siwcMaxSessionBytes = 64 << 10

type siwcRow struct {
	SourceID string `json:"source_id"`
	Blob     string `json:"blob"`
}
type siwcDocument struct {
	HostID string    `json:"host_id"`
	Rows   []siwcRow `json:"rows"`
}

// SIWCStore owns the installation ID and protected sessions in one settings section.
type SIWCStore struct{ homes *homes.Homes }

// One process-wide lock covers all store instances and sources sharing settings.json.
// It also serializes refresh so a rotating token is never used twice in this process.
var siwcMu sync.Mutex

func NewSIWCStore(h *homes.Homes) *SIWCStore { return &SIWCStore{homes: h} }

func (s *SIWCStore) acquire(ctx context.Context) (func(), error) {
	if s == nil || s.homes == nil || s.homes.Files == nil {
		return nil, errors.New("SIWC files home unavailable")
	}
	return siwcStoreLock(ctx, s.homes.Files.Root())
}

func (s *SIWCStore) read() (siwcDocument, error) {
	if s == nil || s.homes == nil || s.homes.Settings == nil {
		return siwcDocument{}, errors.New("SIWC settings home unavailable")
	}
	var override json.RawMessage
	found, err := s.homes.Settings.ReadOverride(siwcSection, &override)
	if err != nil {
		return siwcDocument{}, fmt.Errorf("read SIWC override: %w", err)
	}
	if found {
		return siwcDocument{}, errors.New("SIWC sessions cannot be overridden")
	}
	var doc siwcDocument
	found, err = s.homes.Settings.ReadStored(siwcSection, &doc)
	if err != nil {
		return siwcDocument{}, fmt.Errorf("read SIWC sessions: %w", err)
	}
	if !found {
		return siwcDocument{}, nil
	}
	if len(doc.Rows) > siwcMaxRows {
		return siwcDocument{}, errors.New("SIWC session row limit exceeded")
	}
	return doc, nil
}

func (s *SIWCStore) hostID(doc *siwcDocument) error {
	if doc.HostID != "" {
		// Repair only the rejected pre-registration format. Never rotate an
		// identifier associated with an existing registration.
		if len(doc.HostID) != 64 || len(doc.Rows) != 0 {
			return nil
		}
		if _, err := hex.DecodeString(doc.HostID); err != nil {
			return nil
		}
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return fmt.Errorf("create SIWC host ID: %w", err)
	}
	doc.HostID = id.URN()
	return s.homes.Settings.Write(siwcSection, *doc)
}

func (s *SIWCStore) load(doc siwcDocument, sourceID string) (siwc.Session, error) {
	for _, row := range doc.Rows {
		if row.SourceID != sourceID {
			continue
		}
		if len(row.Blob) > siwcMaxSessionBytes*2 {
			return siwc.Session{}, errors.New("SIWC protected session exceeds limit")
		}
		raw, protected, err := secretstore.Unprotect(row.Blob)
		if err != nil || !protected {
			clear(raw)
			return siwc.Session{}, errors.New("SIWC protected session unreadable")
		}
		var session siwc.Session
		err = json.Unmarshal(raw, &session)
		clear(raw)
		if err != nil || session.ClientID == "" || session.Subject == "" || session.RefreshToken == "" {
			return siwc.Session{}, errors.New("SIWC session invalid")
		}
		return session, nil
	}
	return siwc.Session{}, errors.New("SIWC session missing")
}

func (s *SIWCStore) save(doc siwcDocument, sourceID string, session siwc.Session) error {
	if session.ClientID == "" || session.Subject == "" || session.RefreshToken == "" || session.AccessToken == "" {
		return errors.New("SIWC session incomplete")
	}
	raw, err := json.Marshal(session)
	if err != nil {
		return fmt.Errorf("encode SIWC session: %w", err)
	}
	if len(raw) > siwcMaxSessionBytes {
		clear(raw)
		return errors.New("SIWC session exceeds limit")
	}
	blob, err := secretstore.ProtectVersion("siwc/"+sourceID, raw)
	clear(raw)
	if err != nil {
		return fmt.Errorf("protect SIWC session: %w", err)
	}
	for i := range doc.Rows {
		if doc.Rows[i].SourceID == sourceID {
			doc.Rows[i].Blob = blob
			return s.homes.Settings.Write(siwcSection, doc)
		}
	}
	if len(doc.Rows) >= siwcMaxRows {
		return errors.New("SIWC session row limit exceeded")
	}
	doc.Rows = append(doc.Rows, siwcRow{SourceID: sourceID, Blob: blob})
	return s.homes.Settings.Write(siwcSection, doc)
}

// SignIn persists a verified registration before making it available to observers.
func (s *SIWCStore) SignIn(ctx context.Context, sourceID string, open func(string) error) error {
	if ctx == nil || ctx.Err() != nil || sourceID == "" || len(sourceID) > 256 || open == nil {
		return errors.New("SIWC sign-in requires a live context, source ID and browser opener")
	}
	siwcMu.Lock()
	defer siwcMu.Unlock()
	unlock, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := s.read()
	if err != nil {
		return err
	}
	if err = s.hostID(&doc); err != nil {
		return err
	}
	var prior *siwc.Session
	if previous, e := s.load(doc, sourceID); e == nil {
		prior = &previous
	} else if e.Error() != "SIWC session missing" {
		return e
	}
	session, err := siwc.SignIn(ctx, doc.HostID, prior, open)
	if err != nil {
		return err
	}
	if prior != nil && prior.Subject != session.Subject {
		return errors.New("SIWC subject changed; remove the selected source before switching accounts")
	}
	return s.save(doc, sourceID, session)
}

// Load returns one source's current protected session; callers do not retain it.
func (s *SIWCStore) Load(ctx context.Context, sourceID string) (siwc.Session, error) {
	if ctx == nil || ctx.Err() != nil || sourceID == "" {
		return siwc.Session{}, errors.New("SIWC session read unavailable")
	}
	siwcMu.Lock()
	defer siwcMu.Unlock()
	unlock, err := s.acquire(ctx)
	if err != nil {
		return siwc.Session{}, err
	}
	defer unlock()
	doc, err := s.read()
	if err != nil {
		return siwc.Session{}, err
	}
	return s.load(doc, sourceID)
}

// Refresh reloads under the source lock and atomically persists a rotating token.
// A refresh failure preserves the last durable session.
func (s *SIWCStore) Refresh(ctx context.Context, sourceID string) (siwc.Session, error) {
	if ctx == nil || ctx.Err() != nil || sourceID == "" {
		return siwc.Session{}, errors.New("SIWC refresh unavailable")
	}
	siwcMu.Lock()
	defer siwcMu.Unlock()
	unlock, err := s.acquire(ctx)
	if err != nil {
		return siwc.Session{}, err
	}
	defer unlock()
	doc, err := s.read()
	if err != nil {
		return siwc.Session{}, err
	}
	prior, err := s.load(doc, sourceID)
	if err != nil {
		return siwc.Session{}, err
	}
	if time.Until(prior.ExpiresAt) > time.Minute {
		return prior, nil
	}
	next, err := siwc.Refresh(ctx, prior)
	if err != nil {
		return siwc.Session{}, err
	}
	if next.Subject != prior.Subject || next.ClientID != prior.ClientID {
		return siwc.Session{}, errors.New("SIWC refresh identity changed")
	}
	if err = s.save(doc, sourceID, next); err != nil {
		return siwc.Session{}, err
	}
	return next, nil
}

// Remove signs out one source without affecting another registration.
func (s *SIWCStore) Remove(ctx context.Context, sourceID string) error {
	if ctx == nil || ctx.Err() != nil || sourceID == "" {
		return errors.New("SIWC removal unavailable")
	}
	siwcMu.Lock()
	defer siwcMu.Unlock()
	unlock, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := s.read()
	if err != nil {
		return err
	}
	for i, row := range doc.Rows {
		if row.SourceID == sourceID {
			doc.Rows = append(doc.Rows[:i], doc.Rows[i+1:]...)
			if err = s.homes.Settings.Write(siwcSection, doc); err != nil {
				return err
			}
			return secretstore.Delete(row.Blob)
		}
	}
	return nil
}
