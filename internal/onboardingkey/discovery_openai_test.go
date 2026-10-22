package onboardingkey

import (
	"testing"
	"time"
)

func TestDecodeOpenAICreationTimeIsNotReleaseDate(t *testing.T) {
	models, err := decodeOpenAI([]byte(`{"data":[{"id":"gpt-4o","created":1770000000},{"id":"mutable-alias","created":"bad"}]}`))
	if err != nil || len(models) != 2 {
		t.Fatalf("decode OpenAI models: models=%+v err=%v", models, err)
	}
	if models[0].CreatedAt == nil || !models[0].CreatedAt.Equal(time.Unix(1770000000, 0).UTC()) || models[0].ReleasedAt != nil {
		t.Fatalf("OpenAI catalog creation was not retained distinctly: %+v", models[0])
	}
	if models[1].CreatedAt != nil || models[1].ReleasedAt != nil {
		t.Fatalf("invalid catalog timestamp became release metadata: %+v", models[1])
	}
}

// The chat pickers (frontend isChatCapableModel, provider_models) drop exactly
// the rows this decoder marks, so a false mark hides a chat model.
func TestDecodeOpenAIMarksOnlyNonChatFamilies(t *testing.T) {
	chat := []string{"gpt-6-luna", "gpt-6-astra", "gpt-5.5", "gpt-4o", "gpt-4o-mini", "o4-mini", "chatgpt-4o-latest",
		"gpt-4o-search-preview", "codex-mini-latest", "gpt-3.5-turbo", "ft:gpt-4o-mini-2024-07-18:acme:audio-helper:abc123"}
	notChat := map[string]string{"text-embedding-3-large": "embedding", "tts-1-hd": "speech", "gpt-4o-mini-tts": "speech",
		"whisper-1": "transcription", "gpt-4o-transcribe": "transcription", "dall-e-3": "image", "gpt-image-1": "image",
		"sora-2-pro": "video", "omni-moderation-latest": "moderation", "gpt-realtime": "realtime",
		"gpt-4o-realtime-preview-2024-12-17": "realtime", "gpt-4o-audio-preview": "audio", "babbage-002": "completions",
		"gpt-3.5-turbo-instruct": "completions", "computer-use-preview": "computer_use", "ft:davinci-002:acme::x1": "completions"}
	body := `{"data":[`
	for i, id := range chat {
		if i > 0 {
			body += ","
		}
		body += `{"id":"` + id + `"}`
	}
	for id := range notChat {
		body += `,{"id":"` + id + `"}`
	}
	models, err := decodeOpenAI([]byte(body + `]}`))
	if err != nil || len(models) != len(chat)+len(notChat) {
		t.Fatalf("decode: %v %d", err, len(models))
	}
	for _, model := range models {
		if purpose, listed := notChat[model.ID]; listed {
			if model.UnavailableReason != "openai: chat_unsupported_"+purpose || !model.ChatUnsupported() {
				t.Errorf("%s: reason %q, want purpose %s", model.ID, model.UnavailableReason, purpose)
			}
		} else if model.UnavailableReason != "" || model.ChatUnsupported() {
			t.Errorf("chat model %s marked %q", model.ID, model.UnavailableReason)
		}
	}
}
