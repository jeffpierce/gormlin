package jobs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestActionJournalInterruptedPreparationAndTornTail(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	makeAction := func(id string) seam.JobAction {
		return seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, CommandID: seam.OpaqueID(id), ReceiptID: seam.OpaqueID(id + "-receipt"), CreatedAt: time.Now().UTC()}, State: seam.JobActionAdmitted}
	}
	before := makeAction("before-anchor")
	if err := s.appendAction(job.JobTarget, "prepared", before); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	result, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: before.Receipt.CommandID})
	if err != nil || result.Replayed {
		t.Fatalf("aborted preparation replay %+v: %v", result, err)
	}
	after := makeAction("after-anchor")
	if err = s.appendAction(job.JobTarget, "prepared", after); err != nil {
		t.Fatal(err)
	}
	b, err := s.load(job.JobTarget)
	if err != nil {
		t.Fatal(err)
	}
	b.ActionAnchor = &after
	if err = s.save(b); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	result, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: after.Receipt.CommandID})
	if err != nil || !result.Replayed || result.Action.Receipt.ReceiptID != after.Receipt.ReceiptID {
		t.Fatalf("anchored replay %+v: %v", result, err)
	}
	var damaged []byte
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		f, e := os.OpenFile(filepath.Join(dir, "history.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
		if e != nil {
			return e
		}
		if _, e = f.WriteString("{"); e != nil {
			_ = f.Close()
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
		damaged, e = os.ReadFile(filepath.Join(dir, "history.jsonl"))
		return e
	}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ActionPage(ctx, job.JobTarget, "", 10)
	if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("torn history must be qualified as incomplete: %+v: %v", page, err)
	}
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		entries, e := os.ReadDir(filepath.Join(dir, "damage"))
		if e != nil {
			return e
		}
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) != ".jsonl" {
				continue
			}
			saved, e := os.ReadFile(filepath.Join(dir, "damage", entry.Name()))
			if e != nil {
				return e
			}
			if bytes.Equal(saved, damaged) {
				return nil
			}
		}
		return fmt.Errorf("original damaged history was not retained byte for byte")
	}); err != nil {
		t.Fatal(err)
	}
	known := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: after.Receipt.CommandID}
	result, err = s.AdmitCancel(ctx, known)
	if err != nil || !result.Replayed || result.Action.Receipt.ReceiptID != after.Receipt.ReceiptID {
		t.Fatalf("known action replay changed after damage: %+v: %v", result, err)
	}
	changed := known
	changed.ExpectedRevision++
	if _, err = s.AdmitCancel(ctx, changed); err == nil {
		t.Fatal("changed known action was accepted as an exact replay")
	}
	newCommand := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "after-corruption"}
	result, err = s.AdmitCancel(ctx, newCommand)
	if err != nil || result.Replayed || !slices.Contains(result.Action.Receipt.ReplayIdentityUncertainties, seam.JobReplayPriorTargetUnknown) {
		t.Fatalf("new control must report unknown prior identity: %+v: %v", result, err)
	}
	savedReceipt := result.Action.Receipt
	s = NewStore(h, nil)
	result, err = s.AdmitCancel(ctx, newCommand)
	if err != nil || !result.Replayed || !reflect.DeepEqual(result.Action.Receipt, savedReceipt) {
		t.Fatalf("qualified control replay changed after reopen: %+v: %v", result, err)
	}
}
