package computeruse

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

func fitScreenshot(source []byte) ([]byte, screenshotCoordinates, error) {
	config, err := png.DecodeConfig(bytes.NewReader(source))
	if err != nil || config.Width < 1 || config.Height < 1 {
		return nil, screenshotCoordinates{}, errInvalidScreenshot
	}
	width, height := config.Width, config.Height
	if width > maxScreenshotSide || height > maxScreenshotSide {
		scale := math.Min(float64(maxScreenshotSide)/float64(width), float64(maxScreenshotSide)/float64(height))
		width = max(1, int(math.Round(float64(width)*scale)))
		height = max(1, int(math.Round(float64(height)*scale)))
		decoded, decodeErr := png.Decode(bytes.NewReader(source))
		if decodeErr != nil {
			return nil, screenshotCoordinates{}, errInvalidScreenshot
		}
		var output bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		if err = encoder.Encode(&output, resizeBilinear(decoded, width, height)); err != nil {
			return nil, screenshotCoordinates{}, errInvalidScreenshot
		}
		source = output.Bytes()
	}
	coordinates := screenshotCoordinates{
		CoordinateSpace: "window-local", Origin: "window top-left", Units: screenshotUnits(),
		ImageWidth: width, ImageHeight: height, SourceWidth: config.Width, SourceHeight: config.Height,
		ImageToActionScale: screenshotScale{X: float64(config.Width) / float64(width), Y: float64(config.Height) / float64(height)},
		Mapping:            "action x/to_x = round(image x * image_to_action_scale.x); action y/to_y = round(image y * image_to_action_scale.y)",
	}
	return source, coordinates, nil
}

func resizeBilinear(source image.Image, width, height int) *image.RGBA {
	bounds := source.Bounds()
	sourceWidth, sourceHeight := bounds.Dx(), bounds.Dy()
	result := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		sy := (float64(y)+0.5)*float64(sourceHeight)/float64(height) - 0.5
		y0, fy := samplePair(sy, sourceHeight)
		for x := 0; x < width; x++ {
			sx := (float64(x)+0.5)*float64(sourceWidth)/float64(width) - 0.5
			x0, fx := samplePair(sx, sourceWidth)
			c00 := sourceAt(source, bounds.Min, x0, y0)
			c10 := sourceAt(source, bounds.Min, min(x0+1, sourceWidth-1), y0)
			c01 := sourceAt(source, bounds.Min, x0, min(y0+1, sourceHeight-1))
			c11 := sourceAt(source, bounds.Min, min(x0+1, sourceWidth-1), min(y0+1, sourceHeight-1))
			result.SetRGBA(x, y, color.RGBA{
				R: blend(c00.R, c10.R, c01.R, c11.R, fx, fy),
				G: blend(c00.G, c10.G, c01.G, c11.G, fx, fy),
				B: blend(c00.B, c10.B, c01.B, c11.B, fx, fy),
				A: blend(c00.A, c10.A, c01.A, c11.A, fx, fy),
			})
		}
	}
	return result
}

func sourceAt(source image.Image, origin image.Point, x, y int) color.RGBA {
	r, g, b, a := source.At(origin.X+x, origin.Y+y).RGBA()
	return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
}

func samplePair(position float64, size int) (int, float64) {
	base := int(math.Floor(position))
	fraction := position - float64(base)
	if base < 0 {
		return 0, 0
	}
	if base >= size-1 {
		return size - 1, 0
	}
	return base, fraction
}

func blend(a, b, c, d uint8, fx, fy float64) uint8 {
	top := float64(a)*(1-fx) + float64(b)*fx
	bottom := float64(c)*(1-fx) + float64(d)*fx
	return uint8(math.Round(top*(1-fy) + bottom*fy))
}
