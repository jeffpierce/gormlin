package credentialauthority

import (
	"encoding/json"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// OAuthCoordinate distinguishes pre-enrollment discovery from an exact enrolled
// account. Locator is the selected vendor store, including its store kind. It
// never reaches a diagnostic. Sharing that explicit store shares its session,
// not the identity or billing route of the Gormlin accounts using it.
type OAuthCoordinate struct {
	SourceID  string `json:"source_id"`
	AccountID string `json:"account_id,omitempty"`
	Provider  string `json:"provider"`
	Route     string `json:"route"`
	Locator   string `json:"locator"`
	Discovery bool   `json:"discovery,omitempty"`
}

func (OAuthCoordinate) String() string     { return "OAuthCoordinate{redacted}" }
func (c OAuthCoordinate) GoString() string { return c.String() }

func (c OAuthCoordinate) valid() bool {
	return c.SourceID != "" && c.Provider == "anthropic" && c.Route == providerconfig.RouteTypeAnthropicSubscriptionMessages && c.Locator != "" && (c.Discovery == (c.AccountID == ""))
}

// OAuthBundle is a private refresh result, not an API key or a credential
// reference generation. Baseline identifies the external tuple from which this
// session descended, solely for selecting between it and a newer external login.
type OAuthBundle struct {
	Coordinate OAuthCoordinate `json:"coordinate"`
	Baseline   [32]byte        `json:"baseline"`
	Sequence   uint64          `json:"sequence"`
	Document   []byte          `json:"document"`
}

func (OAuthBundle) String() string     { return "OAuthBundle{redacted}" }
func (b OAuthBundle) GoString() string { return b.String() }
func (OAuthBundle) MarshalJSON() ([]byte, error) {
	return nil, errors.New("OAuth bundles cannot be serialized outside their owner")
}

type oauthPending struct {
	bundle        OAuthBundle
	blob          []byte
	protectionErr error
	failed        bool
}

// OAuthBundleStore owns typed refreshed sessions in the existing settings home.
// Each row is assigned to its caller's exact coordinate. A caller can adopt the
// newest row for the same explicitly selected vendor store and external baseline
// in this profile, including a discovery row before enrollment. Sibling rows are
// never rewritten by that adoption. No external credential store is written.
type OAuthBundleStore struct {
	mu       sync.Mutex
	homes    *homes.Homes
	log      *slog.Logger
	pending  map[OAuthCoordinate]*oauthPending
	sequence uint64
	protect  func(string, []byte) (string, error) // nil selects the platform owner
	stop     chan struct{}
	once     sync.Once
}

func NewOAuthBundleStore(h *homes.Homes, log *slog.Logger) *OAuthBundleStore {
	if log == nil {
		log = slog.Default()
	}
	return &OAuthBundleStore{homes: h, log: log, pending: make(map[OAuthCoordinate]*oauthPending), stop: make(chan struct{})}
}

func sameOAuthSession(a, b OAuthCoordinate) bool {
	return a.Provider == b.Provider && a.Route == b.Route && a.Locator == b.Locator
}

// Load requires a freshly observed external baseline. An unreadable external
// source cannot certify which account is selected. The caller owns the copy.
func (s *OAuthBundleStore) Load(c OAuthCoordinate, baseline [32]byte) ([]byte, error) {
	if s == nil || !c.valid() {
		return nil, errors.New("OAuth retention coordinate unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best OAuthBundle
	choose := func(b OAuthBundle) {
		if sameOAuthSession(c, b.Coordinate) && b.Baseline == baseline && b.Sequence >= best.Sequence {
			clear(best.Document)
			best = b
			best.Document = append([]byte(nil), b.Document...)
		}
	}
	doc, err := s.readOAuthRows()
	defer clearOAuthRows(doc)
	if err == nil {
		for _, row := range doc.Rows {
			if !sameOAuthSession(c, row.Coordinate) {
				continue
			}
			b, openErr := openOAuthRow(row)
			if openErr != nil {
				err = errors.Join(err, openErr)
				continue
			}
			choose(b)
			clear(b.Document)
		}
	}
	for _, p := range s.pending {
		if sameOAuthSession(c, p.bundle.Coordinate) && p.bundle.Baseline == baseline {
			// Pending results were received in this process after the durable
			// version, even when the settings read failed during retention.
			clear(best.Document)
			best = p.bundle
			best.Document = append([]byte(nil), p.bundle.Document...)
		}
	}
	if len(best.Document) > 0 {
		// A pending response supersedes disk, but an unreadable durable row
		// might be newer than the readable one. Never rotate that older token.
		for _, p := range s.pending {
			if sameOAuthSession(c, p.bundle.Coordinate) && p.bundle.Baseline == baseline {
				return best.Document, nil
			}
		}
		if err != nil {
			clear(best.Document)
			return nil, err
		}
		return best.Document, nil
	}
	return nil, err
}

// Retain takes a private copy BEFORE considering the original caller's
// cancellation. Publication and retry belong to this store, not that request.
// A failed save never destroys the only returned refresh token.
func (s *OAuthBundleStore) Retain(c OAuthCoordinate, baseline [32]byte, data []byte) error {
	if s == nil || !c.valid() || len(data) == 0 {
		return errors.New("OAuth retention coordinate unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sequence++
	p := &oauthPending{bundle: OAuthBundle{Coordinate: c, Baseline: baseline, Sequence: s.sequence, Document: append([]byte(nil), data...)}}
	// Retain prior published versions. Superseded in-memory versions are safe to
	// clear only after their replacement has been copied into the owner.
	for oldCoordinate, old := range s.pending {
		if oldCoordinate == c || (sameOAuthSession(c, oldCoordinate) && old.bundle.Baseline == baseline) {
			clear(old.bundle.Document)
			clear(old.blob)
			delete(s.pending, oldCoordinate)
		}
	}
	s.pending[c] = p
	err := s.publishOAuth(p)
	if err == nil {
		delete(s.pending, c)
		clear(p.bundle.Document)
		clear(p.blob)
		return nil
	}
	s.oauthWriteFailure(p)
	go s.retryOAuth(c, p)
	return err
}

func (s *OAuthBundleStore) retryOAuth(c OAuthCoordinate, p *oauthPending) {
	wait := oauthRetryDelay
	for {
		if !waitOAuthRetry(s.stop, wait) {
			return
		}
		s.mu.Lock()
		if s.pending[c] != p {
			s.mu.Unlock()
			return
		}
		err := s.publishOAuth(p)
		if err == nil {
			delete(s.pending, c)
			clear(p.bundle.Document)
			clear(p.blob)
			s.mu.Unlock()
			return
		}
		s.oauthWriteFailure(p)
		s.mu.Unlock()
		if wait < oauthMaxRetryDelay {
			wait *= 2
			if wait > oauthMaxRetryDelay {
				wait = oauthMaxRetryDelay
			}
		}
	}
}

// Close stops retry after accepted work has drained. Pending material is not
// silently called durable; shutdown reports the remaining restart-loss risk.
func (s *OAuthBundleStore) Close() error {
	if s == nil {
		return nil
	}
	s.once.Do(func() { close(s.stop) })
	s.mu.Lock()
	defer s.mu.Unlock()
	var result error
	for c, p := range s.pending {
		if err := s.publishOAuth(p); err != nil {
			result = errors.Join(result, errors.New("refreshed OAuth session is retained only in memory and may be lost on exit"))
			continue
		}
		delete(s.pending, c)
		clear(p.bundle.Document)
		clear(p.blob)
	}
	return result
}

// encodeOAuthBundle deliberately uses a private wire type. No public diagnostic
// or config projection may serialize the token-bearing bundle.
func encodeOAuthBundle(b OAuthBundle) ([]byte, error) {
	type wire OAuthBundle
	return json.Marshal(wire(b))
}
