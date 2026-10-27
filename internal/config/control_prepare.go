package config

import (
	"context"
	"math"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// configAppliedMessage is the message an APPLIED settings receipt carries. It is a
// named constant because ruling 70's note is appended to it
// (palace_tool_face_next_start.go), and a test that asserted the composed message
// against its own copy of this sentence would keep passing after the sentence
// changed.
const configAppliedMessage = "Settings saved. Work already accepted keeps its earlier settings."

// PreparedControlChange is an immutable preparation of the existing settings
// command. Source and endpoint stay owned by config. Nothing about a command is
// remembered after it is applied, so a prepared change never replays.
type PreparedControlChange struct {
	authority   *Authority
	command     seam.ConfigApplyCommand
	receipt     seam.ConfigApplyReceipt
	next        *Snapshot
	facesBefore []seam.FaceConfig
	replay      bool
}

func (p *PreparedControlChange) Snapshot() (Snapshot, bool) {
	if p == nil || p.next == nil {
		return Snapshot{}, false
	}
	return cloneSnapshot(*p.next), true
}
func (p *PreparedControlChange) Receipt() seam.ConfigApplyReceipt {
	if p == nil {
		return seam.ConfigApplyReceipt{}
	}
	return cloneControlReceipt(p.receipt)
}
func (p *PreparedControlChange) Replayed() bool { return p != nil && p.replay }

// PrepareControlChange performs only validation against the live configuration,
// with no notifications or runtime publication.
func (a *Authority) PrepareControlChange(ctx context.Context, cmd seam.ConfigApplyCommand) (*PreparedControlChange, error) {
	if a == nil || a.ledger == nil {
		return nil, configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	return a.prepareControl(ctx, cloneControlCommand(cmd))
}

func (a *Authority) prepareControl(_ context.Context, cmd seam.ConfigApplyCommand) (*PreparedControlChange, error) {
	p := &PreparedControlChange{authority: a, command: cmd}
	live, err := a.activeSnapshot()
	if err != nil {
		return nil, err
	}
	revision := live.Revision
	p.receipt = seam.ConfigApplyReceipt{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ExpectedRevision: cmd.ExpectedRevision, ObservedRevision: revision, Outcome: "rejected", CreatedAt: time.Now().UTC(), ConsumerErrors: []string{}}
	if cmd.ExpectedRevision != revision {
		p.receipt.ErrorCode, p.receipt.Message = seam.CodeConfigStale, "Settings changed. Refresh to review the saved settings before saving your draft."
		a.log.Info("configuration action stale", "module", "config", "command_id", cmd.CommandID, "source", cmd.Source,
			"expected_revision", cmd.ExpectedRevision, "live_revision", revision)
		return p, nil
	}
	next := live
	// Captured BEFORE the patch, because ruling 70's condition is a TRANSITION
	// (disabled -> enabled) and the post-patch value alone cannot tell an enable
	// from an edit of a face that was already on.
	facesBefore := ClonePalaceToolFaces(next.Config.PalaceToolFaces)
	if cmd.FileInput != nil {
		var issues []fileInputIssue
		next.Config, issues, _, err = applyBootstrapFileInput(next.Config, cmd.FileInput, false)
		if err != nil {
			return nil, err
		}
		for _, issue := range issues {
			a.log.Warn("configuration file key skipped", "module", "config", "field", issue.Field, "cause", issue.Cause, "file_digest", cmd.FileInput.Digest)
		}
	}
	patchCommand := cmd
	patchCommand.FileInput = nil
	if configPatchCount(cmd.Patch) == 0 {
		next.Config, err = validateSnapshot(next.Config)
	} else {
		next.Config, err = applyPatch(next.Config, patchCommand)
	}
	if err != nil {
		p.receipt.ErrorCode, p.receipt.Message = seam.CodeConfigInvalid, err.Error()
		a.log.Info("configuration action rejected", "module", "config", "command_id", cmd.CommandID, "source", cmd.Source,
			"revision", revision, "cause", err.Error())
		if cmd.Patch.PalaceToolFaces != nil || cmd.Patch.PalaceToolFace != nil {
			a.logPalaceToolFaceRefusal(cmd, p.receipt.ObservedRevision, err)
		}
		return p, nil
	}
	if revision >= math.MaxInt64 {
		p.receipt.ErrorCode, p.receipt.Message = seam.CodeConfigInvalid, "The settings revision cannot advance."
		return p, nil
	}
	next.Revision++
	p.next = &next
	p.facesBefore = facesBefore
	result := next.Revision
	p.receipt.Outcome, p.receipt.Message, p.receipt.ResultingRevision = "applied", configAppliedMessage, &result
	// Ruling 70: an accepted edit whose EFFECT is deferred says so on its own
	// receipt. It runs after the outcome is set because the note is only ever
	// added to an applied receipt (palace_tool_face_next_start.go).
	a.notePalaceToolFacesNextStart(&p.receipt, facesBefore, next.Config.PalaceToolFaces)
	return p, nil
}

// ApplyPreparedControlTx re-prepares the command against the live configuration
// and, if it still applies, saves and publishes it. The transaction argument is
// unused (callers may pass nil); the change is live when this returns, so a
// caller composing it with other work must undo that work on its own failure.
// No consumer delivery or success logging occurs here.
func (a *Authority) ApplyPreparedControlTx(ctx context.Context, _ *ledger.WriteTx, p *PreparedControlChange) (seam.ConfigApplyReceipt, error) {
	return a.applyPreparedControl(ctx, p, nil)
}

// ApplyPreparedControlSnapshotTx applies a settings action with a provider
// coordinator's final candidate snapshot as the one resulting revision.
func (a *Authority) ApplyPreparedControlSnapshotTx(ctx context.Context, _ *ledger.WriteTx, p *PreparedControlChange, final Snapshot) (seam.ConfigApplyReceipt, error) {
	return a.applyPreparedControl(ctx, p, &final)
}

func (a *Authority) applyPreparedControl(ctx context.Context, p *PreparedControlChange, final *Snapshot) (seam.ConfigApplyReceipt, error) {
	if a == nil || a.ledger == nil || p == nil || p.authority != a {
		return seam.ConfigApplyReceipt{}, credentialConfigMismatch("control_candidate_owner")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	return a.applyPreparedControlLocked(ctx, p, final)
}

// applyPreparedControlLocked is applyPreparedControl for a caller that already
// holds writeMu (the provider command apply).
func (a *Authority) applyPreparedControlLocked(ctx context.Context, p *PreparedControlChange, final *Snapshot) (seam.ConfigApplyReceipt, error) {
	fresh, err := a.prepareControl(ctx, cloneControlCommand(p.command))
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	// Keep the prepared receipt identity when the same expected revision survived.
	if fresh.receipt.ObservedRevision == p.receipt.ObservedRevision {
		fresh.receipt.ReceiptID = p.receipt.ReceiptID
		fresh.receipt.CreatedAt = p.receipt.CreatedAt
	}
	if final != nil {
		if fresh.next == nil || final.Revision != fresh.next.Revision || final.Config.BootstrapFileDigest != fresh.next.Config.BootstrapFileDigest {
			return seam.ConfigApplyReceipt{}, configError(seam.CodeConfigConflict, "joined_control_snapshot", "The joined settings snapshot does not match its prepared action.")
		}
		joined := cloneSnapshot(*final)
		joined.Config.BootstrapFileLayer = cloneFileLayer(fresh.next.Config.BootstrapFileLayer)
		fresh.next = &joined
	}
	if fresh.next != nil {
		if err := a.publishLocked(*fresh.next, p.command.Source); err != nil {
			return seam.ConfigApplyReceipt{}, err
		}
	}
	return cloneControlReceipt(fresh.receipt), nil
}
