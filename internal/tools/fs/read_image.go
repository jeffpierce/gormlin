package fs

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objects"
	it "github.com/jeffpierce/gormlin/internal/tools"
)

// An image file read with fs read is returned as an image, the same way
// harness_screenshot and computer_use return theirs: the bytes go to the
// object store and the result carries an image block the provider adapter
// attaches for the model to look at. A format or size a provider does not
// take is converted first (read_image_convert.go). A model that cannot take
// images gets the block's text form from the adapter, never a silent drop.

type imageObjectsKey struct{}

// WithImageObjects gives fs read the object store image reads are saved in.
// Without one, fs read refuses an image as before.
func WithImageObjects(ctx context.Context, store *objects.Store) context.Context {
	if store == nil {
		return ctx
	}
	return context.WithValue(ctx, imageObjectsKey{}, store)
}

func imageObjectsFrom(ctx context.Context) *objects.Store {
	store, _ := ctx.Value(imageObjectsKey{}).(*objects.Store)
	return store
}

// maxImageReadBytes is the largest single image providers accept as input.
const maxImageReadBytes = 5 << 20

// maxImageFileBytes bounds an image file read before it is scaled down.
const maxImageFileBytes = 64 << 20

// readLimit is the largest file fs read opens: images (by extension) may be
// bigger than text, since they are scaled down after reading.
func readLimit(path string) int64 {
	if info, ok := binaryExtensions[strings.ToLower(filepath.Ext(path))]; ok && strings.Contains(info.kind, "image") {
		return maxImageFileBytes
	}
	return maxReadBytes
}

// isImageFile: an image kind, or an ISO media container branded AVIF or HEIC.
func isImageFile(kind string, data []byte) bool {
	if strings.Contains(kind, "image") {
		return true
	}
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	switch string(data[8:12]) {
	case "avif", "avis", "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
		return true
	}
	return false
}

// readImage returns the image result, or ok=false when this read is not an
// image this path serves (the caller then refuses it as binary).
func readImage(ctx context.Context, rawPath, kind string, data []byte, fileHash string) (it.ToolResult, bool, error) {
	store := imageObjectsFrom(ctx)
	op := string(it.ExecutionContextFrom(ctx).OperationID)
	if store == nil || !isImageFile(kind, data) {
		return it.ToolResult{}, false, nil
	}
	prepared, err := prepareImage(data)
	if err != nil {
		slog.Default().InfoContext(ctx, "fs read refused image", "module", fsModule, "operation_id", op, "decision", "refused_image",
			"cause", err, "detected_type", kind, "size_bytes", len(data), "receipt", true)
		return it.ToolResult{}, true, newToolError(CodeBinary, "This "+kind+" could not be opened as an image", err)
	}
	ref, err := store.Put(ctx, prepared.data, prepared.mediaType)
	if err != nil {
		slog.Default().WarnContext(ctx, "fs read image not saved", "module", fsModule, "operation_id", op, "decision", "refused_image",
			"cause", err, "media_type", prepared.mediaType, "size_bytes", len(prepared.data), "effect", "the image is not shown to the model")
		return it.ToolResult{}, true, newToolError(CodeBinary, "The image could not be saved for viewing", err)
	}
	uri := store.URI(ref)
	image := it.ImageResult(prepared.data, prepared.mediaType)
	image.Blocks[0].URI, image.Blocks[0].Data = uri, nil
	fields := map[string]any{"path": rawPath, "media_type": prepared.mediaType, "size_bytes": len(prepared.data),
		"width": prepared.width, "height": prepared.height, "hash": fileHash, "uri": uri, "untrusted_pixels": true}
	if prepared.converted {
		fields["converted_from"] = map[string]any{"format": prepared.sourceFormat, "size_bytes": len(data),
			"width": prepared.sourceW, "height": prepared.sourceH}
	}
	meta, err := jsonResult(fields)
	if err != nil {
		return it.ToolResult{}, true, err
	}
	meta.Blocks = append(image.Blocks, meta.Blocks...)
	slog.Default().InfoContext(ctx, "fs read returned image", "module", fsModule, "operation_id", op, "decision", "image",
		"media_type", prepared.mediaType, "size_bytes", len(prepared.data), "source_format", prepared.sourceFormat,
		"source_bytes", len(data), "converted", prepared.converted, "conversion_cause", prepared.conversionCause,
		"width", prepared.width, "height", prepared.height, "uri", uri, "receipt", true)
	return meta, true, nil
}
