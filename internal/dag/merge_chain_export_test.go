package dag

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MergeChain is a held fan-in conflict on a real Store with a real Git repository, for the external test that
// drives it through dagcontrol, the conversation inbox and the owner's merge_conflict tools.
type MergeChain struct {
	f     *mergeResolutionFixture
	Store *Store
	Key   MergeConflictKey
}

func NewMergeChain(t *testing.T) *MergeChain {
	f := newMergeResolutionFixture(t, false)
	return &MergeChain{f: f, Store: f.store, Key: f.key}
}

func (m *MergeChain) Homes() *homes.Homes { return m.f.store.homes }

// Bind gives the run its real owner (submitting conversation, principal, parent binding) and the stores a
// real conversation store, as the host composes them.
func (m *MergeChain) Bind(conv *conversation.Store, auth *config.Authority, log *slog.Logger, parent seam.ConversationCoordinate, principal seam.OpaqueID, binding seam.WorkBindingIntent) error {
	s := m.f.store
	s.conversations, s.configuration, s.log, s.lifetime = conv, auth, log, m.f.ctx
	return s.mutate(m.Key.RunID, func(r *runDoc) error {
		r.Parent, r.Principal, r.GoalID, r.GoalRevision = parent, string(principal), "", 0
		r.ParentBinding = dagSelection{Binding: binding}
		return nil
	})
}

// Git runs Git in the fixture's repository, as the orchestrator does in its own checkout.
func (m *MergeChain) Git(args ...string) string { return m.f.git(m.f.repo, args...) }

func (m *MergeChain) ReadyTaskIDs() ([]seam.OpaqueID, error) {
	return m.Store.readyTaskIDs(m.Key.RunID)
}
