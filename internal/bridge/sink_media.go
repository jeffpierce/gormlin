package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// generatedDeltaImages carries model-produced images (or their named
// failures) on the flat page delta, beside its text: the stored object
// reference, its type and size, and provenance. Never bytes.
func generatedDeltaImages(content *seam.Content) []seam.PageDeltaImage {
	if content == nil {
		return nil
	}
	var out []seam.PageDeltaImage
	for _, block := range content.Blocks {
		if block.Type != seam.ContentBlockImage || block.Generated == nil {
			continue
		}
		out = append(out, seam.PageDeltaImage{Type: "image", URI: block.URI, MediaType: block.MediaType,
			Size: block.Size, Filename: block.Filename, ProviderItemID: block.ProviderItemID,
			Generated: block.Generated})
	}
	return out
}
