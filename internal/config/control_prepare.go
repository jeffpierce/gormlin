package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// configAppliedMessage is the message an APPLIED settings receipt carries. It is a
// named constant because the next-start note is appended to it
// (palace_tool_face_next_start.go), and a test that asserted the composed message
// against its own copy of this sentence would keep passing after the sentence
// changed.
const configAppliedMessage = "Settings saved."

// PreparedControlChange is an immutable preparation of the existing settings
// command. Source and endpoint stay owned by config.
type PreparedControlChange struct {
	authority   *Authority
	command     seam.ConfigApplyCommand
	receipt     seam.ConfigApplyReceipt
	next        *Snapshot
	facesBefore []seam.FaceConfig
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

func (a *Authority) prepareControl(_ context.Context, cmd seam.ConfigApplyCommand) (*PreparedControlChange, error) {
	live, err := a.activeSnapshot()
	if err != nil {
		return nil, err
	}
	return a.prepareControlSnapshot(cmd, live)
}

func (a *Authority) prepareControlSnapshot(cmd seam.ConfigApplyCommand, live Snapshot) (*PreparedControlChange, error) {
	p := &PreparedControlChange{authority: a, command: cmd}
	var err error
	revision := live.Revision
	// Every patch applies to the live revision; there is no caller revision to
	// match (gormlin:189). Item names the one item a per-item patch acts on.
	p.receipt = seam.ConfigApplyReceipt{CommandID: cmd.CommandID, ObservedRevision: revision, Outcome: "rejected", ConsumerErrors: []string{},
		Item: configItemChange(cmd.Patch, live.Config)}
	if alreadyRemovedOnly(cmd, p.receipt.Item) {
		// Removing an item that is already gone is a success with no new revision.
		p.receipt.Outcome, p.receipt.Message, p.receipt.ResultingRevision = "applied", configItemAlreadyRemovedMessage, &revision
		return p, nil
	}
	next := live
	// Captured BEFORE the patch, because the next-start condition is a TRANSITION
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
			a.log.Warn("configuration file key skipped", "effect", "the skipped key is not applied; the rest of the file input is", "module", "config", "field", issue.Field, "cause", issue.Cause, "file_digest", cmd.FileInput.Digest)
		}
	}
	patchCommand := cmd
	patchCommand.FileInput = nil
	// A lone SecurityBase is not "no patch": applyPatch refuses it by name.
	if configPatchCount(cmd.Patch) == 0 && cmd.Patch.SecurityBase == nil {
		next.Config, err = validateSnapshot(next.Config)
	} else {
		next.Config, err = applyPatch(next.Config, patchCommand)
	}
	if err != nil {
		// The code travels in ErrorCode; Message is the sentence alone. TypedError.Error() is "CODE: sentence", so
		// using it here put the code on screen twice ("ERR-CONFIG-INVALID: ERR-CONFIG-INVALID: …", witnessed 2026-11-07).
		p.receipt.ErrorCode, p.receipt.Message = patchErrorCode(err), typedMessage(err, err.Error())
		a.log.Info("configuration action rejected", "module", "config", "command_id", cmd.CommandID, "source", cmd.Source,
			"revision", revision, "cause", err.Error())
		if cmd.Patch.PalaceToolFaces != nil || cmd.Patch.PalaceToolFace != nil {
			a.logPalaceToolFaceRefusal(cmd, p.receipt.ObservedRevision, err)
		}
		return p, nil
	}
	next.Revision++
	next.Source = cmd.Source
	next.palaceProfilesEdit = cmd.Patch.PalaceProfiles != nil
	p.next = &next
	p.facesBefore = facesBefore
	result := next.Revision
	p.receipt.Outcome, p.receipt.Message, p.receipt.ResultingRevision = "applied", configAppliedMessage, &result
	// An accepted edit whose EFFECT is deferred says so on its own
	// receipt. It runs after the outcome is set because the note is only ever
	// added to an applied receipt (palace_tool_face_next_start.go).
	a.notePalaceToolFacesNextStart(&p.receipt, facesBefore, next.Config.PalaceToolFaces)
	return p, nil
}

// ApplyPreparedControl re-prepares the command against the live configuration
// and, if it still applies, saves and publishes it. The change is live when this returns, so a
// caller composing it with other work must undo that work on its own failure.
// No consumer delivery or success logging occurs here.
func (a *Authority) ApplyPreparedControl(ctx context.Context, p *PreparedControlChange) (seam.ConfigApplyReceipt, error) {
	fresh, err := a.applyPreparedControl(ctx, p, nil)
	return fresh.Receipt(), err
}

// ApplyPreparedControlSnapshot applies a settings action with a provider
// coordinator's final candidate snapshot as the one resulting revision.
func (a *Authority) ApplyPreparedControlSnapshot(ctx context.Context, p *PreparedControlChange, final Snapshot) (seam.ConfigApplyReceipt, error) {
	fresh, err := a.applyPreparedControl(ctx, p, &final)
	return fresh.Receipt(), err
}

func (a *Authority) applyPreparedControl(ctx context.Context, p *PreparedControlChange, final *Snapshot) (*PreparedControlChange, error) {
	if a == nil || a.homes == nil || p == nil || p.authority != a {
		return nil, credentialConfigMismatch("control_candidate_owner")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	return a.applyPreparedControlLocked(ctx, p, final)
}

// applyPreparedControlLocked is applyPreparedControl for a caller that already
// holds writeMu (the provider command apply). It completes the rules in final
// with the folders links were followed to since final was prepared.
func (a *Authority) applyPreparedControlLocked(ctx context.Context, p *PreparedControlChange, final *Snapshot, joined ...map[string]any) (*PreparedControlChange, error) {
	fresh, err := a.prepareControl(ctx, cloneControlCommand(p.command))
	if err != nil {
		return nil, err
	}
	if fresh.receipt.ObservedRevision != p.receipt.ObservedRevision {
		// Another save landed between preparation and this commit: the patch was
		// prepared again on the newer live revision, never refused for it.
		a.log.Info("configuration action applied to a newer revision", "module", "config", "command_id", p.command.CommandID,
			"source", p.command.Source, "prepared_revision", p.receipt.ObservedRevision, "live_revision", fresh.receipt.ObservedRevision)
	}
	if final != nil {
		if fresh.next == nil || final.Revision != fresh.next.Revision || final.Config.BootstrapFileDigest != fresh.next.Config.BootstrapFileDigest {
			return nil, configError(seam.CodeConfigConflict, "joined_control_snapshot", "The joined settings snapshot does not match its prepared action.")
		}
		if fresh.receipt.Outcome != "applied" || fresh.receipt.ResultingRevision == nil || *fresh.receipt.ResultingRevision != final.Revision {
			return nil, configError(seam.CodeConfigConflict, "joined_control_receipt", "The joined settings receipt does not match provider publication.")
		}
		// fresh is the same action on the live settings, so its rules have the
		// folders stored since final was prepared. They go into final itself:
		// the caller compares it with what is saved after an uncertain write.
		final.Config.Security.Permissions = keepFollowedFolders(final.Config.Security.Permissions, fresh.next.Config.Security.Permissions)
		joined := cloneSnapshot(*final)
		joined.Config.BootstrapFileLayer = cloneFileLayer(fresh.next.Config.BootstrapFileLayer)
		joined.palaceProfilesEdit = fresh.next.palaceProfilesEdit
		fresh.next = &joined
	}
	if fresh.next != nil {
		if err := a.publishLocked(*fresh.next, p.command.Source, joined...); err != nil {
			a.logConfigItem(p.command, fresh.receipt, err)
			return nil, err
		}
	}
	a.logConfigItem(p.command, fresh.receipt, nil)
	return fresh, nil
}
