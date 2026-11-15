package jobs

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestActionTailRecoveryUsesExactDurableEvidence(t *testing.T) {
	for _, phase := range []string{"prepared", "committed", "opaque"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			h, s, job := actionFixture(t)
			action := seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, CommandID: "torn-command", ReceiptID: "torn-receipt", CreatedAt: time.Now().UTC()}, State: seam.JobActionAdmitted, UpdatedAt: time.Now().UTC()}
			row := actionJournalRecord{Phase: phase, Action: action}
			if phase == "committed" {
				if err := s.appendAction(job.JobTarget, "prepared", action); err != nil {
					t.Fatal(err)
				}
				s.mu.Lock()
				b, err := s.load(job.JobTarget)
				if err == nil {
					b.ActionAnchor = &action
					err = s.save(b)
				}
				s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			} else if phase == "prepared" {
				if err := s.withActions(job.JobTarget, func(dir string) error { return writeActionIndex(dir, row) }); err != nil {
					t.Fatal(err)
				}
			}
			var before []byte
			err := h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					return err
				}
				var tail []byte
				if phase == "opaque" {
					tail = []byte("{")
				} else {
					data, err := json.Marshal(row)
					if err != nil {
						return err
					}
					// Keep the complete command and receipt fields in the written prefix.
					cut := len(data) - 12
					if cut < 0 {
						return os.ErrInvalid
					}
					tail = data[:cut]
				}
				file, err := os.OpenFile(filepath.Join(dir, "history.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
				if err != nil {
					return err
				}
				if _, err = file.Write(tail); err != nil {
					file.Close()
					return err
				}
				if err = file.Sync(); err != nil {
					file.Close()
					return err
				}
				if err = file.Close(); err != nil {
					return err
				}
				before, err = os.ReadFile(filepath.Join(dir, "history.jsonl"))
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			s = NewStore(h, nil)
			err = s.reconcileActionHistory(job.JobTarget)
			if err != nil {
				t.Fatal(err)
			}
			if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
				after, err := os.ReadFile(filepath.Join(dir, "history.jsonl"))
				if err != nil {
					return err
				}
				if phase == "opaque" {
					entries, err := os.ReadDir(filepath.Join(dir, "damage"))
					if err != nil {
						return err
					}
					for _, entry := range entries {
						if filepath.Ext(entry.Name()) == ".jsonl" {
							saved, err := os.ReadFile(filepath.Join(dir, "damage", entry.Name()))
							if err != nil {
								return err
							}
							if !reflect.DeepEqual(saved, before) {
								t.Fatal("damaged original bytes changed")
							}
							return nil
						}
					}
					t.Fatal("damaged original was not retained")
				}
				if len(after) < len(before) || !reflect.DeepEqual(after[:len(before)], before) {
					t.Fatal("recovery changed preexisting bytes")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			{
				result, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "after-tail"})
				if err != nil || result.Action.Receipt.CommandID != "after-tail" {
					t.Fatalf("new control did not admit: %+v %v", result, err)
				}
				if phase == "committed" {
					replay, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "torn-command"})
					if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != "torn-receipt" {
						t.Fatalf("original replay changed: %+v %v", replay, err)
					}
				}
			}
		})
	}
}

func TestOpaqueActionTailRetainsAnchorAndQualifiesNewControl(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	old := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "known-anchor", ExpectedRevision: 1}
	first, err := s.AdmitCancel(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	var original []byte
	err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		path := filepath.Join(dir, "history.jsonl")
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return err
		}
		_, err = f.WriteString("{opaque bytes")
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		original, err = os.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	newCommand := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "new-stop", ExpectedRevision: 1}
	second, err := s.AdmitCancel(ctx, newCommand)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Action.Receipt.ReplayIdentityUncertainties) == 0 || second.Action.Receipt.ReplayIdentityUncertainties[0] != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("new control lost qualification: %+v", second.Action.Receipt)
	}
	page, err := s.ActionPage(ctx, job.JobTarget, "", 10)
	if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown || len(page.Actions) != 2 {
		t.Fatalf("qualified history: %+v %v", page, err)
	}
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		entries, err := os.ReadDir(filepath.Join(dir, "damage"))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) == ".jsonl" {
				saved, err := os.ReadFile(filepath.Join(dir, "damage", entry.Name()))
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(saved, original) {
					t.Fatal("full original evidence changed")
				}
				return nil
			}
		}
		t.Fatal("full original evidence missing")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	replay, err := s.AdmitCancel(ctx, old)
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != first.Action.Receipt.ReceiptID {
		t.Fatalf("older anchor replay changed: %+v %v", replay, err)
	}
	newReplay, err := s.AdmitCancel(ctx, newCommand)
	if err != nil || !newReplay.Replayed || newReplay.Action.Receipt.ReceiptID != second.Action.Receipt.ReceiptID || !reflect.DeepEqual(newReplay.Action.Receipt.ReplayIdentityUncertainties, second.Action.Receipt.ReplayIdentityUncertainties) {
		t.Fatalf("new qualified replay changed: %+v %v", newReplay, err)
	}
}

func TestOpaqueTailReconstructsAnchorMissingFromPrefix(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	anchored := seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, CommandID: "anchored", ReceiptID: "original-receipt", CreatedAt: time.Now().UTC()}, State: seam.JobActionAdmitted, UpdatedAt: time.Now().UTC()}
	s.mu.Lock()
	b, err := s.load(job.JobTarget)
	if err == nil {
		b.ActionAnchor = &anchored
		b.Record.CancelRequested = true
		err = s.save(b)
	}
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "history.jsonl"), []byte("{unknown"), 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	replay, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "anchored"})
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != "original-receipt" {
		t.Fatalf("anchored receipt not recovered: %+v %v", replay, err)
	}
	page, err := s.ActionPage(ctx, job.JobTarget, "", 10)
	if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown || len(page.Actions) != 1 {
		t.Fatalf("qualified reconstructed history: %+v %v", page, err)
	}
}
