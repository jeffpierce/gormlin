package office

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratedPPTXThreeSlides(t *testing.T) {
	files := map[string][]byte{
		"ppt/presentation.xml":              []byte(`<p:presentation xmlns:p="urn:p"><p:sldSz cx="9144000" cy="5143500"/></p:presentation>`),
		"ppt/slides/slide1.xml":             []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:spTree><p:sp><p:spPr><a:xfrm><a:off x="400000" y="300000"/><a:ext cx="5000000" cy="900000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>Quarterly Review</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:sld>`),
		"ppt/slides/slide1.xml.rels":        []byte(`<Relationships><Relationship Id="layout" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideLayout" Target="../slideLayouts/slideLayout1.xml"/></Relationships>`),
		"ppt/slideLayouts/slideLayout1.xml": []byte(`<p:sldLayout xmlns:p="urn:p" xmlns:a="urn:a"><p:spTree><p:sp><p:spPr><a:xfrm><a:off x="400000" y="300000"/><a:ext cx="5000000" cy="900000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>Title placeholder</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:sldLayout>`),
		"ppt/slides/slide2.xml":             []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:spTree><p:sp><p:spPr><a:xfrm><a:off x="200000" y="200000"/><a:ext cx="5000000" cy="2000000"/></a:xfrm></p:spPr><p:txBody><a:p><a:pPr><a:buChar char="•"/></a:pPr><a:r><a:t>First bullet</a:t></a:r></a:p><a:p><a:r><a:t>Second bullet</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:sld>`),
		"ppt/slides/slide3.xml":             []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a" xmlns:r="urn:r"><p:spTree><p:sp><p:spPr><a:prstGeom prst="ellipse"/><a:solidFill><a:srgbClr val="00AAFF"/></a:solidFill><a:xfrm><a:off x="200000" y="200000"/><a:ext cx="1000000" cy="1000000"/></a:xfrm></p:spPr></p:sp><p:pic><p:blipFill><a:blip r:embed="pic1"/></p:blipFill></p:pic></p:spTree></p:sld>`),
		"ppt/slides/_rels/slide3.xml.rels":  []byte(`<Relationships><Relationship Id="pic1" Target="../media/pixel.png"/></Relationships>`),
		"ppt/media/pixel.png":               []byte("fixture image"),
	}
	var buf bytes.Buffer
	w := newTestZip(t, files)
	buf.Write(w)
	got, err := RenderPresentation(context.Background(), "pptx", bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Slides) != 3 {
		t.Fatalf("slides=%d", len(got.Slides))
	}
	for _, want := range []string{"Quarterly Review", "Title placeholder", "• First bullet", "Second bullet", "ellipse", "data:image/png;base64"} {
		joined := strings.Join(got.Slides, "")
		if !strings.Contains(joined, want) {
			t.Fatalf("PPTX missing %q: %s", want, joined)
		}
	}
	for i, s := range got.Slides {
		saveSlide(t, "pptx", i, s)
	}
}

func TestGeneratedODPOneSlide(t *testing.T) {
	data := newTestZip(t, map[string][]byte{"content.xml": []byte(`<office:document-content xmlns:office="urn:o" xmlns:draw="urn:d" xmlns:text="urn:t"><office:body><office:presentation><draw:page><draw:frame svg:x="2cm" svg:y="3cm" svg:width="10cm" svg:height="2cm" xmlns:svg="urn:svg"><draw:text-box><text:p>Budget Overview</text:p></draw:text-box></draw:frame><draw:ellipse svg:x="3cm" svg:y="4cm" svg:width="2cm" svg:height="2cm" xmlns:svg="urn:svg"/></draw:page></office:presentation></office:body></office:document-content>`)})
	got, err := RenderPresentation(context.Background(), "odp", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Slides) != 1 || !strings.Contains(got.Slides[0], "Budget Overview") {
		t.Fatalf("ODP output: %#v", got)
	}
	saveSlide(t, "odp", 0, got.Slides[0])
}

func newTestZip(t *testing.T, files map[string][]byte) []byte { t.Helper(); return makeZip(t, files) }
func saveSlide(t *testing.T, format string, index int, svg string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), format+"-"+itoa(index+1)+".svg")
	if err := os.WriteFile(p, []byte(svg), 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("saved %s slide preview: %s (%d bytes)", format, p, len(svg))
}
