package ollama

import (
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type encodedInstructionRequest struct {
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
}

// standingInstructionLogFields describes only bounded metadata at the point
// where the Ollama JSON body has been encoded. It deliberately excludes the
// request body and all instruction text.
type standingInstructionLogValue struct {
	req    seam.DispatchRequest
	body   []byte
	window int64 // the window the guide was sized against (requestPlan.standingWindow)
}

func (v standingInstructionLogValue) LogValue() slog.Value {
	return slog.GroupValue(standingInstructionLogAttrs(v.req, v.body, v.window)...)
}

// standingInstructionLogAttrs is reached through slog.LogValuer, after the
// diagnostic handler accepts the module and level. That keeps JSON decoding
// and hashing out of ordinary sends and disabled debug records.
func standingInstructionLogAttrs(req seam.DispatchRequest, body []byte, window int64) []slog.Attr {
	fields := []slog.Attr{
		slog.String("standing_instruction_wrapper_format", provider.StandingAgentInstructionWrapperFormat),
		slog.String("config_revision", req.Command.ConfigRevision.String()),
		slog.Int("history_entry_count", len(req.History.Entries)),
		slog.Bool("definition_present", req.AgentDefinition != nil),
	}
	standing, _ := provider.StandingInstructionsForWindow(req, window)
	fields = append(fields, slog.String("purpose", req.Purpose), slog.Bool("standing_instructions_expected", standing != ""))
	if req.AgentDefinition != nil {
		fields = append(fields,
			slog.String("standing_agent_id", string(req.AgentDefinition.StandingAgentID)),
			slog.Uint64("definition_revision", req.AgentDefinition.Revision),
			slog.Int64("agent_def_entry", req.AgentDefinition.AgentDefEntry),
			slog.Int("effective_instruction_bytes", len([]byte(req.AgentDefinition.EffectiveInstructions()))),
		)
	}
	if standing == "" {
		return fields
	}
	var encoded encodedInstructionRequest
	if err := json.Unmarshal(body, &encoded); err != nil {
		fields = append(fields, slog.Bool("encoded_instruction_observed", false))
		return fields
	}
	for _, message := range encoded.Messages {
		if message.Role != "system" {
			continue
		}
		fields = append(fields,
			slog.Bool("encoded_instruction_observed", true),
			slog.Int("encoded_current_instruction_bytes", len([]byte(message.Content))),
			slog.Bool("encoded_instruction_matches_wrapper", message.Content == standing),
		)
		return fields
	}
	return append(fields, slog.Bool("encoded_instruction_observed", false))
}
