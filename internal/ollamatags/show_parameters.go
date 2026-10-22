package ollamatags

import (
	"math"
	"strconv"
	"strings"
)

// Parameters are the Modelfile PARAMETER values Gormlin reads from /api/show
// "parameters" (one "name value" pair per line). Only the two that change
// what Gormlin sends or budgets are interpreted; an absent or malformed value
// is nil, never a guess.
type Parameters struct {
	// NumCtx is the model's own num_ctx: Ollama runs the model with this
	// context when a request does not send options.num_ctx.
	NumCtx *int64
	// Temperature is the model's own sampling temperature.
	Temperature *float64
}

// ShowParameters parses /api/show "parameters". Repeated names (stop) are
// ignored; a repeated num_ctx or temperature with a different value is
// treated as unknown.
func ShowParameters(text string) Parameters {
	var out Parameters
	conflict := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "num_ctx":
			value, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || value <= 0 || (out.NumCtx != nil && *out.NumCtx != value) {
				conflict["num_ctx"] = true
				continue
			}
			out.NumCtx = &value
		case "temperature":
			value, err := strconv.ParseFloat(fields[1], 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 ||
				(out.Temperature != nil && *out.Temperature != value) {
				conflict["temperature"] = true
				continue
			}
			out.Temperature = &value
		}
	}
	if conflict["num_ctx"] {
		out.NumCtx = nil
	}
	if conflict["temperature"] {
		out.Temperature = nil
	}
	return out
}

// RuntimeContext is the context Ollama runs a model with when the request
// sends no num_ctx and the Modelfile sets one: Ollama clamps num_ctx to the
// model's trained context (server/sched.go effectiveContext). Zero means the
// Modelfile does not decide it.
func (p Parameters) RuntimeContext(trained int64) int64 {
	if p.NumCtx == nil {
		return 0
	}
	if trained > 0 && *p.NumCtx > trained {
		return trained
	}
	return *p.NumCtx
}
