package artifactsvc

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/office"
)

func TestInlineImagesBoundsEveryImageAndTheTotal(t *testing.T) {
	big := make([]byte, inlineImageMax+1)
	doc := office.Document{
		HTML: `<p><img src="gormlin-image:0"><img src="gormlin-image:1"><img src="gormlin-image:2"><img src="gormlin-image:3"><img src="gormlin-image:9"></p>`,
		Images: []office.Image{
			{MediaType: "image/png", Bytes: []byte("small")},
			{MediaType: "image/png", Bytes: big},
			{MediaType: "image/x-emf", Bytes: []byte("emf")},
			{MediaType: "image/jpeg", Bytes: make([]byte, 600)},
		},
	}
	html, notes := inlineImages(doc, 1000)
	if !strings.Contains(html, `src="data:image/png;base64,c21hbGw="`) {
		t.Fatalf("small image not inlined: %s", html)
	}
	if strings.Contains(html, "gormlin-image:") {
		t.Fatalf("a reference was left dangling: %s", html)
	}
	if strings.Count(html, blankImage) != 3 {
		t.Fatalf("oversize, unsupported and missing images become blanks (and the budget one fits): %s", html)
	}
	if len(notes) != 3 {
		t.Fatalf("each omitted image needs a note: %v", notes)
	}
	for _, want := range []string{"Image 2", "Image 3", "Image 10"} {
		if !strings.Contains(strings.Join(notes, "\n"), want) {
			t.Errorf("no note for %s: %v", want, notes)
		}
	}
	// The budget is cumulative: a second 600-byte image no longer fits in 1000.
	doc.HTML = `<img src="gormlin-image:3"><img src="gormlin-image:3">`
	html, notes = inlineImages(doc, 1000)
	if strings.Count(html, "data:image/jpeg") != 1 || len(notes) != 1 || !strings.Contains(notes[0], "budget") {
		t.Fatalf("budget: %s %v", html, notes)
	}
}
