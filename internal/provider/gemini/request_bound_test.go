package gemini

import (
	"encoding/base64"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
)

// The shared hydrator's whole-dispatch attachment cap, once base64-encoded,
// must fit this route's request bound with room for text, and the bound must
// stay under Google's documented 100 MB request limit. Otherwise history media
// is refused here before the hydrator's own cap is reached.
func TestRequestBoundCoversHydratorCap(t *testing.T) {
	encoded := base64.StdEncoding.EncodedLen(int(objects.MaxSize))
	if headroom := maxRequestBytes - encoded; headroom < 16<<20 {
		t.Fatalf("request bound %d leaves %d bytes beside the hydrator cap's %d encoded bytes; want at least 16 MiB", maxRequestBytes, headroom, encoded)
	}
	if maxRequestBytes >= geminiInlineLimit {
		t.Fatalf("request bound %d is not under Google's %d byte request limit", maxRequestBytes, geminiInlineLimit)
	}
}
