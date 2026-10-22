package codex

import "github.com/jeffpierce/gormlin/internal/seam"

// Codex owns its tools and their instructions, including its own image
// generation; the host adds no image-output claim for this route. Images a
// Codex turn generates reach the transcript through stream_images.go.
func nativeOutputMedia() seam.OutputMediaCapability {
	return seam.OutputMediaCapability{Images: seam.OutputImagesNative, Reason: "codex_native_tools"}
}

func (*Adapter) OutputMediaFor(seam.DispatchRequest) seam.OutputMediaCapability {
	return nativeOutputMedia()
}

func (*ManagedAdapter) OutputMediaFor(seam.DispatchRequest) seam.OutputMediaCapability {
	return nativeOutputMedia()
}

func (*FactoryAdapter) OutputMediaFor(seam.DispatchRequest) seam.OutputMediaCapability {
	return nativeOutputMedia()
}
