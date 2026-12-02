package gemini

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// chatProfile contains request-shaping facts and advisory notes for a listed
// model. Google's models list says which methods a model serves; family names
// do not decide whether a generateContent model is selectable. Checked against the live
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
	// unavailable is retained for source compatibility with old callers; new
	// inventory classifications are advisory notes, never picker exclusions.
	unavailable string
	// note is an advisory operation/capability note for a listed model.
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
		profile.note = "Speech-output model family; chat support is unverified until the provider accepts a chat request."
	case strings.HasPrefix(id, "lyria"):
		profile.note = "Music-generation model family; chat support is unverified until the provider accepts a chat request."
	case strings.Contains(id, "native-audio") || strings.Contains(id, "-live") || strings.HasPrefix(id, "live-"):
		profile.note = "Live-audio model family; chat support is unverified until the provider accepts a chat request."
	case strings.HasPrefix(id, "imagen"):
		profile.note = "Image-generation model family; chat support is unverified until the provider accepts a chat request."
	case imageOutputModel(id):
		profile.systemInstruction, profile.functionCalling, profile.note = false, false, imageModelNote
	case strings.Contains(id, "omni") || strings.HasPrefix(id, "antigravity") || strings.HasPrefix(id, "deep-research"):
		profile.note = "This model family may require Google's Interactions API; chat support is unverified until the provider accepts a request."
	case strings.Contains(id, "computer-use"):
		profile.note = "Computer-use model family; chat support is unverified until the provider accepts a chat request."
	case strings.Contains(id, "embedding") || strings.HasPrefix(id, "aqa"):
		profile.note = "Model name suggests a specialized operation; chat support is unverified until the provider accepts a request."
	case strings.Contains(id, "transcribe"):
		profile.note = "Transcription model family; chat support is unverified until the provider accepts a chat request."
	case strings.HasPrefix(id, "gemma-3") || strings.HasPrefix(id, "gemma-2"):
		profile.systemInstruction, profile.functionCalling, profile.note = false, false, limitedNote
	}
	return profile
}

// capabilitiesFor publishes the facts the composer and request capture read:
// effort levels for a model Google lists as thinking, and input modalities
// from inventory when present, with a conservative fallback for specialist models.
func capabilitiesFor(model modelWire) *seam.ModelCapabilities {
	id := strings.TrimPrefix(strings.ToLower(model.Name), "models/")
	out := &seam.ModelCapabilities{}
	if model.Thinking != nil && *model.Thinking {
		out.Effort = thinkingControlFor(id).effortCapability()
	}
	reported := model.InputModalities
	if len(reported) == 0 {
		reported = model.SupportedInputModalities
	}
	for _, modality := range reported {
		kind := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(modality)), "modality_")
		if kind != "" {
			out.InputModalities = append(out.InputModalities, kind)
		}
	}
	if len(out.InputModalities) == 0 {
		switch {
		case strings.Contains(id, "-tts"):
			out.InputModalities = []string{"text"} // the Gemini TTS API accepts text, not images
		case strings.Contains(id, "transcribe") || strings.Contains(id, "audio-only") || strings.Contains(id, "native-audio"):
			out.InputModalities = []string{"audio"}
		case strings.HasPrefix(id, "gemini-") || strings.HasPrefix(id, "gemma-4"):
			out.InputModalities = []string{"text", "image"}
		}
	}
	if out.Effort == nil && len(out.InputModalities) == 0 {
		return nil
	}
	return out
}
