package anthropic

import (
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// servedModelName keeps the model id message_start reports. An id that is not
// a plain token is named as unrecognized, so it still shows as reported and
// different instead of reading as absent.
func servedModelName(reported string) string {
	if reported == "" {
		return ""
	}
	if name := boundedToken(reported); name != "" {
		return name
	}
	return "unrecognized"
}

// noteServed puts what Anthropic reports it ran beside what this attempt asked
// for (model and wire_effort). served_differs is expected when an alias was
// requested, because the reply names its dated snapshot. The served_* names
// match the OpenAI-compatible adapter's. Thinking tokens are part of
// output_tokens; both are null when Anthropic did not report them.
func noteServed(unit *diag.Unit, requested, served string, usage *seam.Usage) {
	unit.Set("served_model", served)
	unit.Set("served_reported", served != "")
	unit.Set("served_differs", served != "" && served != requested)
	unit.Set("output_tokens", usageFact(usage, "output_tokens"))
	unit.Set("thinking_tokens", usageFact(usage, "thinking_tokens"))
}
