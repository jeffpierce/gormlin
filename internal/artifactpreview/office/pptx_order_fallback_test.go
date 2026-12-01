package office

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func rewriteDeckZip(t *testing.T, data []byte, edit func(map[string][]byte)) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = b
	}
	edit(files)
	return makeZip(t, files)
}

// A sldIdLst that resolves to no slide part at all is a damaged list, not a
// request for an empty deck: the slide parts render in filename order.
func TestPPTXSlideOrderFallsBackToFilenamesWhenSldIdLstResolvesNothing(t *testing.T) {
	slides := map[int]string{1: titleSlide("One", "", ""), 2: titleSlide("Two", "", "")}
	variants := map[string]struct {
		ids  string
		edit func(map[string][]byte)
	}{
		"no entry resolves": {ids: `<p:sldId id="256" r:id="rId98"/><p:sldId id="257" r:id="rId99"/>`},
		"rels missing":      {ids: `<p:sldId id="256" r:id="rId12"/>`, edit: func(f map[string][]byte) { delete(f, "ppt/_rels/presentation.xml.rels") }},
		"rels broken xml": {ids: `<p:sldId id="256" r:id="rId12"/>`, edit: func(f map[string][]byte) {
			f["ppt/_rels/presentation.xml.rels"] = []byte("<Relationships><Relationship")
		}},
		"empty sldId": {ids: `<p:sldId/>`},
	}
	for name, v := range variants {
		t.Run(name, func(t *testing.T) {
			data := testDeck{slides: slides, sldIds: v.ids}.zip(t)
			if v.edit != nil {
				data = rewriteDeckZip(t, data, v.edit)
			}
			got, err := RenderPresentation(context.Background(), "pptx", bytes.NewReader(data))
			if err != nil {
				t.Fatalf("unresolvable sldIdLst must fall back to filename order, got %v", err)
			}
			if len(got.Slides) != 2 || !strings.Contains(got.Slides[0], "One") || !strings.Contains(got.Slides[1], "Two") {
				t.Fatalf("fallback rendered %d slides, want One then Two", len(got.Slides))
			}
		})
	}
}
