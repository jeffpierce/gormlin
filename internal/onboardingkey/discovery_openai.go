package onboardingkey

import (
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/openai/modelpage"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func decodeOpenAI(raw []byte) ([]seam.ProviderModel, error) {
	var body struct {
		Data []struct {
			ID      string          `json:"id"`
			OwnedBy string          `json:"owned_by"`
			Created json.RawMessage `json:"created"`
		} `json:"data"`
	}
	if !completeJSON(raw, &body) {
		return nil, invalid("inventory_invalid")
	}
	out := make([]seam.ProviderModel, 0, len(body.Data))
	for _, item := range body.Data {
		if !validModelID(item.ID) {
			continue
		}
		model := seam.ProviderModel{ID: item.ID, DisplayName: item.ID, CreatedAt: optionalOpenAIUnixSeconds(item.Created, item.ID), RemoteModel: item.ID, RemoteHost: "api.openai.com"}
		if purpose, chatAudio := openAIChatSupport(item.ID); purpose != "" {
			model.UnavailableReason = seam.ChatUnsupportedOpenAIPrefix + purpose
		} else if chatAudio {
			// Enrolled discovery replaces this fallback with the model page's
			// input modalities when published (openai.attachPublishedFacts).
			model.Capabilities = &seam.ModelCapabilities{InputModalities: []string{"text", "audio"}}
			slog.Debug("openai chat audio fallback applied", "module", string(seam.ModuleModelDiscovery),
				"model_id", item.ID, "basis", "chat_completions_audio_family", "input_modalities", model.Capabilities.InputModalities)
		}
		out = append(out, model)
	}
	attachOpenAIEfforts(out)
	return out, nil
}

// openAINonChatRules name the OpenAI model families /v1/models lists that
// cannot serve a chat turn on this route (Chat Completions or Responses).
// /v1/models reports no capability, so the family is read from the model ID.
// After the Chat Completions audio exceptions below, an ID no rule names
// stays a chat candidate, so a new chat model (gpt-6-luna) is
// never hidden. A rule that misses leaves a pickable row whose send names
// OpenAI's own refusal; a rule that over-matched would hide a chat model.
var openAINonChatRules = []struct{ kind, value, purpose string }{
	{"token", "embedding", "embedding"},      // text-embedding-3-large, text-embedding-ada-002
	{"token", "tts", "speech"},               // tts-1, tts-1-hd, gpt-4o-mini-tts
	{"token", "whisper", "transcription"},    // whisper-1
	{"token", "transcribe", "transcription"}, // gpt-4o-transcribe, gpt-4o-mini-transcribe
	{"prefix", "dall-e", "image"},            // dall-e-2, dall-e-3
	{"prefix", "gpt-image", "image"},         // gpt-image-1, gpt-image-1-mini
	{"prefix", "chatgpt-image", "image"},     // chatgpt-image-latest
	{"token", "sora", "video"},               // sora-2, sora-2-pro
	{"token", "moderation", "moderation"},    // omni-moderation-latest, text-moderation-stable
	{"token", "realtime", "realtime"},        // gpt-realtime, gpt-4o-realtime-preview (Realtime API only)
	{"token", "audio", "audio"},              // other audio endpoints
	{"exact", "babbage-002", "completions"},  // legacy /v1/completions only
	{"exact", "davinci-002", "completions"},  // legacy /v1/completions only
	{"prefix", "gpt-3.5-turbo-instruct", "completions"},
	{"prefix", "computer-use", "computer_use"}, // computer-use-preview needs the computer tool
}

// openAIChatSupport returns a non-chat purpose (empty for a chat candidate)
// and whether the family takes input_audio on Chat Completions. A fine-tuned ID
// (ft:<base>:<org>:<suffix>:<id>) is judged by its base model only, never by
// the owner's free-form suffix.
func openAIChatSupport(id string) (nonChatPurpose string, chatAudio bool) {
	base := strings.ToLower(id)
	if rest, fineTuned := strings.CutPrefix(base, "ft:"); fineTuned {
		base, _, _ = strings.Cut(rest, ":")
	}
	// Match only these exact families and their dated snapshots, never a
	// prefix that could also admit a realtime, transcription or speech model.
	switch modelpage.PageID(base) {
	case "gpt-audio", "gpt-audio-mini", "gpt-audio-1.5", "gpt-4o-audio-preview", "gpt-4o-mini-audio-preview":
		return "", true
	}
	tokens := strings.FieldsFunc(base, func(r rune) bool { return r == '-' || r == '_' || r == ':' || r == '/' })
	for _, candidate := range openAINonChatRules {
		matched := false
		switch candidate.kind {
		case "exact":
			matched = base == candidate.value
		case "prefix":
			matched = strings.HasPrefix(base, candidate.value)
		case "token":
			for _, token := range tokens {
				matched = matched || token == candidate.value
			}
		}
		if matched {
			return candidate.purpose, false
		}
	}
	return "", false
}

// optionalOpenAIUnixSeconds keeps OpenAI's model-object creation timestamp distinct
// from released_at. It orders API inventory without claiming that a mutable alias
// was released at the model object's creation time.
func optionalOpenAIUnixSeconds(raw json.RawMessage, modelID string) *time.Time {
	if len(raw) == 0 || isNull(raw) {
		return nil
	}
	var value int64
	if json.Unmarshal(raw, &value) != nil || value < 0 || value > 253402300799 {
		slog.Debug("provider model optional metadata ignored", "provider", "openai", "model_id", modelID, "field", "created", "cause", "invalid_timestamp")
		return nil
	}
	created := time.Unix(value, 0).UTC()
	return &created
}
