package ollama

import (
	"crypto/sha256"
	"encoding/hex"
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
	req  seam.DispatchRequest
	body []byte
}

func (v standingInstructionLogValue) LogValue() slog.Value {
	return slog.GroupValue(standingInstructionLogAttrs(v.req, v.body)...)
}

// standingInstructionLogAttrs is reached through slog.LogValuer, after the
// diagnostic handler accepts the module and level. That keeps JSON decoding
// and hashing out of ordinary sends and disabled debug records.
func standingInstructionLogAttrs(req seam.DispatchRequest, body []byte) []slog.Attr {
	fields := []slog.Attr{
		slog.String("standing_instruction_wrapper_format", provider.StandingAgentInstructionWrapperFormat),
		slog.String("config_revision", req.Command.ConfigRevision.String()),
		slog.Int("history_entry_count", len(req.History.Entries)),
		slog.Bool("definition_present", req.AgentDefinition != nil),
	}
	if req.AgentDefinition == nil {
		return fields
	}
	effective := req.AgentDefinition.EffectiveInstructions()
	fields = append(fields,
		slog.String("standing_agent_id", string(req.AgentDefinition.StandingAgentID)),
		slog.Uint64("definition_revision", req.AgentDefinition.Revision),
		slog.String("definition_digest", req.AgentDefinition.Digest),
		slog.String("effective_instruction_sha256", instructionDigest(effective)),
		slog.Int("effective_instruction_bytes", len([]byte(effective))),
	)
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
			slog.String("encoded_current_instruction_sha256", instructionDigest(message.Content)),
			slog.Int("encoded_current_instruction_bytes", len([]byte(message.Content))),
			slog.Bool("encoded_instruction_matches_wrapper", message.Content == provider.ComposeStandingAgentInstructions(effective)),
		)
		return fields
	}
	return append(fields, slog.Bool("encoded_instruction_observed", false))
}

func instructionDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
