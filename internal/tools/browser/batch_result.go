package browser

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/mcpresult"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	// batchInlineBytes is how much text of one batch the model gets, the bound
	// of a connector's answer. A longer answer is saved whole (fitBatch).
	batchInlineBytes = 256 << 10
	maxStepMessage   = 2000
)

// batchStepRow is one step as the agent reads it. Page content is never in a
// row; it follows in its own frame.
type batchStepRow struct {
	Index  int    `json:"index"`
	Action string `json:"action"`
	Status string `json:"status"` // done, failed, refused, stopped, not_run
	Cause  string `json:"cause,omitempty"`
	// Effect is set when what the step did to the page is not known.
	Effect  string `json:"effect,omitempty"`
	Message string `json:"message,omitempty"`
}

type batchSummary struct {
	Action         string         `json:"action"`
	Message        string         `json:"message"`
	StepsRequested int            `json:"steps_requested"`
	StepsRun       int            `json:"steps_run"`
	StepsDone      int            `json:"steps_done"`
	StoppedAt      *int           `json:"stopped_at,omitempty"`
	Steps          []batchStepRow `json:"steps"`
}

// batchRun is one batch's progress. mu guards it: a Stop reads it while the
// handler is still writing (stopped).
type batchRun struct {
	callID  string
	started time.Time
	calls   []batchCall

	mu        sync.Mutex
	steps     []batchStepRow
	blocks    []tools.Block
	ran, done int
	stoppedAt int // -1 while no step failed
	effect    seam.EffectState
	failure   *tools.Failure
}

func stepName(index int, action string) string { return fmt.Sprintf("actions[%d] (%s)", index, action) }

func (r *batchRun) begin(index int) {
	r.mu.Lock()
	r.ran = index + 1
	r.mu.Unlock()
}

func (r *batchRun) unfinished() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done < len(r.calls)
}

// finish records the step under way and reports whether the batch stops.
func (r *batchRun) finish(call tools.ToolCall, result tools.ToolResult) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := r.ran - 1
	row := batchStepRow{Index: index, Action: r.calls[index].action, Status: "done"}
	outcome, effect, cause := tools.CallOutcome(call, result)
	if effect == seam.EffectUnknown {
		row.Effect = "unknown"
	}
	if result.IsError {
		row.Status, row.Cause = "failed", stepCause(result, cause)
		switch outcome {
		case seam.UnitOutcomeRefused:
			row.Status = "refused"
		case seam.UnitOutcomeCancelled:
			row.Status = "stopped"
		}
		r.stoppedAt = index
	} else {
		r.done++
	}
	if effectRank(effect) >= effectRank(r.effect) {
		r.effect = effect
	}
	if result.IsError || result.Failure != nil {
		r.failure = batchFailure(row, result, cause)
	}
	if result.IsError && hostText(result) && len(result.Content) <= maxStepMessage {
		row.Message = result.Content
	} else {
		r.keep(index, row.Action, result)
	}
	r.steps = append(r.steps, row)
	return result.IsError
}

// keep adds the step's content to the result.
func (r *batchRun) keep(index int, action string, result tools.ToolResult) {
	var text []string
	var images []tools.Block
	for _, block := range result.Blocks {
		if block.Type == tools.BlockTypeImage {
			block.Filename = fmt.Sprintf("%s-step-%d.jpg", r.callID, index)
			images = append(images, block)
		} else if block.Text != "" {
			text = append(text, block.Text)
		}
	}
	content := stepName(index, action) + " result:\n" + strings.Join(text, "\n")
	r.blocks = append(append(r.blocks, tools.Block{Type: tools.BlockTypeText, Text: content}), images...)
}

// fitBatch shortens an answer too long for the model. Each step longer than
// its share keeps its start and end, and so the frame around page content; the
// whole answer is saved first and can be read from there.
func (f *Family) fitBatch(ctx context.Context, result tools.ToolResult) tools.ToolResult {
	if len(result.Content) <= batchInlineBytes || f.Objects == nil {
		return result
	}
	saved, err := mcpresult.Mapper{Objects: *f.Objects}.RetainText(ctx, result.Content)
	if err != nil {
		return result // whole: nothing is cut that could not be read again
	}
	sizes := make([]int, len(result.Blocks))
	for i, block := range result.Blocks {
		sizes[i] = len(block.Text)
	}
	slices.Sort(sizes)
	room, share := batchInlineBytes, 0
	for i, size := range sizes { // what short steps leave goes to the long ones
		if share = room / (len(sizes) - i); size > share {
			break
		}
		room -= size
	}
	share = max(share, 2<<10) // a frame alone needs most of this
	note := tools.Block{Type: tools.BlockTypeText, Text: "Long step results are shortened here. " + provider.ToolResultReadInstruction(saved)}
	result.Blocks = append(result.Blocks, note)
	var texts []string
	for i := range result.Blocks {
		block := &result.Blocks[i]
		if block.Type == tools.BlockTypeText && len(block.Text) > share {
			head := strings.ToValidUTF8(block.Text[:share/2], "")
			tail := strings.ToValidUTF8(block.Text[len(block.Text)-share/2:], "")
			block.Text = fmt.Sprintf("%s\n[%d bytes left out]\n%s", head, len(block.Text)-len(head)-len(tail), tail)
		}
		if block.Type != tools.BlockTypeImage {
			texts = append(texts, block.Text)
		}
	}
	result.Content = strings.Join(texts, "\n\n")
	return result
}

// hostText is a failure that came back as an error, in the host's words.
func hostText(result tools.ToolResult) bool {
	return len(result.Blocks) == 1 && result.Blocks[0].Type == tools.BlockTypeText && !strings.HasPrefix(result.Content, "SECURITY FRAME")
}

// result lists every step, then the content of those that ran.
func (r *batchRun) result() (tools.ToolResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	summary := batchSummary{Action: "batch", StepsRequested: len(r.calls), StepsRun: r.ran, StepsDone: r.done, Steps: r.steps,
		Message: fmt.Sprintf("Did %d of %d steps on the page.", r.done, len(r.calls))}
	for index := r.ran; index < len(r.calls); index++ {
		summary.Steps = append(summary.Steps, batchStepRow{Index: index, Action: r.calls[index].action, Status: "not_run"})
	}
	if r.stoppedAt >= 0 {
		at := r.stoppedAt
		summary.StoppedAt = &at
		summary.Message += " Stopped at " + stepName(at, r.calls[at].action) + "; later steps were not run."
		if r.done > 0 {
			summary.Message += " What the earlier steps did stays done."
		}
	}
	if r.effect == seam.EffectUnknown {
		summary.Message += " What a step marked effect unknown did is not known: check the page before acting again."
	}
	result, err := tools.JSONResult(summary)
	if err != nil {
		return tools.ToolResult{}, err
	}
	result.IsError = r.stoppedAt >= 0
	for _, block := range r.blocks {
		if block.Type == tools.BlockTypeText {
			result.Content += "\n\n" + block.Text
		}
	}
	result.Blocks = append(result.Blocks, r.blocks...)
	if r.failure != nil {
		failure := *r.failure
		failure.Effect = r.effect
		if failure.Kind == tools.FailureRefused && r.effect != seam.EffectNone {
			failure.Kind = tools.FailureTool // refused as a whole would read as nothing done
		}
		result.Failure = &failure
	}
	return result, nil
}

// batchFailure is the batch's failure record from the step that caused it.
func batchFailure(row batchStepRow, result tools.ToolResult, cause seam.Cause) *tools.Failure {
	failure := tools.Failure{Kind: tools.FailureTool}
	if result.Failure != nil {
		failure = *result.Failure
	}
	failure.Cause = cause
	failure.Cause.Detail = strings.TrimSuffix(stepName(row.Index, row.Action)+": "+cause.Detail, ": ")
	return &failure
}

// effectRank orders what is known of the page: the batch reports the least
// certain of its steps.
func effectRank(effect seam.EffectState) int {
	switch effect {
	case seam.EffectUnknown:
		return 3
	case seam.EffectCommitted:
		return 2
	case seam.EffectObserved:
		return 1
	}
	return 0
}

// The code a browser refusal's text starts with, after the family's own name.
var stepCode = regexp.MustCompile(`^(?:browser\.[a-z_]+: )?(ERR-[A-Z-]+|[a-z_]+)(?: \([a-z_]+\))?: `)

func stepCause(result tools.ToolResult, cause seam.Cause) string {
	if cause.Code != "" {
		return string(cause.Code)
	}
	if match := stepCode.FindStringSubmatch(result.Content); match != nil {
		return match[1]
	}
	if cause.Type != "" && !strings.HasPrefix(cause.Type, "*") {
		return cause.Type
	}
	return "failed"
}
