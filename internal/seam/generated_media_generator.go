package seam

// GeneratorCodexNativeUnreported is the stable GeneratedMedia.Generator value
// for an image drawn by Codex's built-in image_generation tool. Codex chooses
// that tool's image model upstream: the caller cannot select it and the
// imageGeneration item does not report it, so no model name is recorded and
// none may be implied. GeneratedMedia.Model stays the chat model that called
// the tool; it is not the image model.
const GeneratorCodexNativeUnreported = "codex_native_image_tool:model_not_reported"

// GeneratorCodexNativeUnreportedLabel is the plain text shown for it.
const GeneratorCodexNativeUnreportedLabel = "Codex's built-in image tool (image model not reported)"

// GeneratorDisplay is the label a person or model reads for a Generator value:
// the plain label for a known marker, else the value itself (an image model id).
func GeneratorDisplay(generator string) string {
	if generator == GeneratorCodexNativeUnreported {
		return GeneratorCodexNativeUnreportedLabel
	}
	return generator
}
