package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// generatedDeltaImages carries model-produced images (or their named
// failures) on the flat page delta, beside its text: the stored object
// reference, its type and size, and provenance. Never bytes.
func generatedDeltaImages(content *seam.Content) []map[string]any {
	if content == nil {
		return nil
	}
	var out []map[string]any
	for _, block := range content.Blocks {
		if block.Type != seam.ContentBlockImage || block.Generated == nil {
			continue
		}
		out = append(out, map[string]any{"type": "image", "uri": block.URI, "media_type": block.MediaType,
			"size": block.Size, "filename": block.Filename, "provider_item_id": block.ProviderItemID,
			"generated": block.Generated})
	}
	return out
}
