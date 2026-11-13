package dag

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxLogExportBytes = 8 << 20

type logExportDocument struct {
	SchemaVersion    string                      `json:"schema_version"`
	RunID            seam.OpaqueID               `json:"run_id"`
	RunRevision      int64                       `json:"run_revision"`
	State            string                      `json:"state"`
	Parent           seam.ConversationCoordinate `json:"parent"`
	DefinitionDigest string                      `json:"definition_digest"`
	CapturedAt       time.Time                   `json:"captured_at"`
	FirstSequence    int64                       `json:"first_sequence"`
	LastSequence     int64                       `json:"last_sequence"`
	EntryCount       int                         `json:"entry_count"`
	PrunedThrough    int64                       `json:"pruned_through"`
	Entries          []logExportEntry            `json:"entries"`
}

type logExportEntry struct {
	Sequence    int64         `json:"sequence"`
	TaskID      seam.OpaqueID `json:"task_id,omitempty"`
	AttemptID   seam.OpaqueID `json:"attempt_id,omitempty"`
	OperationID seam.OpaqueID `json:"operation_id,omitempty"`
	CommandID   seam.OpaqueID `json:"command_id,omitempty"`
	ReceiptID   seam.OpaqueID `json:"receipt_id,omitempty"`
	Event       string        `json:"event"`
	Reason      string        `json:"reason,omitempty"`
	Outcome     seam.Outcome  `json:"outcome,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
}

// ExportDAGLog publishes the run's retained transition log as an immutable
// object, keeps its receipt in the run's job body, and returns where it went.
// The export counts as done only once the receipt is kept, because the run's
// artifact list and Jobs panel read the export from that receipt.
func (s *Store) ExportDAGLog(ctx context.Context, command seam.DAGLogExportCommand) (out seam.DAGLogExportReceipt, err error) {
	started := time.Now()
	stage := "validate"
	defer func() {
		if err != nil {
			effect := "no log object was published"
			if stage == "record" {
				effect = "the log object was published but not kept with the run, so the run's artifact list does not show it"
			}
			s.log.Log(ctx, refusalLevel(err), "DAG transition-log export refused", refusalAttrs(err, effect, "module", "dag", "command_id", command.CommandID, "run_id", command.RunID, "phase", stage, "cause", logExportCause(err), "duration_ms", time.Since(started).Milliseconds())...)
		}
	}()
	if command.CommandID == "" || command.RunID == "" {
		return out, invalid("log_export_shape", "Transition-log export requires a command and a run.")
	}
	if s.objects == nil {
		return out, typed(seam.CodeRouteUnavailable, seam.PhaseValidation, "log_export_objects_unavailable", "Transition-log export storage is unavailable.")
	}
	stage = "capture"
	doc, err := s.captureLogDocument(command)
	if err != nil {
		return out, err
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return out, err
	}
	if len(raw) > maxLogExportBytes {
		return out, invalid("log_export_bound", "The retained transition log exceeds the export size bound.")
	}
	stage = "publish"
	ref, err := s.objects.Put(ctx, raw, "application/json")
	if err != nil {
		return out, typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_publish", "The transition log could not be published.")
	}
	path, err := s.objects.Path(ref)
	if err != nil {
		return out, typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_path", "The published transition log location is unavailable.")
	}
	if err = s.verifyExportObject(ctx, ref, raw); err != nil {
		return out, err
	}
	out = seam.DAGLogExportReceipt{SchemaVersion: seam.DAGLogExportedSchema, CommandID: command.CommandID, ReceiptID: seam.NewOpaqueID(),
		RunID: command.RunID, RunRevision: doc.RunRevision, CreatedAt: time.Now().UTC(), FirstSequence: doc.FirstSequence, LastSequence: doc.LastSequence,
		EntryCount: doc.EntryCount, PrunedThrough: doc.PrunedThrough, Digest: ref.Digest, Size: ref.Size, MediaType: ref.MediaType, URI: s.objects.URI(ref), Path: path}
	stage = "record"
	if err = s.keepLogExport(out); err != nil {
		if !errors.As(err, new(seam.TypedError)) {
			err = typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_record", "The transition log was published but could not be kept with the run.")
		}
		return seam.DAGLogExportReceipt{}, err
	}
	s.log.Info("DAG transition-log export published", "module", "dag", "run_id", out.RunID, "receipt_id", out.ReceiptID, "run_revision", out.RunRevision, "digest", out.Digest, "entry_count", out.EntryCount,
		"first_sequence", out.FirstSequence, "last_sequence", out.LastSequence, "pruned_through", out.PrunedThrough, "duration_ms", time.Since(started).Milliseconds())
	return out, nil
}

func (s *Store) captureLogDocument(command seam.DAGLogExportCommand) (logExportDocument, error) {
	var out logExportDocument
	err := s.read(command.RunID, func(r *runDoc) error {
		out = logExportDocument{SchemaVersion: "gormlin.dag.log.document.v1", RunID: r.RunID, RunRevision: r.Revision, State: r.State, Parent: r.Parent,
			DefinitionDigest: r.DefinitionDigest, CapturedAt: time.Now().UTC(), Entries: []logExportEntry{}}
		for _, l := range r.Logs {
			if l.Sequence < 1 {
				return invalid("log_export_provenance", "A retained transition has invalid sequence provenance.")
			}
			e := logExportEntry{Sequence: l.Sequence, TaskID: seam.OpaqueID(l.TaskID), AttemptID: seam.OpaqueID(l.AttemptID), CommandID: seam.OpaqueID(l.CommandID),
				ReceiptID: seam.OpaqueID(l.ReceiptID), Event: l.Event, Reason: l.Reason, Outcome: seam.Outcome(l.Outcome), CreatedAt: parseTime(l.CreatedAt)}
			if l.AttemptID != "" {
				t, a := r.attempt(seam.OpaqueID(l.AttemptID))
				if a == nil || (l.TaskID != "" && string(t.ID) != l.TaskID) {
					return invalid("log_export_provenance", "A retained transition has invalid attempt provenance.")
				}
				e.OperationID = seam.OpaqueID(a.OperationID)
			}
			if n := len(out.Entries); n > 0 && e.Sequence != out.Entries[n-1].Sequence+1 {
				return invalid("log_export_gap", "The retained transition log has an unexplained sequence gap.")
			}
			out.Entries = append(out.Entries, e)
		}
		out.EntryCount = len(out.Entries)
		if out.EntryCount > 0 {
			out.FirstSequence, out.LastSequence = out.Entries[0].Sequence, out.Entries[out.EntryCount-1].Sequence
			out.PrunedThrough = out.FirstSequence - 1
		}
		return nil
	})
	return out, err
}
