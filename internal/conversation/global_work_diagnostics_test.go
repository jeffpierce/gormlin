package conversation

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type diagnosticActivityReader struct{ err error }

func (r *diagnosticActivityReader) ReadAgentWork(context.Context, seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	if r.err != nil {
		return seam.AgentActivitySnapshot{}, r.err
	}
	return seam.AgentActivitySnapshot{Available: true}, nil
}
func (r *diagnosticActivityReader) ReadActiveWork(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	return seam.AgentActivitySnapshot{}, nil
}
func (r *diagnosticActivityReader) ReadAllAgentWork(ctx context.Context) (seam.AgentActivitySnapshot, error) {
	return r.ReadAgentWork(ctx, "")
}

type diagnosticJobReader struct{ err error }

func (r *diagnosticJobReader) ReadActiveCommandJobs(context.Context) (seam.CommandJobActivitySnapshot, error) {
	if r.err != nil {
		return seam.CommandJobActivitySnapshot{}, r.err
	}
	return seam.CommandJobActivitySnapshot{Available: true}, nil
}

func TestGlobalWorkDependencyFailureAndRecovery(t *testing.T) {
	var logs bytes.Buffer
	agent := &diagnosticActivityReader{err: errors.New("journal read failed: token=secret123")}
	jobs := &diagnosticJobReader{err: errors.New("process registry unavailable")}
	s := &Store{log: slog.New(slog.NewTextHandler(&logs, nil)), activityReader: agent, commandJobActivity: jobs}
	observe := func() []seam.GlobalWorkIssue {
		a := s.readGlobalWorkActivity(context.Background())
		_, j := s.readCommandJobActivity(context.Background())
		a.checked["command_job_activity"] = true
		if j != nil {
			a.issues = append(a.issues, *j)
		}
		s.noteGlobalWorkDependencies(a.issues, a.checked)
		return a.issues
	}
	first := observe()
	if len(first) != 2 || !strings.Contains(first[0].Cause, "journal read failed") || strings.Contains(first[0].Cause, "secret123") {
		t.Fatalf("issues: %+v", first)
	}
	observe()
	if got := strings.Count(logs.String(), "global work dependency unavailable"); got != 2 {
		t.Fatalf("failure receipts = %d: %s", got, logs.String())
	}
	agent.err, jobs.err = nil, nil
	if got := observe(); len(got) != 0 {
		t.Fatalf("recovered issues: %+v", got)
	}
	if got := strings.Count(logs.String(), "global work dependency recovered"); got != 2 {
		t.Fatalf("recovery receipts = %d: %s", got, logs.String())
	}
}

func TestProducerAdmissionPreservesRedactedCause(t *testing.T) {
	err := typedAdmissionError(errors.New("resource read failed: token=secret123"), seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "Producer unavailable.")
	var typed seam.TypedError
	if !errors.As(err, &typed) || !strings.Contains(typed.UnderlyingCause.Message, "resource read failed") || strings.Contains(typed.UnderlyingCause.Message, "secret123") {
		t.Fatalf("typed cause: %+v", typed)
	}
	var logs bytes.Buffer
	refusalLog(slog.New(slog.NewTextHandler(&logs, nil)), err, "refused")
	if !strings.Contains(logs.String(), "resource read failed") || strings.Contains(logs.String(), "secret123") {
		t.Fatalf("receipt: %s", logs.String())
	}
}

func TestGlobalWorkShutdownCancellationHasNoRecoveryReceipt(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := &Store{log: log}
	checked := map[string]bool{"agent_activity": true}
	issue := seam.GlobalWorkIssue{Reader: "agent_activity", Cause: "snapshot unavailable (available=false closing=true)", Closing: true}

	s.noteGlobalWorkDependencies([]seam.GlobalWorkIssue{issue}, checked)
	if got := logs.String(); !strings.Contains(got, "level=DEBUG") || strings.Contains(got, "level=WARN") || strings.Contains(got, "level=INFO") {
		t.Fatalf("shutdown cancellation levels: %s", got)
	}
	logs.Reset()
	s.noteGlobalWorkDependencies(nil, checked)
	if got := logs.String(); strings.Contains(got, "global work dependency recovered") {
		t.Fatalf("shutdown-only cancellation produced recovery: %s", got)
	}
}
