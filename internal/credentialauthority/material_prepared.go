package credentialauthority

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/secretstore"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

// PreparedMaterial is an immutable, private candidate. Only Join may publish it.
// Its context view is used during observation, never by ordinary runtime reads.
type PreparedMaterial struct {
	mu                           sync.Mutex
	owner                        *ProtectedMaterialStore
	prior                        MaterialSnapshot
	row                          materialRow
	key                          []byte
	protectionErr                error
	uncertain, published, closed bool
}

func (*PreparedMaterial) String() string   { return "PreparedMaterial{redacted}" }
func (*PreparedMaterial) GoString() string { return "PreparedMaterial{redacted}" }
func (*PreparedMaterial) MarshalJSON() ([]byte, error) {
	return nil, errors.New("prepared material is not serializable")
}

// PrepareAPIKey captures the row but does not change active settings. Enrollment
// may replay only identical material; replacement explicitly permits a new key.
func (s *ProtectedMaterialStore) PrepareAPIKey(ctx context.Context, source, account, provider, route string, key []byte, enrollment bool) (*PreparedMaterial, error) {
	if s == nil || s.db == nil || ctx == nil || source == "" || account == "" || provider == "" || route == "" || len(key) == 0 || len(key) > maxProtectedMaterial {
		return nil, errors.New("protected provider material coordinates are invalid")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	prior, err := s.CaptureAPIKey(ctx, source)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			prior.Wipe()
		}
	}()
	if prior.found && (prior.accountID != account || prior.providerID != provider || prior.routeTypeID != route) {
		return nil, errors.New("protected provider material identity mismatch")
	}
	if enrollment && prior.found {
		payload, _, err := unprotectProviderMaterial(prior.blob)
		if err != nil {
			return nil, err
		}
		defer zeroMaterial(payload)
		old, err := decodeMaterial(payload, source, account, provider, route)
		if err != nil {
			return nil, err
		}
		defer zeroMaterial(old)
		if subtle.ConstantTimeCompare(old, key) != 1 {
			return nil, &MaterialEnrollmentError{Cause: "api_key_material_changed"}
		}
	}
	payload, err := encodeMaterial(source, account, provider, route, key)
	if err != nil {
		return nil, err
	}
	defer zeroMaterial(payload)
	wire, protectionErr := secretstore.ProtectVersion("provider/"+source, payload)
	blob := []byte(wire)
	if protectionErr != nil {
		blob = append([]byte(nil), payload...)
	}
	keep = true
	return &PreparedMaterial{owner: s, prior: prior, row: materialRow{SourceID: source, AccountID: account, ProviderID: provider, RouteTypeID: route, Blob: blob}, key: append([]byte(nil), key...), protectionErr: protectionErr}, nil
}

type preparedMaterialContextKey struct{}

func (m *PreparedMaterial) ObservationContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, preparedMaterialContextKey{}, m)
}
func (s *ProtectedMaterialStore) readPrepared(ctx context.Context, source, account, provider, route string) ([]byte, bool, error) {
	if ctx == nil {
		return nil, false, nil
	}
	m, _ := ctx.Value(preparedMaterialContextKey{}).(*PreparedMaterial)
	if m == nil {
		return nil, false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.owner != s || m.closed {
		return nil, true, errors.New("prepared material owner or lifetime mismatch")
	}
	if m.row.SourceID != source {
		return nil, false, nil
	}
	if m.row.AccountID != account || m.row.ProviderID != provider || m.row.RouteTypeID != route {
		return nil, true, errors.New("protected provider material identity mismatch")
	}
	return append([]byte(nil), m.key...), true, nil
}

// Matches binds the candidate to the command's exact desired reference/route.
func (m *PreparedMaterial) Matches(source, account, route string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.closed && m.row.SourceID == source && m.row.AccountID == account && m.row.RouteTypeID == route
}

// Join holds the material CAS fence through the existing one-write settings
// publication. On panic, retained uncertainty forbids deleting its keychain item.
func (m *PreparedMaterial) Join(sections map[string]any, publish func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.uncertain || m.published {
		return errors.New("prepared material is not publishable")
	}
	materialMu.Lock()
	defer materialMu.Unlock()
	doc, err := m.stored()
	if err != nil {
		return err
	}
	if !m.prior.matches(doc.Rows) {
		return errors.New("provider material changed before activation")
	}
	doc.Rows = append(withoutSource(doc.Rows, m.row.SourceID), m.row)
	sections[materialSection] = doc
	m.uncertain = true
	err = publish()
	m.uncertain = false
	if err == nil {
		m.published = true
		zeroMaterial(m.key)
		m.key = nil
	}
	return err
}

func (m *PreparedMaterial) stored() (materialDoc, error) {
	var override map[string]json.RawMessage
	found, err := m.owner.db.Settings.ReadOverride(materialSection, &override)
	if err != nil {
		return materialDoc{}, err
	}
	_, overridesRows := override["rows"]
	if found && overridesRows {
		return materialDoc{}, errors.New("provider material override conflicts with activation")
	}
	var doc materialDoc
	_, err = m.owner.db.Settings.ReadStored(materialSection, &doc)
	return doc, err
}

// Reconcile checks material against the same side selected by config and the
// credential batch. It never repairs or guesses a mixed publication.
func (m *PreparedMaterial) Reconcile(proposed bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.owner == nil {
		return errors.New("cannot check saved provider credentials after the prepared change has closed")
	}
	materialMu.Lock()
	defer materialMu.Unlock()
	doc, err := m.stored()
	if err != nil {
		return err
	}
	matches := m.prior.matches(doc.Rows)
	if proposed {
		candidate := MaterialSnapshot{sourceID: m.row.SourceID, accountID: m.row.AccountID, providerID: m.row.ProviderID, routeTypeID: m.row.RouteTypeID, blob: m.row.Blob, found: true}
		matches = candidate.matches(doc.Rows)
	}
	if !matches {
		return errors.New("the saved provider credentials do not match the selected settings")
	}
	m.uncertain = false
	m.published = proposed
	return nil
}

// Discard releases only known-unpublished material. Pending publication keeps
// ownership until reconciliation; published versions remain for copied profiles.
func (m *PreparedMaterial) Discard() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.uncertain {
		return
	}
	if !m.published {
		releaseReplaced(m.row.SourceID, m.row.Blob)
	} else if m.protectionErr != nil {
		secretstore.NoteUnprotected(materialSubject(m.row.SourceID), m.protectionErr)
	} else {
		secretstore.ClearNotice(materialSubject(m.row.SourceID))
	}
	zeroMaterial(m.key)
	zeroMaterial(m.row.Blob)
	m.prior.Wipe()
	m.key = nil
	m.row = materialRow{}
	m.owner = nil
	m.protectionErr = nil
	m.closed = true
}

// OwnsSettings is an identity fence, not access to the private candidate.
func (m *PreparedMaterial) OwnsSettings(settings *settingsfile.File) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.closed && m.owner != nil && m.owner.db.Settings == settings
}
func (a *Authority) AcceptsMaterial(m *PreparedMaterial) bool {
	return a != nil && a.state != nil && m.OwnsSettings(a.state.settings)
}

// MarkPending transfers cleanup to the pending publication owner, including
// panics after a successful settings write but before runtime handoff finishes.
func (m *PreparedMaterial) MarkPending() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uncertain = true
	zeroMaterial(m.key)
	m.key = nil
}
