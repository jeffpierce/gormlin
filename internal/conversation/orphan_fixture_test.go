package conversation

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type orphanFixture struct {
	store           *Store
	ledger          *homes.Homes
	owner, observer seam.AttachmentCoordinate
	request         seam.OrphanInspectRequest
	command         seam.SendCommand
	accepted        seam.Accepted
	identity        seam.HostProcessIdentity
	state           *string
	observations    *int
}

func makeOrphanFixture(t *testing.T, register bool) orphanFixture {
	t.Helper()
	ctx := context.Background()
	l, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "orphan.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	open := func(host seam.OpaqueID) seam.AttachmentCoordinate {
		e, err := s.OpenEndpoint(ctx, host)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: e}, ConversationID: route.Target.ConversationID})
		if err != nil {
			t.Fatal(err)
		}
		return seam.AttachmentCoordinate{Endpoint: e, AttachmentID: r.Attachment.AttachmentID, AttachmentRevision: r.Attachment.Revision, ConversationID: route.Target.ConversationID}
	}
	owner, observer := open("original"), open("recovery")
	id := seam.HostProcessIdentity{MachineID: "synthetic-machine", PID: 12345, CreationToken: "synthetic-start"}
	if register {
		if err = s.RegisterEndpointProcess(ctx, owner.Endpoint, id); err != nil {
			t.Fatal(err)
		}
	}
	binding, err := catalog.FirstBinding()
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.SendCommand{CommandID: "original-command", StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID, ConversationHeadID: route.Target.HeadID, ExpectedConversationGeneration: route.Target.Generation, MessageID: "original-message", Input: seam.TextContent("Retained synthetic input"), ModelBindingID: binding.Coordinate.ModelBindingID, ExecutionMode: binding.Coordinate.ExecutionMode, Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: owner}}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "original-operation", CreatedAt: time.Now().UTC()}, CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, State: seam.AcceptanceAccepted, SelectedBinding: binding.Coordinate}
	if err = s.BeginDispatch(ctx, cmd, accepted); err != nil {
		t.Fatal(err)
	}
	if err = s.MarkDispatchStarted(ctx, accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	state, calls := "alive", 0
	s.SetHostProcessObserver(func(ctx context.Context, got seam.HostProcessIdentity) seam.HostProcessObservation {
		calls++
		if got != id {
			t.Fatal("observer received a different retained identity")
		}
		// The observer is outside both read and write ledger transactions.
		tx, err := l.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		tx.Rollback()
		return seam.HostProcessObservation{State: state, Reason: "synthetic_support_only", ObservedAt: time.Now().UTC()}
	})
	return orphanFixture{store: s, ledger: l, owner: owner, observer: observer, command: cmd, accepted: accepted, identity: id, state: &state, observations: &calls, request: seam.OrphanInspectRequest{AttachmentCoordinate: observer, OperationID: accepted.OperationID, ExpectedHeadID: cmd.ConversationHeadID, ExpectedGeneration: cmd.ExpectedConversationGeneration}}
}

func (f orphanFixture) releaseCommand(observation seam.OpaqueID) seam.OrphanReleaseCommand {
	return seam.OrphanReleaseCommand{OrphanInspectRequest: f.request, CommandID: "release-command", ObservationID: observation, AcknowledgeUncertainty: true}
}
