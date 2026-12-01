package dag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The review authority persists first. Whatever the DAG save then does, an
// offer that left a proposal (or a discard) reports a committed effect, and
// the two outcomes are recorded apart.
func TestClassifyOfferKeepsBothOutcomes(t *testing.T) {
	busy := fmt.Errorf("save offer: %w", jobfiles.ErrStoreBusy)
	refused := &runWriteDispositionError{RunID: "run", Cause: errors.New("envelope unreadable")}
	unconfirmed := &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("read back failed")}
	noAuthority := invalid(causeOfferAuthority, "Review offer authority is unavailable for this worktree.")
	for _, tc := range []struct {
		name         string
		state        string
		proposal     seam.OpaqueID
		offerErr     error
		saved        bool
		saveErr      error
		review, save string
		outcome      seam.UnitOutcome
		effect       seam.EffectState
	}{
		{"saved", "offered", "p", nil, true, nil, "proposal_saved", "saved", seam.UnitOutcomeUnset, seam.EffectCommitted},
		{"busy after proposal", "offered", "p", nil, false, busy, "proposal_saved", "busy", seam.UnitOutcomeSuperseded, seam.EffectCommitted},
		{"refused after proposal", "offered", "p", nil, false, refused, "proposal_saved", "failed", seam.UnitOutcomeUnset, seam.EffectCommitted},
		{"unconfirmed after proposal", "offered", "p", nil, false, unconfirmed, "proposal_saved", "unknown", seam.UnitOutcomeUnknown, seam.EffectCommitted},
		{"busy after discard", "empty", "", nil, false, busy, "discarded", "busy", seam.UnitOutcomeSuperseded, seam.EffectCommitted},
		{"already recorded", "offered", "p", nil, false, nil, "proposal_saved", "already_recorded", seam.UnitOutcomeSuperseded, seam.EffectCommitted},
		{"offer failed, saved", "offer_failed", "", errors.New("git"), true, nil, "failed", "saved", seam.UnitOutcomeFailed, seam.EffectUnknown},
		{"offer failed, busy", "offer_failed", "", errors.New("git"), false, busy, "failed", "busy", seam.UnitOutcomeSuperseded, seam.EffectUnknown},
		{"no authority, saved", "offer_failed", "", noAuthority, true, nil, "not_attempted", "saved", seam.UnitOutcomeFailed, seam.EffectCommitted},
		{"no authority, refused", "offer_failed", "", noAuthority, false, refused, "not_attempted", "failed", seam.UnitOutcomeUnset, seam.EffectNone},
		{"no authority, unconfirmed", "offer_failed", "", noAuthority, false, unconfirmed, "not_attempted", "unknown", seam.UnitOutcomeUnknown, seam.EffectUnknown},
	} {
		e := classifyOffer(tc.state, tc.proposal, tc.offerErr, tc.saved, tc.saveErr)
		if e.review != tc.review || e.dagSave != tc.save || e.outcome != tc.outcome || e.effect != tc.effect {
			t.Errorf("%s: got %+v", tc.name, e)
		}
		if tc.saveErr != nil && e.cause.IsZero() {
			t.Errorf("%s: the save error was dropped", tc.name)
		}
	}
}

func TestOversizedChangesetIsKnownRunOwnerRefusal(t *testing.T) {
	err := seam.TypedError{Code: "ERR-REVIEW-CHANGESET-TOO-LARGE", Phase: seam.PhaseValidation,
		Message:         "not offered for review: 65 files, the limit is 64; the branch is kept",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: "changeset_too_large", Reason: "files=65;limit=64;base=base-sha"}}
	end := classifyOffer("offer_failed", "", err, true, nil)
	if !end.runOwnerRefusal() || end.recordedFailure() || end.outcome != seam.UnitOutcomeRefused || end.effect != seam.EffectNone {
		t.Fatalf("oversized changeset classification: %+v", end)
	}
	if !passCommitted(false, false, offerCounts{refused: 1}) {
		t.Fatal("saved refusal record was not counted as a committed pass effect")
	}
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	_, unit := startDAGUnit(context.Background(), log, unitWorktreeOffer)
	end.apply(unit)
	unit.End(nil)
	lines := unitLines(read(), unitWorktreeOffer)
	if len(lines) != 1 || lines[0]["outcome"] != "refused" || lines[0]["effect_state"] != "none" || lines[0]["level"] != "INFO" {
		t.Fatalf("refusal diagnostics: %v", lines)
	}
}

// Through the real logger with a synthetic busy save after a proposal: the
// event is superseded with a committed effect, not effect none, and names
// both outcomes and the proposal.
func TestBusyOfferSaveEventKeepsProposal(t *testing.T) {
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	func() {
		_, u := startDAGUnit(context.Background(), log, unitWorktreeOffer)
		err := fmt.Errorf("save offer: %w", jobfiles.ErrStoreBusy)
		defer u.End(&err)
		u.Set("proposal_id", "proposal")
		classifyOffer("offered", "proposal", nil, false, err).apply(u)
	}()
	// The parent pass that got this busy save back keeps the proposal as a
	// committed effect and stays routine (a yield, not a failure).
	func() {
		err := fmt.Errorf("save offer: %w", jobfiles.ErrStoreBusy)
		_, u := startDAGUnit(context.Background(), log, unitReconcile)
		defer u.End(&err)
		settlePass(u, seam.PhaseReconciliation, passCommitted(false, false, offerCounts{kept: 1}), err)
	}()
	all := read()
	if pass := unitLines(all, unitReconcile); len(pass) != 1 || pass[0]["effect_state"] != "committed" || pass[0]["outcome"] != "superseded" || pass[0]["level"] != "INFO" {
		t.Fatalf("parent pass after a busy save: %v", pass)
	} else if testing.Verbose() {
		t.Logf("busy pass: level=%v outcome=%v effect=%v", pass[0]["level"], pass[0]["outcome"], pass[0]["effect_state"])
	}
	lines := unitLines(all, unitWorktreeOffer)
	if len(lines) != 1 {
		t.Fatalf("offer lines=%d", len(lines))
	}
	l := lines[0]
	f, _ := l["fields"].(map[string]any)
	if l["outcome"] != "superseded" || l["effect_state"] != "committed" || l["level"] != "INFO" ||
		f["review_offer"] != "proposal_saved" || f["dag_save"] != "busy" || f["proposal_id"] != "proposal" || l["cause"] == nil {
		t.Fatalf("busy offer line: %v", l)
	}
}

// End to end through offerFinishedWorktrees: the offerer persists a
// proposal, then the run write is refused. The event says the proposal
// exists (effect committed) and the DAG save failed, at ERROR.
func TestRefusedOfferSaveAfterProposalIsCommitted(t *testing.T) {
	h, err := openDAGTestHomes(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	log, _, read := realDiagLogger(t, slog.LevelWarn)
	s := &Store{homes: h, log: log}
	task := &taskDoc{ID: "task", Key: "task", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed", Admission: &seam.ChildAdmission{}, Worktree: &worktreeDoc{State: "active", Branch: "branch", Path: t.TempDir()}}}}
	run := &runDoc{RunID: "run", Principal: "principal", State: "running", CreatedAt: now(), WorktreeBase: &gitworktree.Base{Repo: t.TempDir(), Commit: "base"}, Tasks: []*taskDoc{task}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	s.offerer = reenterWorktreeOfferer{call: func(context.Context, seam.WorktreeOffer) {
		name, err := h.Files.Path("jobs/dag/run.json")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Rename(name, filepath.Join(t.TempDir(), "saved-run.json")); err != nil {
			t.Fatal(err)
		}
		if err = os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}}
	offers, err := s.offerFinishedWorktreesCounted(context.Background(), "run")
	if err == nil {
		t.Fatal("the refused run write was not reported")
	}
	if offers.saved != 0 || offers.kept != 1 {
		t.Fatalf("offer counts: %+v", offers)
	}
	// The parent pass gets the kept proposal as its committed effect, as
	// Reconcile settles it (reconcile_pass.go).
	func() {
		passErr := err
		_, u := startDAGUnit(context.Background(), log, unitReconcile)
		defer u.End(&passErr)
		u.Count("offers_kept_by_review", int64(offers.kept))
		settlePass(u, seam.PhaseReconciliation, passCommitted(false, false, offers), passErr)
	}()
	all := read()
	if pass := unitLines(all, unitReconcile); len(pass) != 1 || pass[0]["effect_state"] != "committed" || pass[0]["outcome"] != "partial" {
		t.Fatalf("parent pass after a kept proposal: %v", pass)
	} else if testing.Verbose() {
		t.Logf("pass: level=%v outcome=%v effect=%v counts=%v", pass[0]["level"], pass[0]["outcome"], pass[0]["effect_state"], pass[0]["counts"])
	}
	lines := unitLines(all, unitWorktreeOffer)
	if len(lines) != 1 {
		t.Fatalf("offer lines=%d", len(lines))
	}
	l := lines[0]
	f, _ := l["fields"].(map[string]any)
	if l["effect_state"] != "committed" || l["outcome"] != "failed" || l["level"] != "ERROR" ||
		f["review_offer"] != "proposal_saved" || f["dag_save"] != "failed" || f["proposal_id"] != "proposal" {
		t.Fatalf("refused-save offer line: %v", l)
	}
}

// End to end through offerFinishedWorktreesCounted with no offer authority:
// nothing external was attempted, so the event says not_attempted and its
// only effect is the DAG's saved record of the failure, never unknown; the
// pass counts no offer kept by review.
func TestOfferWithoutAuthorityIsNotUnknown(t *testing.T) {
	h, err := openDAGTestHomes(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	s := &Store{homes: h, log: log}
	task := &taskDoc{ID: "task", Key: "task", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed", Admission: &seam.ChildAdmission{}, Worktree: &worktreeDoc{State: "active", Branch: "branch", Path: t.TempDir()}}}}
	run := &runDoc{RunID: "run", Principal: "principal", State: "running", CreatedAt: now(), WorktreeBase: &gitworktree.Base{Repo: t.TempDir(), Commit: "base"}, Tasks: []*taskDoc{task}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	offers, err := s.offerFinishedWorktreesCounted(context.Background(), "run")
	if err != nil || offers.saved != 0 || offers.failed != 1 || offers.kept != 0 || offers.failure.Type != causeOfferAuthority {
		t.Fatalf("offer counts %+v err %v", offers, err)
	}
	lines := unitLines(read(), unitWorktreeOffer)
	if len(lines) != 1 {
		t.Fatalf("offer lines=%d", len(lines))
	}
	l := lines[0]
	f, _ := l["fields"].(map[string]any)
	if f["review_offer"] != "not_attempted" || f["dag_save"] != "saved" || l["effect_state"] != "committed" || l["outcome"] != "failed" || l["level"] != "ERROR" {
		t.Fatalf("no-authority offer line: %v", l)
	}
	if testing.Verbose() {
		t.Logf("level=%v outcome=%v effect=%v review_offer=%v dag_save=%v", l["level"], l["outcome"], l["effect_state"], f["review_offer"], f["dag_save"])
	}
}

// A no-authority offer whose DAG save could not be confirmed may have left
// offer_failed on the attempt: the canonical effect is unknown. Real logger.
func TestNoAuthorityUnconfirmedSaveIsUnknown(t *testing.T) {
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	func() {
		_, u := startDAGUnit(context.Background(), log, unitWorktreeOffer)
		err := error(&runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("read back failed")})
		defer u.End(&err)
		noAuthority := invalid(causeOfferAuthority, "Review offer authority is unavailable for this worktree.")
		classifyOffer("offer_failed", "", noAuthority, false, err).apply(u)
	}()
	lines := unitLines(read(), unitWorktreeOffer)
	if len(lines) != 1 {
		t.Fatalf("lines=%d", len(lines))
	}
	l := lines[0]
	f, _ := l["fields"].(map[string]any)
	if l["outcome"] != "unknown" || l["effect_state"] != "unknown" || l["level"] != "ERROR" || f["review_offer"] != "not_attempted" || f["dag_save"] != "unknown" || l["cause"] == nil {
		t.Fatalf("line: %v", l)
	}
	if testing.Verbose() {
		t.Logf("level=%v outcome=%v effect=%v review_offer=%v dag_save=%v", l["level"], l["outcome"], l["effect_state"], f["review_offer"], f["dag_save"])
	}
}

// When the offer and its DAG save both fail, the save's cause leads and the
// offer's cause is kept beside it: its type on a field, its text in the
// event cause's chain. Real logger.
func TestOfferAndSaveFailuresKeepBothCauses(t *testing.T) {
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	func() {
		_, u := startDAGUnit(context.Background(), log, unitWorktreeOffer)
		err := error(&runWriteDispositionError{RunID: "run", Cause: errors.New("synthetic envelope unreadable")})
		defer u.End(&err)
		offerErr := invalid("review_offer_refused", "synthetic review refusal")
		classifyOffer("offer_failed", "", offerErr, false, err).apply(u)
	}()
	lines := unitLines(read(), unitWorktreeOffer)
	if len(lines) != 1 {
		t.Fatalf("lines=%d", len(lines))
	}
	l := lines[0]
	f, _ := l["fields"].(map[string]any)
	cause, _ := l["cause"].(map[string]any)
	chain, _ := cause["chain"].([]any)
	if cause["detail"] != "synthetic envelope unreadable" || f["offer_cause_type"] != "review_offer_refused" || f["offer_cause_code"] != string(seam.CodeDAGInvalid) ||
		len(chain) == 0 || chain[len(chain)-1] != "offer: synthetic review refusal" {
		t.Fatalf("line: %v", l)
	}
	if testing.Verbose() {
		t.Logf("level=%v outcome=%v effect=%v cause.detail=%v chain=%v offer_cause_type=%v", l["level"], l["outcome"], l["effect_state"], cause["detail"], chain, f["offer_cause_type"])
	}
}
