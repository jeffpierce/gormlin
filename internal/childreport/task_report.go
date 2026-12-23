package childreport

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ObservationReport is the final report a captured result carries: the
// qualified one when the result names it, else the text after the last tool
// block of a result captured before reports had references.
func ObservationReport(obs seam.ChildResultObservation) *seam.Content {
	if obs.FinalAssistantReport != nil {
		return obs.FinalAssistantContent
	}
	content, _ := FinalAssistantContent(obs.Response, nil, obs.Source.OperationID)
	return content
}

// WithTaskReport returns the result that ends a Jobs attempt with its whole
// report as its final report: the worker's task_complete text, the final
// message of the turn that called it and, when given, the final message of the
// turn before. A message already contained in an earlier part is not repeated.
func WithTaskReport(obs seam.ChildResultObservation, report string, before *seam.ChildResultObservation) seam.ChildResultObservation {
	type part struct {
		heading string
		content *seam.Content
	}
	text := seam.TextContent(report)
	parts := []part{{"task_complete report:", &text}, {"Final message:", ObservationReport(obs)}}
	if before != nil {
		parts = append(parts, part{"Final message of the turn before:", ObservationReport(*before)})
	}
	var kept []part
	seen := ""
	for _, p := range parts {
		if p.content == nil {
			continue
		}
		body := strings.TrimSpace(textBlocks(*p.content))
		if len(ImageReferences(*p.content)) == 0 && (body == "" || strings.Contains(seen, body)) {
			continue
		}
		seen += "\n" + body
		kept = append(kept, p)
	}
	out := seam.Content{}
	for i, p := range kept {
		if len(kept) > 1 {
			heading := p.heading + "\n"
			if i > 0 {
				heading = "\n\n" + heading
			}
			out.Blocks = append(out.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: heading})
		}
		out.Blocks = append(out.Blocks, p.content.Blocks...)
	}
	obs.FinalAssistantReport = &seam.AssistantReportReference{Kind: seam.AssistantReportTask}
	obs.FinalAssistantContent = &out
	return obs
}
