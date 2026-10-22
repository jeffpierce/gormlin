package config

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// configAppliedMessage is the message an APPLIED settings receipt carries. It is a
// named constant because ruling 70's note is appended to it
// (palace_tool_face_next_start.go), and a test that asserted the composed message
// against its own copy of this sentence would keep passing after the sentence
// changed.
const configAppliedMessage = "Settings saved. Work already accepted keeps its earlier settings."

// PreparedControlChange is an immutable preparation of the existing settings
// command. Source, endpoint, digest and replay semantics stay owned by config.
type PreparedControlChange struct {
	authority                *Authority
	command                  seam.ConfigApplyCommand
	digest                   string
	receipt                  seam.ConfigApplyReceipt
	next                     *Snapshot
	electedSource            *seam.StandingAgentElectedSource
	facesBefore              []seam.FaceConfig
	electionCaptureAttempted bool
	replay                   bool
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

// PrepareControlChange performs only durable reads and validation, with no
// notifications or runtime publication. It never holds a writer during preparation.
func (a *Authority) PrepareControlChange(ctx context.Context, cmd seam.ConfigApplyCommand) (*PreparedControlChange, error) {
	if a == nil || a.ledger == nil {
		return nil, configError(seam.CodePolicyUnavailable, "ledger_missing", "Durable configuration is unavailable.")
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	p, err := a.prepareControl(ctx, tx, cloneControlCommand(cmd))
	closeErr := tx.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	a.prepareStandingElection(ctx, p)
	return p, nil
}

func (a *Authority) prepareControl(ctx context.Context, q configReader, cmd seam.ConfigApplyCommand) (*PreparedControlChange, error) {
	if cmd.CommandID == "" {
		return nil, configError(seam.CodeConfigInvalid, "command_id_missing", "The settings action needs a command ID.")
	}
	// Revision is a read observation, not part of a user's settings edit.
	// A command rebased internally must remain the same command on retry.
	stable := cmd
	stable.ExpectedRevision = 0
	fileDigest := ""
	fileFields := []struct {
		Key  string
		Hash string
	}{}
	if cmd.FileInput != nil {
		fileDigest = cmd.FileInput.Digest
		for _, field := range cmd.FileInput.Fields {
			fileFields = append(fileFields, struct {
				Key  string
				Hash string
			}{Key: field.Key, Hash: field.Hash})
		}
	}
	raw, err := json.Marshal(struct {
		Command    seam.ConfigApplyCommand
		Source     string
		Endpoint   *seam.SurfaceEndpoint
		FileDigest string
		FileFields []struct {
			Key  string
			Hash string
		}
	}{stable, stable.Source, stable.Endpoint, fileDigest, fileFields})
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(raw)
	p := &PreparedControlChange{authority: a, command: cmd, digest: hex.EncodeToString(hash[:])}
	var savedDigest, savedReceipt string
	err = q.QueryRow(ctx, "SELECT request_digest,receipt_json FROM configuration_actions WHERE command_id=?", cmd.CommandID).Scan(&savedDigest, &savedReceipt)
	if err == nil {
		if savedDigest != p.digest {
			// Existing receipts were hashed with expected_revision. Keep exact
			// replay of those historical commands without forcing a migration.
			legacy, marshalErr := json.Marshal(struct {
				Command  seam.ConfigApplyCommand
				Source   string
				Endpoint *seam.SurfaceEndpoint
			}{cmd, cmd.Source, cmd.Endpoint})
			if marshalErr != nil {
				return nil, marshalErr
			}
			legacyHash := sha256.Sum256(legacy)
			if savedDigest != hex.EncodeToString(legacyHash[:]) {
				return nil, configError(seam.CodeConfigConflict, "command_reused", "This settings command ID was already used for a different action.")
			}
			p.digest = savedDigest
		}
		if err = json.Unmarshal([]byte(savedReceipt), &p.receipt); err != nil {
			return nil, err
		}
		p.replay = true
		return p, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var revision uint64
	if err = q.QueryRow(ctx, "SELECT revision FROM configuration_active WHERE singleton=1").Scan(&revision); err != nil {
		return nil, err
	}
	p.receipt = seam.ConfigApplyReceipt{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ExpectedRevision: cmd.ExpectedRevision, ObservedRevision: revision, Outcome: "rejected", CreatedAt: time.Now().UTC(), ConsumerErrors: []string{}}
	if cmd.ExpectedRevision != revision {
		p.receipt.ErrorCode, p.receipt.Message = seam.CodeConfigStale, "Settings changed. Refresh to review the saved settings before saving your draft."
		return p, nil
	}
	next, err := readRevision(ctx, q, revision)
	if err != nil {
		return nil, err
	}
	if edit := cmd.Patch.StandingAgent; edit != nil {
		if edit.Election == nil {
			p.receipt.ErrorCode, p.receipt.Message = seam.CodeConfigInvalid, "New standing-agent definitions must elect a Palace agent_def memory."
			return p, nil
		}
		if code, err := validateElectionEdit(*edit, next.Config.StandingAgentRevisions); err != nil {
			p.receipt.ErrorCode, p.receipt.Message = code, err.Error()
			return p, nil
		}
	}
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
	// Ruling 70: an accepted, durable edit whose EFFECT is deferred says so on its
	// own receipt. It runs after the outcome is set because the note is only ever
	// added to an applied receipt (palace_tool_face_next_start.go).
	a.notePalaceToolFacesNextStart(&p.receipt, facesBefore, next.Config.PalaceToolFaces)
	return p, nil
}

// ApplyPreparedControlTx rechecks replay and the active revision in the caller's
// exact writer, then records the action and optional new snapshot provisionally.
// A race may yield a replay or a durable rejection instead of applying. The caller
// must inspect the returned receipt before publishing any runtime candidate.
// No commit, rollback, consumer delivery or success logging occurs here.
func (a *Authority) ApplyPreparedControlTx(ctx context.Context, tx *ledger.WriteTx, p *PreparedControlChange) (seam.ConfigApplyReceipt, error) {
	return a.applyPreparedControlTx(ctx, tx, p, nil)
}

// ApplyPreparedControlSnapshotTx writes a settings action with a provider
// coordinator's final candidate snapshot. Both the public action receipt and
// provider journal share this transaction and the one resulting revision.
func (a *Authority) ApplyPreparedControlSnapshotTx(ctx context.Context, tx *ledger.WriteTx, p *PreparedControlChange, final Snapshot) (seam.ConfigApplyReceipt, error) {
	return a.applyPreparedControlTx(ctx, tx, p, &final)
}

func (a *Authority) applyPreparedControlTx(ctx context.Context, tx *ledger.WriteTx, p *PreparedControlChange, final *Snapshot) (seam.ConfigApplyReceipt, error) {
	if a == nil || a.ledger == nil || !tx.BelongsTo(a.ledger) || p == nil || p.authority != a {
		return seam.ConfigApplyReceipt{}, credentialConfigMismatch("control_candidate_owner")
	}
	fresh, err := a.prepareControl(ctx, tx, cloneControlCommand(p.command))
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	// Keep the prepared receipt identity when the same expected revision survived.
	if !fresh.replay && !p.replay && fresh.receipt.ObservedRevision == p.receipt.ObservedRevision {
		fresh.receipt.ReceiptID = p.receipt.ReceiptID
		fresh.receipt.CreatedAt = p.receipt.CreatedAt
		if p.electionCaptureAttempted && fresh.next != nil {
			if p.electedSource == nil {
				fresh.next = nil
				fresh.receipt = cloneControlReceipt(p.receipt)
			} else {
				copyOfSource := *p.electedSource
				fresh.electedSource = &copyOfSource
			}
		}
	}
	if final != nil {
		if fresh.next == nil || final.Revision != fresh.next.Revision || final.Config.BootstrapFileDigest != fresh.next.Config.BootstrapFileDigest {
			return seam.ConfigApplyReceipt{}, configError(seam.CodeConfigConflict, "joined_control_snapshot", "The joined settings snapshot does not match its prepared action.")
		}
		joined := cloneSnapshot(*final)
		joined.Config.BootstrapFileLayer = cloneFileLayer(fresh.next.Config.BootstrapFileLayer)
		fresh.next = &joined
	}
	return a.writeControlTx(ctx, tx, fresh)
}

func (a *Authority) writeControlTx(ctx context.Context, tx *ledger.WriteTx, p *PreparedControlChange) (seam.ConfigApplyReceipt, error) {
	if p.replay {
		return cloneControlReceipt(p.receipt), nil
	}
	if p.next != nil {
		if p.electedSource != nil {
			if err := standingagent.WriteSourceTx(ctx, tx, *p.electedSource); err != nil {
				return seam.ConfigApplyReceipt{}, err
			}
		}
		if err := insertRevisionTx(ctx, tx, *p.next); err != nil {
			return seam.ConfigApplyReceipt{}, err
		}
		fileDigest := activeFileDigest(p)
		if _, err := tx.Exec(ctx, "UPDATE configuration_active SET revision=?,bootstrap_file_digest=CASE WHEN ?<>'' THEN ? ELSE bootstrap_file_digest END WHERE singleton=1", p.next.Revision, fileDigest, fileDigest); err != nil {
			return seam.ConfigApplyReceipt{}, err
		}
	}
	if err := recordAction(ctx, tx, p.command, p.digest, p.receipt); err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	return cloneControlReceipt(p.receipt), nil
}

func activeFileDigest(p *PreparedControlChange) string {
	if p != nil && p.next != nil && p.next.Config.BootstrapFileDigest != "" {
		return p.next.Config.BootstrapFileDigest
	}
	return ""
}
