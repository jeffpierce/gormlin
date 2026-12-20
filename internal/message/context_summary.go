package message

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextSummaryInstruction asks for the continuation brief (contextbrief owns
// its shape and wording, shared with compact_controlled's handoff).
const contextSummaryInstruction = contextbrief.SummaryInstruction

type summarySink struct {
	text           strings.Builder
	estimatedLimit int64
}

// The direct subscription wire has no output cap. Apply the host's own
// estimate both to deltas and to final-only content before checkpointing.
func (s *summarySink) checkSize(size int) error {
	if size > 256<<10 {
		return errors.New("context summary exceeds the retained summary bound")
	}
	if s.estimatedLimit > 0 && contextplan.EstimateBytes(size) > s.estimatedLimit {
		return errContextSummaryOutputCapped
	}
	return nil
}

func (s *summarySink) Emit(event seam.StreamEvent) error {
	if event.EventType == seam.StreamContentDelta && event.Delta != nil {
		for _, block := range event.Delta.Blocks {
			if block.Type == seam.ContentBlockText {
				if err := s.checkSize(s.text.Len() + len(block.Text)); err != nil {
					return err
				}
				s.text.WriteString(block.Text)
			}
		}
	}
	return nil
}

func appendCompletedContextCheckpoint(job *dispatchJob, req *seam.DispatchRequest, checkpoint seam.ContextCheckpoint) {
	if job == nil || req == nil || checkpoint.ID == "" {
		return
	}
	req.ContextCheckpointFact = checkpoint.HostFact()
}

// Summary requests use the same admitted account/model but no executable tools,
// live-control handoff, or inbox-delivery observer. They are separately billed.
func (a *Authority) summarizeContextChunk(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest) (string, seam.OpaqueID, error) {
	if a.usageStore == nil || !job.provider.hasMetadata {
		return "", "", errContextSummaryUnavailable
	}
	collector := &summarySink{}
	if req.Binding.RouteTypeID == providerconfig.RouteTypeOpenAISubscriptionResponses {
		collector.estimatedLimit = req.MaxTokens
		if collector.estimatedLimit <= 0 {
			return "", "", errContextSummaryNoSpace
		}
	}
	priorAttempts := len(job.usageAttemptIDs)
	var result seam.DispatchOutcome
	var err error
	if job.policyStream != nil {
		result, err = a.dispatchWithHiddenHTTPRetry(ctx, job, adapter, req, collector, job.policyStream)
	} else {
		result, err = a.dispatchWithUsage(ctx, job, adapter, req, collector)
	}
	var id seam.OpaqueID
	if len(job.usageAttemptIDs) > priorAttempts {
		id = job.usageAttemptIDs[len(job.usageAttemptIDs)-1]
	}
	if result.StopReason == seam.StopReasonMaxTokens {
		return "", id, errContextSummaryOutputCapped
	}
	if result.Failure != nil {
		err = errors.Join(err, *result.Failure)
	}
	if err != nil {
		return "", id, fmt.Errorf("%w: %w", errContextSummaryFailed, err)
	}
	if result.StopReason == seam.StopReasonToolUse || len(result.ToolCalls) != 0 {
		return "", id, errContextSummaryToolUse
	}
	text := strings.TrimSpace(collector.text.String())
	if text == "" && result.AssistantContent != nil {
		for _, block := range result.AssistantContent.Blocks {
			if block.Type == seam.ContentBlockText {
				if err := collector.checkSize(collector.text.Len() + len(block.Text)); err != nil {
					return "", id, err
				}
				collector.text.WriteString(block.Text)
			}
		}
		text = strings.TrimSpace(collector.text.String())
	}
	if text == "" {
		return "", id, errContextSummaryUnusable
	}
	if err := collector.checkSize(len(text)); err != nil {
		return "", id, err
	}
	return text, id, nil
}
