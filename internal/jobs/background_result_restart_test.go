package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A background job's waiter is transferred at admission, so its journal holds
// no detach action. Recovery and archive must still owe its result to the
// parent from the saved waiter and delivery alone (Kit's review of PR #155):
// a restart rebuilds exactly one result for the original conversation, and
// manual archive is refused until that result is delivered.
func TestBackgroundResultSurvivesRestartAndBlocksArchiveUntilDelivered(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	r := newControlRig(t)
	s := NewStore(h, log)
	admission, err := s.AdmitBackground(ctx, seam.JobStartIntent{Owner: r.owner,
		Producer: seam.JobProducer{PrincipalID: "p", HostID: "h", OperationID: "op", ToolCallID: "tool"}}, r.parent)
	if err != nil {
		t.Fatal(err)
	}
	job := admission.Job
	if _, err = s.Settle(ctx, job.JobTarget, job.Owner, seam.JobSettlement{Outcome: seam.JobFailed, ReasonCode: "no_process", NoProcessCreated: true}); err != nil {
		t.Fatal(err)
	}

	// Restart: a new store over the same home rebuilds the owed result once.
	restarted := NewStore(h, log)
	if _, err = restarted.RebuildOutbox(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := restarted.PendingJobResults(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Result.Source != job.JobTarget || rows[0].Result.Parent.Conversation.ConversationID != "c" {
		t.Fatalf("restart rebuilt %d results, want exactly one for conversation c: %+v", len(rows), rows)
	}

	// Archive is refused while the result is owed.
	saved, err := restarted.loadRetained(job.JobTarget)
	if err != nil {
		t.Fatal(err)
	}
	file, err := jobFromBody(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.RefuseArchive(file); !errors.Is(err, ErrResultOwed) {
		t.Fatalf("archive of an owed background result was not refused: %v", err)
	}

	// Once delivered (enrolled with its saved publication), archive is allowed.
	pub := enrolledPublication(rows[0].ResultID)
	if _, err = restarted.RecordJobResultDelivery(ctx, rows[0].ResultID, rows[0].Revision,
		seam.JobResultDelivery{State: seam.JobResultEnrolled, Publication: pub}); err != nil {
		t.Fatal(err)
	}
	if saved, err = restarted.loadRetained(job.JobTarget); err != nil {
		t.Fatal(err)
	}
	if file, err = jobFromBody(saved); err != nil {
		t.Fatal(err)
	}
	if err = restarted.RefuseArchive(file); err != nil {
		t.Fatalf("archive of a delivered background result was refused: %v", err)
	}
}

func enrolledPublication(resultID seam.OpaqueID) *seam.JobResultPublication {
	return &seam.JobResultPublication{ResultID: resultID, ReceiptID: "publication",
		Wake: seam.WakeAdmission{SchemaVersion: seam.WakeAdmissionSchema, WorkOriginID: "wake", CommandID: seam.OpaqueID(resultID),
			OperationID: "wake-op", TraceID: "wake-trace", ReceiptID: "wake-receipt", ProducerRevision: 1, WakeSequence: 1,
			Frame: seam.FrameCoordinate{FrameID: "frame", ConversationID: "c", ConversationSequence: 1}}}
}
