package computeruse

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

var errScreenshotStoreUnavailable = errors.New("computer-use screenshot object store is unavailable")

func screenshotBlock(ctx context.Context, store *objects.Store, callID string, png []byte) (tools.Block, error) {
	if store == nil {
		return tools.Block{}, errScreenshotStoreUnavailable
	}
	ref, err := store.Put(ctx, png, "image/png")
	if err != nil {
		return tools.Block{}, err
	}
	result := tools.ImageResult(png, "image/png")
	block := result.Blocks[0]
	block.URI = store.URI(ref)
	block.Filename = callID + ".png"
	block.Data = nil
	return block, nil
}
