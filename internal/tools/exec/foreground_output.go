package exec

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxCapturedStreamBytes = int(objects.MaxSize)

type foregroundOutput struct {
	Page                       *seam.JobOutputPage
	Stdout                     strings.Builder
	Stderr                     strings.Builder
	Truncated                  bool
	StdoutLimited              bool
	StderrLimited              bool
	LossSpans                  []outputLossSpan
	RedactedBytes              int64
	RedactionContextIncomplete bool
}

func readForegroundOutput(ctx context.Context, service seam.CommandJobs, actor seam.JobControlActor, target seam.JobTarget) (foregroundOutput, error) {
	var out foregroundOutput
	cursor, readBytes := int64(0), 0
	maxReadBytes := 2 * maxCapturedStreamBytes
	for {
		remainingRead := maxReadBytes - readBytes
		if remainingRead <= 0 {
			out.Truncated = true
			return out, nil
		}
		page, err := service.Output(ctx, actor, seam.JobOutputQuery{JobTarget: target, Cursor: cursor,
			MaxBytes: min(seam.JobOutputQueryBytes, remainingRead)})
		if err != nil {
			return out, err
		}
		out.RedactedBytes += page.RedactedBytes
		out.RedactionContextIncomplete = out.RedactionContextIncomplete || page.RedactionContextIncomplete
		if out.Page == nil {
			copyPage := page
			out.Page = &copyPage
		}
		for _, part := range page.Parts {
			readBytes += int(part.End - part.Start)
			if part.Gap {
				out.LossSpans = append(out.LossSpans, outputLossSpan{Start: part.Start, End: part.End, Reason: part.GapReason})
				continue
			}
			dst, limited := outputBuilder(&out, part.Source)
			if dst == nil {
				out.Truncated = true
				continue
			}
			remaining := maxCapturedStreamBytes - dst.Len()
			if remaining <= 0 {
				*limited = true
				out.Truncated = true
				continue
			}
			data := part.Data
			if len(data) > remaining {
				data = data[:remaining]
				*limited = true
				out.Truncated = true
			}
			_, _ = dst.Write(data)
		}
		if !page.HasMore || readBytes >= maxReadBytes || (out.Stdout.Len() >= maxCapturedStreamBytes && out.Stderr.Len() >= maxCapturedStreamBytes) {
			out.Truncated = out.Truncated || page.HasMore
			return out, nil
		}
		if page.NextCursor <= cursor {
			return out, fmt.Errorf("exec: retained foreground output cursor did not advance")
		}
		cursor = page.NextCursor
	}
}

func outputBuilder(out *foregroundOutput, source seam.JobOutputSource) (*strings.Builder, *bool) {
	switch source {
	case seam.JobStdout:
		return &out.Stdout, &out.StdoutLimited
	case seam.JobStderr:
		return &out.Stderr, &out.StderrLimited
	default:
		return nil, nil
	}
}
