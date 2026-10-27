package dag

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) QueryDAG(ctx context.Context, q seam.DAGQuery) (out seam.DAGSnapshot, err error) {
	if q.Limit < 0 || q.Limit > maxPage || q.BeforeSequence < 0 || q.HoldsAfterSequence < 0 || q.HoldLimit < 0 || q.HoldLimit > maxPage {
		return out, invalid("query_bounds", "DAG query bounds are invalid")
	}
	if q.Limit == 0 {
		q.Limit = 25
	}
	if q.HoldLimit == 0 {
		q.HoldLimit = 25
	}
	if err = s.conversations.ValidateEndpointReadTx(ctx, nil, q.Endpoint); err != nil {
		return out, err
	}
	principal := string(q.Endpoint.PrincipalID)
	out.SchemaVersion = seam.DAGSnapshotSchema
	out.GeneratedAt = time.Now().UTC()
	out.Holds = []seam.DAGHoldSnapshot{}
	out.Revision = s.catalogRevision()
	err = s.readAll(func(all []*runDoc) error {
		for i := len(all) - 1; i >= 0; i-- {
			r := all[i]
			if r.Principal != principal || (q.BeforeSequence > 0 && r.Sequence >= q.BeforeSequence) {
				continue
			}
			if len(out.Runs) == q.Limit {
				out.HasMore = true
				break
			}
			out.Runs = append(out.Runs, summarize(r))
		}
		if out.Runs == nil {
			out.Runs = []seam.DAGRunSummary{}
		}
		if out.HasMore {
			out.NextBeforeSequence = out.Runs[len(out.Runs)-1].Sequence
		}
		if q.RunID != "" {
			for _, r := range all {
				if r.RunID != q.RunID {
					continue
				}
				if r.Principal != principal {
					return invalid("principal_scope", "DAG run belongs to another principal")
				}
				snap, er := s.snapshotRun(ctx, r)
				if er != nil {
					return er
				}
				out.Run = &snap
			}
			if out.Run == nil {
				return invalid("run_missing", "The DAG run does not exist.")
			}
		}
		out.Holds, out.HoldsHasMore, out.NextHoldSequence = s.holdPage(all, principal, q.RunID, q.HoldsAfterSequence, q.HoldLimit, q.IncludeSettledHolds)
		return nil
	})
	if err != nil {
		return seam.DAGSnapshot{}, err
	}
	if out.Run != nil {
		for i := range out.Run.Tasks {
			if out.Run.Tasks[i].EffectiveResultID, err = s.effectiveResultID(ctx, runProducer(out.Run, principal), out.Run.Tasks[i]); err != nil {
				return seam.DAGSnapshot{}, err
			}
		}
	}
	ids := []seam.OpaqueID{}
	if out.Run != nil {
		ids = append(ids, out.Run.Parent.StandingAgentID)
		for _, task := range out.Run.Tasks {
			ids = append(ids, task.Spec.StandingAgentID)
		}
	}
	out.ConfigurationRevision, out.Agents, err = s.configuration.ReadDAGAgentsTx(ctx, nil, ids)
	if err != nil {
		return seam.DAGSnapshot{}, err
	}
	if out.Run != nil {
		for i := range out.Agents {
			meta, e := s.laneDismissal(ctx, seam.OpaqueID(principal), out.Run, out.Agents[i])
			if e != nil {
				return seam.DAGSnapshot{}, e
			}
			out.Agents[i].Dismissal = meta
		}
	}
	out.Agents, err = s.configuration.HydrateDAGAgents(ctx, out.ConfigurationRevision, out.Agents)
	if err != nil {
		return seam.DAGSnapshot{}, err
	}
	if b, _ := json.Marshal(out); len(b) > 16<<20 {
		return seam.DAGSnapshot{}, invalid("snapshot_bound", "DAG snapshot exceeds its bound")
	}
	return out, nil
}

func summarize(r *runDoc) seam.DAGRunSummary {
	sum := seam.DAGRunSummary{RunID: r.RunID, Sequence: r.Sequence, Title: r.Title, State: r.State, Revision: r.Revision,
		Parent: r.Parent, CreatedAt: parseTime(r.CreatedAt), StopRequested: r.StopRequested}
	counts := seam.DAGTaskCounts{}
	for _, t := range r.Tasks {
		counts.Total++
		switch t.State {
		case "completed":
			counts.Completed++
		case "failed":
			counts.Failed++
		case "cancelled":
			counts.Cancelled++
		case "held":
			counts.Held++
		case "running":
			counts.Active++
		case "pending", "ready":
			if t.Current != "" {
				counts.Active++
			} else {
				counts.Pending++
			}
		default:
			counts.Unknown++
		}
	}
	sum.Progress = &counts
	return sum
}

// snapshotRun projects one run Body onto the wire snapshot.
func (s *Store) snapshotRun(ctx context.Context, r *runDoc) (seam.DAGRunSnapshot, error) {
	out := seam.DAGRunSnapshot{DAGRunSummary: summarize(r), DefinitionDigest: r.DefinitionDigest, Workspace: r.Workspace,
		ParentBinding: r.ParentBinding.Binding, ParentRouteModel: r.ParentBinding.RouteModel}
	if rawDigest(r.Definition) != r.DefinitionDigest {
		return out, invalid("definition_digest", "DAG run definition digest is invalid")
	}
	out.Tasks = []seam.DAGTaskSnapshot{}
	for _, t := range r.Tasks {
		snap := seam.DAGTaskSnapshot{TaskID: t.ID, Spec: t.Spec, State: t.State, Reason: t.Reason, CurrentAttemptID: t.Current, Attempts: []seam.DAGAttemptSnapshot{}}
		if snap.Spec.Key == "" {
			snap.Spec.Key = t.Key
		}
		for _, a := range t.Attempts {
			as, err := attemptSnapshot(a)
			if err != nil {
				return out, err
			}
			snap.Attempts = append(snap.Attempts, as)
		}
		out.Tasks = append(out.Tasks, snap)
	}
	out.Logs = []seam.DAGLogEntry{}
	for i := len(r.Logs) - 1; i >= 0 && len(out.Logs) < maxRecentLogs; i-- {
		l := r.Logs[i]
		out.Logs = append(out.Logs, seam.DAGLogEntry{CommandID: seam.OpaqueID(l.CommandID), ReceiptID: seam.OpaqueID(l.ReceiptID), Sequence: l.Sequence,
			TaskID: seam.OpaqueID(l.TaskID), AttemptID: seam.OpaqueID(l.AttemptID), Event: l.Event, Reason: l.Reason, Outcome: seam.Outcome(l.Outcome), CreatedAt: parseTime(l.CreatedAt)})
	}
	if len(r.Logs) > 0 && r.Logs[0].Sequence > 1 {
		out.LogsPrunedThrough = r.Logs[0].Sequence - 1
	}
	return out, nil
}

func attemptSnapshot(a *attemptDoc) (seam.DAGAttemptSnapshot, error) {
	if a.ConfigRevision == 0 {
		return seam.DAGAttemptSnapshot{}, invalid("attempt_config_revision", "DAG attempt configuration revision is invalid")
	}
	out := seam.DAGAttemptSnapshot{AttemptID: a.ID, Ordinal: a.Ordinal, State: a.State, WorkOriginID: a.WorkOriginID, ChildReceiptID: a.ChildReceiptID,
		ConfigRevision: a.ConfigRevision, OperationID: seam.OpaqueID(a.OperationID), CancelRequested: a.CancelRequested, CancelResponse: a.CancelResponse,
		Reason: a.Reason, CreatedAt: parseTime(a.CreatedAt), Results: []seam.DAGResultRef{}, Dependencies: []seam.DAGDependencyRef{},
		NativeAbandonRetry: a.NativeRetry, OrdinaryOrphanRetry: a.OrdinaryRetry}
	if a.Admission != nil {
		ad := a.Admission
		if ad.SchemaVersion != seam.ChildAdmissionSchema || ad.WorkOriginID != a.WorkOriginID || ad.ReceiptID != a.ChildReceiptID ||
			ad.ConfigRevision != a.ConfigRevision || ad.Child.ConversationID == "" || ad.Child.StandingAgentID == "" || ad.Child.HeadID == "" {
			return out, invalid("attempt_child", "DAG child admission linkage is invalid")
		}
		out.Child = ad.Child
	} else if a.WorkOriginID != "" || a.ChildReceiptID != "" {
		return out, invalid("attempt_child", "DAG attempt child linkage is incomplete")
	}
	for _, r := range a.Results {
		out.Results = append(out.Results, seam.DAGResultRef{ResultID: r.ResultID, ReceiptID: r.ReceiptID, Sequence: r.Sequence, Source: r.Source, Outcome: seam.Outcome(r.Outcome)})
	}
	out.Dependencies = append(out.Dependencies, a.Deps...)
	return out, nil
}

func (s *Store) ScanRuns(ctx context.Context, afterSequence int64, limit int) ([]seam.DAGRunSummary, bool, error) {
	if afterSequence < 0 || limit < 0 || limit > maxPage {
		return nil, false, invalid("scan_bounds", "DAG run scan bounds are invalid")
	}
	if limit == 0 {
		limit = 25
	}
	out := []seam.DAGRunSummary{}
	more := false
	err := s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			if r.Sequence <= afterSequence {
				continue
			}
			if len(out) == limit {
				more = true
				break
			}
			out = append(out, summarize(r))
		}
		return nil
	})
	return out, more, err
}

func parseDAGTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, invalid("timestamp_missing", "DAG state timestamp is missing")
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, invalid("timestamp_invalid", "DAG state timestamp is invalid")
	}
	return t, nil
}

// runProducer is the producer identity every child origin of the run carries.
func runProducer(r *seam.DAGRunSnapshot, principal string) seam.WorkProducerIdentity {
	return seam.WorkProducerIdentity{Kind: producerKind, ResourceID: r.RunID, PrincipalID: seam.OpaqueID(principal), StandingAgentID: r.Parent.StandingAgentID, ConversationID: r.Parent.ConversationID}
}
