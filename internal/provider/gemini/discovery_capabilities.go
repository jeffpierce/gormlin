package gemini

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// chatProfile is what Gormlin can drive on a listed model. Google's models
// list says only which methods a model serves, so the model family decides
// whether a generateContent model is a chat model at all, and whether it takes
// a system instruction and function declarations. Checked against the live
// API on 2026-10-21: omni, antigravity and deep-research models answer
// generateContent with "This model only supports Interactions API"; lyria
// makes music; *-transcribe refuses systemInstruction ("Developer
// instruction is not enabled"), tools ("Function calling is not enabled") and
// images, and answered a folded-instruction chat turn with empty text; gemma-4
// takes instructions, tools and images. Gemma 2/3 are documented to refuse
// system instructions and function calling, so they run as limited chat.
type chatProfile struct {
	systemInstruction bool
	functionCalling   bool
	// unavailable is the closed "gemini: ..." code for a model that cannot
	// hold a Gormlin chat; the picker leaves it out and Admin shows why.
	unavailable string
	// note is the human sentence shown with a usable but limited model.
	note string
}

const limitedNote = "Chat only on the Gemini API: this model takes no tools, and Gormlin sends its instructions as the first message."

// imageModelNote is shown with a Gemini image-output model. It chats and
// answers with images, which Gormlin stores and shows (decode_media.go); it is
// not offered Gormlin's tools, so it runs as limited chat.
const imageModelNote = "Makes images: replies can include generated images, shown in the chat. This model takes no tools, and Gormlin sends its instructions as the first message."

// imageOutputModel names the Gemini models that answer generateContent with
// images. Imagen is not one: it serves predict, not chat.
func imageOutputModel(model string) bool {
	id := strings.TrimPrefix(strings.ToLower(model), "models/")
	return !strings.HasPrefix(id, "imagen") && (strings.Contains(id, "-image") || strings.Contains(id, "nano-banana"))
}

func chatProfileFor(model string) chatProfile {
	id := strings.TrimPrefix(strings.ToLower(model), "models/")
	profile := chatProfile{systemInstruction: true, functionCalling: true}
	switch {
	case strings.Contains(id, "-tts"):
		profile.unavailable = "gemini: speech_output_model"
	case strings.HasPrefix(id, "lyria"):
		profile.unavailable = "gemini: music_output_model"
	case strings.Contains(id, "native-audio") || strings.Contains(id, "-live") || strings.HasPrefix(id, "live-"):
		profile.unavailable = "gemini: live_audio_model"
	case strings.HasPrefix(id, "imagen"):
		profile.unavailable = "gemini: image_output_model"
	case imageOutputModel(id):
		profile.systemInstruction, profile.functionCalling, profile.note = false, false, imageModelNote
	case strings.Contains(id, "omni") || strings.HasPrefix(id, "antigravity") || strings.HasPrefix(id, "deep-research"):
		profile.unavailable = "gemini: interactions_api_only"
	case strings.Contains(id, "computer-use"):
		profile.unavailable = "gemini: computer_use_model"
	case strings.Contains(id, "embedding") || strings.HasPrefix(id, "aqa"):
		profile.unavailable = "gemini: not_chat_model"
	case strings.Contains(id, "transcribe"):
		profile.unavailable = "gemini: transcription_model"
	case strings.HasPrefix(id, "gemma-3") || strings.HasPrefix(id, "gemma-2"):
		profile.systemInstruction, profile.functionCalling, profile.note = false, false, limitedNote
	}
	return profile
}

// capabilitiesFor publishes the facts the composer and request capture read:
// effort levels for a model Google lists as thinking, and image input for the
// multimodal Gemini and Gemma chat families.
func capabilitiesFor(model modelWire) *seam.ModelCapabilities {
	id := strings.TrimPrefix(strings.ToLower(model.Name), "models/")
	out := &seam.ModelCapabilities{}
	if model.Thinking != nil && *model.Thinking {
		out.Effort = thinkingControlFor(id).effortCapability()
	}
	if strings.HasPrefix(id, "gemini-") || strings.HasPrefix(id, "gemma-4") {
		out.InputModalities = []string{"text", "image"}
	}
	if out.Effort == nil && len(out.InputModalities) == 0 {
		return nil
	}
	return out
}
