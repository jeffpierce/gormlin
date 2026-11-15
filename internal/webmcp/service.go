// Package webmcp is the host service of WebMCP: the registry of what each tab's
// page registered, the consent and grant authority, the call broker that runs a
// tool on the page and the operator surface (seam.WebMCPOperator). The page
// channel arrives through seam.WebMCPPageSink and leaves through
// seam.WebMCPPagePort; the agent reaches it through internal/tools/webmcp.
//
// All page input is hostile: bodies are decoded and validated once at the
// boundary (inbound.go), and nothing a page wrote reaches a log, an audit line
// or an error. Every failure the host authors is a *seam.WebMCPError.
package webmcp

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Config is everything the service depends on, injected by the join.
type Config struct {
	Pages    seam.WebMCPPagePort
	Tabs     Tabs
	Settings Settings
	Palace   Palace
	// RedactURL is shell.RedactNavigationURL: the only form of a page URL that
	// is shown to the operator or the agent, logged or audited.
	RedactURL func(string) string
	Log       *slog.Logger
}

// Service implements seam.WebMCPPageSink and seam.WebMCPOperator.
type Service struct {
	cfg Config
	log *slog.Logger

	// mu guards everything below it except where a field says otherwise. It is
	// held only for map and slice work, never across a Post, a file write or a
	// wait.
	closeRevision uint64 // orders tab-owner lookup against closure, without retaining tombstones
	mu            sync.Mutex
	entries       map[int32]*entry
	queue         []inboundRecord
	perTab        map[int32]int
	slots         map[int32]inboundRecord
	calls         map[string]*call // by call_id
	byTab         map[int32]*call  // the one in-flight call of a tab
	consents      map[seam.OpaqueID]*pendingConsent
	opens         map[seam.OpaqueID]*openInteraction
	answers       answerLedger

	wake              chan struct{}
	sink              stateSinkRef
	grantsMu          sync.Mutex // serializes read-modify-write of the grants section
	forgetMu          sync.Mutex // makes a forget and its idempotency record one step
	index             *indexWriter
	watch             grantWatch
	closing           bool
	stopped           bool
	callsChanged      chan struct{}
	lifetime          context.Context
	stopLifetime      context.CancelFunc // immutable after New
	stopOnce          sync.Once          // owns permanent cancellation; safe without mu
	retired           chan struct{}      // immutable actual producer completion channel
	producersReturned uint8
}

var (
	_ seam.WebMCPPageSink = (*Service)(nil)
	_ seam.WebMCPOperator = (*Service)(nil)
)

// New builds the service and starts its inbound worker and Palace index writer.
// Lifetime cancellation fences admission; inbound observation retains existing
// call/native owners until their exact settlement, rather than abandoning them.
func New(ctx context.Context, cfg Config) (*Service, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	switch {
	case cfg.Pages == nil:
		return nil, errors.New("webmcp: page port is required")
	case cfg.Tabs == nil:
		return nil, errors.New("webmcp: tabs are required")
	case cfg.Settings == nil:
		return nil, errors.New("webmcp: settings are required")
	case cfg.Palace == nil:
		return nil, errors.New("webmcp: palace is required")
	case cfg.RedactURL == nil:
		return nil, errors.New("webmcp: url redaction is required")
	}
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	lifetime, stopLifetime := context.WithCancel(ctx)
	s := &Service{
		cfg: cfg, log: log.With("module", string(seam.ModuleBrowserWebMCP)),
		entries: map[int32]*entry{}, perTab: map[int32]int{}, slots: map[int32]inboundRecord{},
		calls: map[string]*call{}, byTab: map[int32]*call{},
		consents: map[seam.OpaqueID]*pendingConsent{}, opens: map[seam.OpaqueID]*openInteraction{},
		wake:         make(chan struct{}, 1),
		callsChanged: make(chan struct{}),
		lifetime:     lifetime,
		stopLifetime: stopLifetime,
		retired:      make(chan struct{}),
	}
	s.index = newIndexWriter(s)
	s.log.Info("webmcp service started", "receipt", true)
	s.startProducers()
	return s, nil
}
