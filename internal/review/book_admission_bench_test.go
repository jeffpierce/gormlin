package review

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// largeBook builds a book shaped like the one measured on a copy of Jeff's data (gormlin_bugs:281): 44 runs and
// about 75 MB of review JSON, each run's proposals carrying file images.
func largeBook(b *testing.B) *book {
	b.Helper()
	files, err := filestore.New(b.TempDir(), nil)
	if err != nil {
		b.Fatal(err)
	}
	jobs := jobfiles.New(files, quiet())
	bk := newBook(jobs, quiet())
	image := func(seed, n int) FileImage {
		content := make([]byte, 16<<10)
		for i := range content {
			content[i] = byte('a' + (seed+n+i)%26)
		}
		return FileImage{Exists: true, Mode: "100644", SHA256: fmt.Sprint(seed, n), Content: content}
	}
	for r := range 44 {
		run := fmt.Sprintf("run%02d", r)
		if err := jobs.Write(jobfiles.Job{ID: run, Kind: "dag", State: jobfiles.StateDone}); err != nil {
			b.Fatal(err)
		}
		if err := bk.locked(func() error {
			for p := range 20 {
				id := fmt.Sprintf("%s-p%02d", run, p)
				var changes []FileChange
				for f := range 2 {
					changes = append(changes, FileChange{Path: fmt.Sprintf("f%d.go", f), Before: image(p, f), After: image(p, f+1)})
				}
				bk.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal",
					Proposal: Proposal{ID: seam.OpaqueID(id), RunID: seam.OpaqueID(run), State: "proposed", Revision: 1, Snapshot: Snapshot{Files: changes, Digest: id}}})
				if _, err := bk.addAction(actionRow{Task: id + "-t", Command: id + "-c", Principal: "p", ProposalID: id, Action: "approve", State: "completed"}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			b.Fatal(err)
		}
	}
	return bk
}

// BenchmarkAdmitLargeBook times one review admission against the large book: one that is admitted (the common
// case) and one whose mutation is refused after it changed a run's rows (the rollback path).
//
//	go test ./internal/review -run '^$' -bench AdmitLargeBook -benchtime 10x
func BenchmarkAdmitLargeBook(b *testing.B) {
	bk := largeBook(b)
	b.Run("admitted", func(b *testing.B) {
		for i := range b.N {
			if err := bk.admit(func() error {
				row, err := bk.proposal("run07-p03", "")
				if err != nil {
					return err
				}
				_, err = bk.addAction(actionRow{Task: fmt.Sprint("bench-t", i), Command: fmt.Sprint("bench-c", i), Principal: "p", ProposalID: "run07-p03", Action: "reject", State: "rejected"})
				bk.move(row, "proposed")
				return err
			}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("rolled_back", func(b *testing.B) {
		refused := errors.New("bench: refused")
		for range b.N {
			if err := bk.admit(func() error {
				row, err := bk.proposal("run07-p04", "")
				if err != nil {
					return err
				}
				bk.move(row, "approved")
				return refused
			}); !errors.Is(err, refused) {
				b.Fatal(err)
			}
		}
	})
}
