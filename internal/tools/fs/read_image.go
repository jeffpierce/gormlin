package fs

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/objects"
	it "github.com/jeffpierce/gormlin/internal/tools"
)

// An image file read with fs read is returned as an image, the same way
// harness_screenshot and computer_use return theirs: the bytes go to the
// object store and the result carries an image block the provider adapter
// attaches for the model to look at. A model that cannot take images gets the
// block's text form from the adapter, never a silent drop.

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

// The image types every image-capable provider route takes as input.
var readableImageTypes = map[string]string{
	"PNG image": "image/png", "JPEG image": "image/jpeg", "GIF image": "image/gif", "WebP image": "image/webp",
}

// maxImageReadBytes is the largest single image providers accept as input.
const maxImageReadBytes = 5 << 20

// readImage returns the image result, or ok=false when this read is not an
// image this path serves (the caller then refuses it as binary).
func readImage(ctx context.Context, rawPath, kind string, data []byte, fileHash string) (it.ToolResult, bool, error) {
	mediaType, supported := readableImageTypes[kind]
	store := imageObjectsFrom(ctx)
	op := string(it.ExecutionContextFrom(ctx).OperationID)
	if !supported || store == nil {
		return it.ToolResult{}, false, nil
	}
	if len(data) > maxImageReadBytes {
		slog.Default().InfoContext(ctx, "fs read refused image", "module", fsModule, "operation_id", op, "decision", "refused_image",
			"cause", "image_too_large", "media_type", mediaType, "size_bytes", len(data), "limit_bytes", maxImageReadBytes, "receipt", true)
		return it.ToolResult{}, true, newToolError(CodeBinary, fmt.Sprintf("This %s is %.1f MB; an image read is limited to 5 MB. Scale it down with exec (for example ImageMagick or ffmpeg) and read the smaller copy.", kind, float64(len(data))/(1<<20)), nil)
	}
	ref, err := store.Put(ctx, data, mediaType)
	if err != nil {
		slog.Default().WarnContext(ctx, "fs read image not saved", "module", fsModule, "operation_id", op, "decision", "refused_image",
			"cause", err, "media_type", mediaType, "size_bytes", len(data), "effect", "the image is not shown to the model")
		return it.ToolResult{}, true, newToolError(CodeBinary, "The image could not be saved for viewing", err)
	}
	uri := store.URI(ref)
	image := it.ImageResult(data, mediaType)
	image.Blocks[0].URI, image.Blocks[0].Data = uri, nil
	meta, err := jsonResult(map[string]any{"path": rawPath, "media_type": mediaType, "size_bytes": len(data),
		"hash": fileHash, "uri": uri, "untrusted_pixels": true})
	if err != nil {
		return it.ToolResult{}, true, err
	}
	meta.Blocks = append(image.Blocks, meta.Blocks...)
	slog.Default().InfoContext(ctx, "fs read returned image", "module", fsModule, "operation_id", op, "decision", "image",
		"media_type", mediaType, "size_bytes", len(data), "uri", uri, "receipt", true)
	return meta, true, nil
}
