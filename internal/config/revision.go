package config

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
	"sync"
)

// Snapshot is an immutable view of the configuration authority at one
// in-process revision (a counter that restarts at 1 each boot). The authority copies every slice before storing or returning it.
type Snapshot struct {
	Config   Config
	Revision uint64
	// Source is the trusted entry point that created this revision.
	// It is observer metadata only; consumers must not use it to authorize work.
	Source string
}

// ImmutableFieldError reports an attempt to live-apply a field that is not
// mutable in this first configuration authority.
type ImmutableFieldError struct {
	Field string
}

// Error implements error.
func (e *ImmutableFieldError) Error() string {
	if e == nil {
		return "configuration field is immutable"
	}
	return fmt.Sprintf("configuration field %q is immutable", e.Field)
}

type subscriber struct {
	id    uint64
	fn    func(Snapshot)
	name  string
	apply func(Snapshot) error
}

// Authority owns the live configuration and its monotonically increasing
// revision. State reads and writes are protected by mu. applyMu keeps one
// complete apply, including synchronous notifications, ahead of the next
// apply so subscribers observe revisions in order.
type Authority struct {
	mu     sync.RWMutex
	ledger *ledger.Ledger

	applyMu sync.Mutex
	// writeMu serializes publication of a new configuration (durable.go
	// publish). It replaces the ledger writer that used to order commits.
	writeMu  sync.Mutex
	config   Config
	revision uint64
	// source is the trusted entry point of the last applied change.
	source string
	log    *slog.Logger

	nextSubscriberID            uint64
	subscribers                 []subscriber
	consumerQueue               chan consumerRequest
	consumerStop                chan struct{}
	consumerDone                chan struct{}
	closeOnce                   sync.Once
	controlDelegate             ControlDelegate
	palaceProfilesBindingMu     sync.Mutex
	palaceProfilesProjection    PalaceProfilesProjection
	palaceProfilesWriter        PalaceProfilesWriter
	palaceProfilesLastConfig    []seam.PalaceProfile
	palaceProfilesLastNative    []seam.PalaceProfile
	palaceProfilesNativeValid   bool
	palaceProfilesBindingID     uint64
	palaceProfilesConsumerBound bool
	standingAgentsMu            sync.RWMutex
	standingAgents              seam.StandingAgentEntries
	execRuntimeStateReader      ExecRuntimeStateReader
	// palaceToolFaceRuntime is ruling 70's composition fact, reported once by
	// cmd/gormlin/toolface.go. Nil means no composition root has reported, which
	// is a third state and not "no face" — see
	// palace_tool_face_next_start.go, which owns every read and write of it.
	palaceToolFaceRuntime *bool
}

// NewAuthority creates an authority at revision 1. The input configuration is
// copied, so later mutation of c or c.DebugModules cannot change the authority.
func NewAuthority(c Config, log *slog.Logger) *Authority {
	if log == nil {
		log = slog.Default()
	}
	return &Authority{
		config:   cloneConfig(c),
		revision: 1,
		log:      log,
	}
}

// Current returns an immutable copy of the currently active configuration.
func (a *Authority) Current() Snapshot {
	a.mu.RLock()
	snapshot := a.snapshotLocked()
	a.mu.RUnlock()
	if err := a.projectPalaceProfiles(context.Background(), &snapshot); err != nil {
		a.mu.RLock()
		if a.palaceProfilesNativeValid {
			snapshot.Config.PalaceProfiles = seam.ClonePalaceProfiles(a.palaceProfilesLastNative)
		}
		a.mu.RUnlock()
	}
	return snapshot
}

// ApplyDebugModules validates and atomically publishes a new debug-module
// selection. Subscribers are called synchronously, in registration order,
// after the receipt has been logged. A subscriber panic is isolated and
// recorded rather than returned to the caller.
func (a *Authority) ApplyDebugModules(mods []string) (Snapshot, error) {
	if a.ledger != nil {
		ctx := context.Background()
		snap, err := a.Read(ctx)
		if err != nil {
			return Snapshot{}, err
		}
		r, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), ExpectedRevision: snap.Revision,
			Patch: seam.ConfigPatch{DebugModules: &mods}, Source: "host-debug"})
		if err != nil {
			return Snapshot{}, err
		}
		if r.Outcome != "applied" {
			return Snapshot{}, configError(r.ErrorCode, "apply_rejected", r.Message)
		}
		return a.Read(ctx)
	}
	for _, mod := range mods {
		if mod == "" {
			return a.Current(), fmt.Errorf("debug module names must not be empty")
		}
	}

	a.applyMu.Lock()
	defer a.applyMu.Unlock()

	a.mu.Lock()
	old := a.snapshotLocked()
	updated := a.config
	updated.DebugModules = cloneStrings(mods)
	a.config = updated
	a.revision++
	current := a.snapshotLocked()
	subscribers := append([]subscriber(nil), a.subscribers...)
	a.mu.Unlock()

	a.log.Info("configuration applied", "module", "config", "receipt", true,
		"revision", current.Revision, "field", "DebugModules",
		"old", old.Config.DebugModules, "new", current.Config.DebugModules)

	for _, sub := range subscribers {
		a.notify(sub.fn, current)
	}
	return current, nil
}

// Subscribe registers fn for synchronous notification after each successful
// apply and returns an idempotent function that removes the subscription.
func (a *Authority) Subscribe(fn func(Snapshot)) (unsubscribe func()) {
	a.mu.Lock()
	a.nextSubscriberID++
	id := a.nextSubscriberID
	a.subscribers = append(a.subscribers, subscriber{id: id, fn: fn})
	a.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			for i, sub := range a.subscribers {
				if sub.id != id {
					continue
				}
				a.subscribers = append(a.subscribers[:i], a.subscribers[i+1:]...)
				return
			}
		})
	}
}

func (a *Authority) snapshotLocked() Snapshot {
	return Snapshot{
		Config:   cloneConfig(a.config),
		Revision: a.revision,
		Source:   a.source,
	}
}

func (a *Authority) notify(fn func(Snapshot), snapshot Snapshot) {
	returned := false
	defer func() {
		if returned {
			return
		}
		panicValue := recover()
		a.log.Error("configuration subscriber panicked", "module", "config", "receipt", true,
			"panic", panicValue)
	}()

	fn(cloneSnapshot(snapshot))
	returned = true
}

func cloneSnapshot(snapshot Snapshot) Snapshot {
	snapshot.Config = cloneConfig(snapshot.Config)
	return snapshot
}

func cloneConfig(c Config) Config {
	c.ConversationPermissionTiers = seam.ClonePermissionTierMap(c.ConversationPermissionTiers)
	c.Composer = cloneComposer(c.Composer)
	// BrowserHomepage is immutable as a string; no clone is needed, unlike
	// the other snapshot-owned fields below. Noted explicitly so future
	// additions do not get mistaken for shared mutable configuration.
	c.DebugModules = cloneStrings(c.DebugModules)
	c.ReviewCoAuthorLines = cloneStrings(c.ReviewCoAuthorLines)
	c.SkillsDirectories = cloneStrings(c.SkillsDirectories)
	c.EditorArguments = cloneStrings(c.EditorArguments)
	if c.ContextCompaction != nil {
		policy := *c.ContextCompaction
		c.ContextCompaction = &policy
	}
	if c.CronEnabled != nil {
		enabled := *c.CronEnabled
		c.CronEnabled = &enabled
	}
	c.PalaceToolFaces = ClonePalaceToolFaces(c.PalaceToolFaces)
	// PalaceSimilarity is four scalars and needs no clone; PalaceProfiles holds a
	// slice per profile and does. Noted explicitly beside the copy so a future
	// knob with a slice in it is not mistaken for shared mutable configuration.
	c.PalaceProfiles = seam.ClonePalaceProfiles(c.PalaceProfiles)
	c.MCPServers = cloneMCPServers(c.MCPServers)
	c.BillingSources = cloneBillingSources(c.BillingSources)
	c.Bindings = append(c.Bindings[:0:0], c.Bindings...)
	c.RequestLimits = append(c.RequestLimits[:0:0], c.RequestLimits...)
	c.TimeLimits = append(c.TimeLimits[:0:0], c.TimeLimits...)
	c.MoneyLimits = append(c.MoneyLimits[:0:0], c.MoneyLimits...)
	if c.BootstrapFileLayer != nil {
		layers := make(map[string]string, len(c.BootstrapFileLayer))
		for key, hash := range c.BootstrapFileLayer {
			layers[key] = hash
		}
		c.BootstrapFileLayer = layers
	}
	if c.Providers != nil {
		state := c.Providers.DeepCopy()
		c.Providers = &state
	}
	if c.StandingAgentRevisions != nil {
		values := make(map[string]uint64, len(c.StandingAgentRevisions))
		for key, value := range c.StandingAgentRevisions {
			values[key] = value
		}
		c.StandingAgentRevisions = values
	}
	if c.Tools.ExecRuntimes != nil {
		values := make(map[string]string, len(c.Tools.ExecRuntimes))
		for key, value := range c.Tools.ExecRuntimes {
			values[key] = value
		}
		c.Tools.ExecRuntimes = values
	}
	return c
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	copyOfValues := make([]string, len(values))
	copy(copyOfValues, values)
	return copyOfValues
}
