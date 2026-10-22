package computeruse

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const maxScreenshotSide = 1568

var errScreenshotStoreUnavailable = errors.New("computer-use screenshot object store is unavailable")
var errInvalidScreenshot = errors.New("computer-use screenshot PNG is invalid")

type screenshotScale struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type screenshotCoordinates struct {
	CoordinateSpace    string          `json:"coordinate_space"`
	Origin             string          `json:"origin"`
	Units              string          `json:"units"`
	ImageWidth         int             `json:"image_width"`
	ImageHeight        int             `json:"image_height"`
	SourceWidth        int             `json:"source_width"`
	SourceHeight       int             `json:"source_height"`
	ImageToActionScale screenshotScale `json:"image_to_action_scale"`
	Mapping            string          `json:"mapping"`
}

func screenshotBlock(ctx context.Context, store *objects.Store, filename string, png []byte) (tools.Block, error) {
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
	block.Filename = filename + ".png"
	block.Data = nil
	return block, nil
}

func screenshotUnits() string {
	return "window-local native input coordinates"
}
