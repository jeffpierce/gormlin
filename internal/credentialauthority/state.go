package credentialauthority

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

// credentialsSection is the settings.json section this package owns: the
// enrolled credential sources (with their locators) and the references that
// grant routes the use of a source. It holds no secret material and no
// resolution state. Revisions, generations and reference states are
// in-process: they start fresh at each launch and are rebuilt by the first
// activation, so nothing here needs a migration, a receipt or a counter.
const credentialsSection = "credentials"

var errNotFound = errors.New("credential record not found")

type sourceWire struct {
	ID        string          `json:"id"`
	AccountID string          `json:"account_id"`
	Kind      string          `json:"kind"`
	Ownership SourceOwnership `json:"ownership"`
	Locator   Locator         `json:"locator"`
	Enabled   bool            `json:"enabled"`
}

type referenceWire struct {
	ID        string  `json:"id"`
	AccountID string  `json:"account_id"`
	SourceID  string  `json:"source_id"`
	Enabled   bool    `json:"enabled"`
	Grants    []Grant `json:"grants"`
}

type credentialsWire struct {
	Sources    []sourceWire    `json:"sources"`
	References []referenceWire `json:"references"`
}

// durable is the part of the state that is written back to settings.json.
type durable struct {
	sources map[string]SourceRecord
	refs    map[string]storedReference
	grants  map[string]map[string]storedGrant // reference -> route\x00mode
}

func grantKey(route string, mode seam.ExecutionMode) string { return route + "\x00" + string(mode) }

func (d durable) clone() durable {
	out := durable{sources: make(map[string]SourceRecord, len(d.sources)), refs: make(map[string]storedReference, len(d.refs)), grants: make(map[string]map[string]storedGrant, len(d.grants))}
	for k, v := range d.sources {
		out.sources[k] = v
	}
	for k, v := range d.refs {
		out.refs[k] = v
	}
	for ref, byKey := range d.grants {
		copied := make(map[string]storedGrant, len(byKey))
		for k, v := range byKey {
			copied[k] = v
		}
		out.grants[ref] = copied
	}
	return out
}

func (d durable) wire() credentialsWire {
	var w credentialsWire
	ids := make([]string, 0, len(d.sources))
	for id := range d.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		s := d.sources[id]
		w.Sources = append(w.Sources, sourceWire{ID: s.SourceID, AccountID: s.AccountID, Kind: s.Kind, Ownership: s.Ownership, Locator: s.Locator, Enabled: s.Enabled})
	}
	ids = ids[:0]
	for id := range d.refs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		r := d.refs[id]
		rw := referenceWire{ID: r.ReferenceID, AccountID: r.AccountID, SourceID: r.SourceID, Enabled: r.Enabled}
		for _, g := range sortedGrants(d.grants[id]) {
			rw.Grants = append(rw.Grants, g.Grant)
		}
		w.References = append(w.References, rw)
	}
	return w
}

func sortedGrants(byKey map[string]storedGrant) []storedGrant {
	out := make([]storedGrant, 0, len(byKey))
	for _, g := range byKey {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RouteInstanceID != out[j].RouteInstanceID {
			return out[i].RouteInstanceID < out[j].RouteInstanceID
		}
		return out[i].Mode < out[j].Mode
	})
	return out
}

// credState is the authority's whole state: the durable projection plus the
// in-process generations. One mutex guards both.
type credState struct {
	staged   bool // isolated preparation copy; published only by the owning join
	mu       sync.Mutex
	settings *settingsfile.File
	log      *slog.Logger
	d        durable
	gens     map[string]map[int64]generationRow
	last     map[string]Receipt // latest resolution outcome per reference, diagnostics only
}

func loadState(settings *settingsfile.File, log *slog.Logger) (*credState, error) {
	var w credentialsWire
	if _, err := settings.Read(credentialsSection, &w); err != nil {
		return nil, fmt.Errorf("credential authority: read settings section %q: %w", credentialsSection, err)
	}
	st := &credState{settings: settings, log: log, gens: map[string]map[int64]generationRow{}, d: durable{
		sources: map[string]SourceRecord{}, refs: map[string]storedReference{}, grants: map[string]map[string]storedGrant{},
	}}
	for _, s := range w.Sources {
		st.d.sources[s.ID] = SourceRecord{SourceID: s.ID, AccountID: s.AccountID, Kind: s.Kind, Ownership: s.Ownership, Locator: s.Locator, Enabled: s.Enabled, Revision: 1}
	}
	for _, r := range w.References {
		st.d.refs[r.ID] = storedReference{ReferenceID: r.ID, AccountID: r.AccountID, SourceID: r.SourceID, Enabled: r.Enabled, Revision: 1, ResolverRevision: 1, State: "registered"}
		byKey := make(map[string]storedGrant, len(r.Grants))
		for _, g := range r.Grants {
			byKey[grantKey(g.RouteInstanceID, g.Mode)] = storedGrant{Grant: g, Revision: 1}
		}
		st.d.grants[r.ID] = byKey
	}
	log.Info("credential state loaded", "sources", len(st.d.sources), "references", len(st.d.refs))
	return st, nil
}

// mutate applies fn to a copy of the durable state and, when persist is set,
// writes the copy to settings.json before adopting it. A failed fn or write
// leaves the live state untouched.
func (s *credState) mutate(persist bool, fn func(d *durable, gens map[string]map[int64]generationRow) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.d.clone()
	gens := cloneGenerations(s.gens)
	if err := fn(&next, gens); err != nil {
		return err
	}
	if persist && !s.staged {
		if err := s.settings.Write(credentialsSection, next.wire()); err != nil {
			s.log.Error("credential state write failed", "effect", "the credential change was not saved and is refused; the previous state stays in force", "cause", err.Error())
			return storageFailure("settings_write")
		}
	}
	s.d, s.gens = next, gens
	return nil
}

func (s *credState) source(id string) (SourceRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.d.sources[id]; ok {
		return v, nil
	}
	return SourceRecord{}, errNotFound
}

func (s *credState) reference(id string) (storedReference, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.d.refs[id]; ok {
		return v, nil
	}
	return storedReference{}, errNotFound
}

func (s *credState) grant(referenceID, route, mode string) (storedGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.d.grants[referenceID][route+"\x00"+mode]; ok {
		return v, nil
	}
	return storedGrant{}, errNotFound
}

func (s *credState) grantsOf(referenceID string) []storedGrant {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sortedGrants(s.d.grants[referenceID])
}

func (s *credState) generation(referenceID string, n int64) (*generationRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if row, ok := s.gens[referenceID][n]; ok {
		return &row, nil
	}
	return nil, errNotFound
}

func (s *credState) maxGeneration(referenceID string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var max int64
	for n := range s.gens[referenceID] {
		if n > max {
			max = n
		}
	}
	return max
}

func (s *credState) sources() []SourceRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SourceRecord, 0, len(s.d.sources))
	for _, v := range s.d.sources {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SourceID < out[j].SourceID })
	return out
}

// enabledSourceAt names the account of an enabled source of this kind that
// already reads this exact locator.
func (s *credState) enabledSourceAt(kind string, locator Locator) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.d.sources {
		if v.Enabled && v.Kind == kind && v.Locator == locator {
			return v.AccountID, true
		}
	}
	return "", false
}
