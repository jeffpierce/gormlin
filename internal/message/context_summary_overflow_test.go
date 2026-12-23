package message

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func runOverflow(t *testing.T, w int64, source string, caps int, refuse func(int, seam.DispatchRequest) *seam.ContextOverflow) *joinRun {
	t.Helper()
	r := &joinRun{outer: joinOuter()}
	var err error
	if r.project, err = contextplan.Project(r.outer, nil); err != nil {
		t.Fatal(err)
	}
	r.plan = contextplan.Plan{Source: source, SourceView: contextplan.SourceViewCanonical}
	if source == "" {
		if r.plan, err = contextplan.Prepare(r.outer, nil, 1, contextplan.SourceViewAttributed); err != nil {
			t.Fatal(err)
		}
	}
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		r.requests = append(r.requests, req)
		r.parks = append(r.parks, *r.job.policySummary)
		n := len(r.requests)
		if n <= caps {
			return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
		}
		if over := refuse(n, req); over != nil {
			failure := seam.NewContextOverflowError("test", *over, "too long")
			return seam.DispatchOutcome{Failure: &failure}, nil
		}
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn, AssistantContent: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "REQUESTS: continue"}}}}, nil
	}}
	r.job = samplingTurnJob(adapter)
	r.job.cmd = r.outer.Command
	a := samplingAuthority(&samplingUsage{})
	var logs bytes.Buffer
	a.log = slog.New(slog.NewTextHandler(&logs, nil))
	budget := contextSummaryWindow(w, 2048, 0, seam.ContextWindowMeasurement{}, false, 1, w)
	r.summary, r.sent, _, r.err = a.summarizeContextSource(context.Background(), r.job, adapter, r.project, r.plan, nil, budget, 2048, 0, nil, nil, false)
	r.logs = logs.String()
	return r
}

func TestSummaryOverflowDenseSource(t *testing.T) {
	source := strings.Repeat("密度 123456789\n", 210000)
	var accepted strings.Builder
	refused := 0
	limit := int64(1000000)
	r := runOverflow(t, limit, source, 0, func(n int, req seam.DispatchRequest) *seam.ContextOverflow {
		count := contextplan.Estimate(req) * 3 / 2
		if count > limit {
			refused++
			if n != 1 {
				t.Errorf("refusal on call %d", n)
			}
			return &seam.ContextOverflow{RequestedTokens: &count, LimitTokens: &limit}
		}
		_, chunk, _ := strings.Cut(retryChunkText(req), "\n")
		accepted.WriteString(chunk)
		return nil
	})
	if strings.Count(r.logs, "message: context summary request cut") != 1 || !strings.Contains(r.logs, "limit_tokens=1000000") || !strings.Contains(r.logs, "requested_tokens=1496928") {
		t.Errorf("missing cut counts: %s", r.logs)
	}
	if r.err != nil || refused != 1 || accepted.String() != source {
		t.Fatalf("err=%v refused=%d accepted=%d/%d", r.err, refused, accepted.Len(), len(source))
	}
}

func refuseOnce(n int, _ seam.DispatchRequest) *seam.ContextOverflow {
	if n == 1 {
		return &seam.ContextOverflow{}
	}
	return nil
}

func TestSummaryOverflowNoCount(t *testing.T) {
	r := runOverflow(t, 8192, "", 0, refuseOnce)
	if r.err != nil || len(r.parks) < 2 || r.parks[1].EstimateScale != .5 || r.parks[1].PendingSourceBytes >= r.parks[0].PendingSourceBytes {
		t.Fatalf("err=%v calls=%d", r.err, len(r.parks))
	}
}

func TestSummaryOverflowExhausted(t *testing.T) {
	r := runOverflow(t, 65536, strings.Repeat("abc", 100000), 0, func(int, seam.DispatchRequest) *seam.ContextOverflow { return &seam.ContextOverflow{} })
	failure := contextPreparationFailure(r.err, nil)
	if len(r.requests) != 4 || failure.UnderlyingCause.Reason != "summary_request_too_long" || !strings.Contains(failure.Message, "too large") {
		t.Fatalf("calls=%d cause=%s message=%s", len(r.requests), failure.UnderlyingCause.Reason, failure.Message)
	}
}

func TestSummaryOverflowCompact(t *testing.T) {
	r := runOverflow(t, 8192, "", 2, func(n int, req seam.DispatchRequest) *seam.ContextOverflow {
		return refuseOnce(n-2, req)
	})
	if r.err != nil || len(r.requests) < 4 || !isCompactRequest(r.requests[2]) || !isCompactRequest(r.requests[3]) || !r.requests[3].ContextSummaryRetry || r.parks[3].PendingSourceBytes >= r.parks[2].PendingSourceBytes {
		t.Fatalf("err=%v calls=%d", r.err, len(r.requests))
	}
}

func TestSummaryOverflowResume(t *testing.T) {
	r := runOverflow(t, 8192, "", 0, refuseOnce)
	if len(r.parks) < 2 {
		t.Fatalf("no cut: %v", r.err)
	}
	f, store, err := resumeParked(t, r, 1, nil)
	if err != nil || store.saved == nil || len(f.requests) < 2 || !r.parks[1].pendingRequestMatches(f.requests[0]) {
		t.Fatalf("resume err=%v calls=%d", err, len(f.requests))
	}
	for _, req := range f.requests {
		if contextplan.Estimate(req) > (8192-2048)/2 {
			t.Fatal("lost calibration")
		}
	}
}

func TestSummaryOverflowReplay(t *testing.T) {
	observed, count, limit := int64(911350), int64(1864918), int64(1000000)
	b := contextSummaryWindow(limit, 32768, 1318422, seam.ContextWindowMeasurement{InputTokens: &observed}, false, 1, limit)
	// Apply the refusal to the actual estimate from the incident.
	b.recalibrate(1329749, 32768, seam.ContextOverflow{RequestedTokens: &count, LimitTokens: &limit})
	if got := b.inputLimit(32768); got != int64(float64(limit-32768)*1329749/float64(count)*.95) {
		t.Fatalf("input budget %d", got)
	}
}

func TestSummaryOverflowOutputRetry(t *testing.T) {
	r := runOverflow(t, 8192, "", 1, func(n int, req seam.DispatchRequest) *seam.ContextOverflow { return refuseOnce(n-1, req) })
	if r.err != nil || len(r.requests) < 3 || isCompactRequest(r.requests[2]) || !r.requests[2].ContextSummaryRetry || r.requests[2].MaxTokens != 4096 || r.parks[2].PendingSourceBytes >= r.parks[1].PendingSourceBytes {
		t.Fatalf("err=%v calls=%d", r.err, len(r.requests))
	}
}
