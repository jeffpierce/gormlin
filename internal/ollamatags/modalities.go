package ollamatags

// InputModalities turns Ollama's reported capabilities (/api/tags or
// /api/show) into the input modalities chat image gating reads
// (seam.ModelCapabilities.InputModalities). A reported list is a positive
// fact: with "vision" the model takes images, without it the model takes text
// only. An unreported list (an older daemon, a failed show) stays unknown
// (nil), which the adapter and the composer treat as "the provider decides".
func InputModalities(capabilities []string) []string {
	if capabilities == nil {
		return nil
	}
	for _, capability := range capabilities {
		if capability == "vision" {
			return []string{"text", "image"}
		}
	}
	return []string{"text"}
}
