package office

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestGeneratedPPTXThreeSlides(t *testing.T) {
	files := map[string][]byte{
		"ppt/presentation.xml":              []byte(`<p:presentation xmlns:p="urn:p"><p:sldSz cx="9144000" cy="5143500"/></p:presentation>`),
		"ppt/slides/slide1.xml":             []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:cNvPr id="2" name="Title"/><p:cNvSpPr/><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:spPr/><p:txBody><a:p><a:r><a:t>Quarterly Review</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`),
		"ppt/slides/_rels/slide1.xml.rels":  []byte(`<Relationships><Relationship Id="layout" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideLayout" Target="../slideLayouts/slideLayout1.xml"/></Relationships>`),
		"ppt/slideLayouts/slideLayout1.xml": []byte(`<p:sldLayout xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:cNvPr id="2" name="Title"/><p:cNvSpPr/><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="400000" y="300000"/><a:ext cx="5000000" cy="900000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>Click to add title</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sldLayout>`),
		"ppt/slides/slide2.xml":             []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:bg><p:bgPr><a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FFFFFF"/></a:gs><a:gs pos="100000"><a:srgbClr val="336699"/></a:gs></a:gsLst></a:gradFill></p:bgPr></p:bg><p:spTree><p:sp><p:spPr><a:xfrm><a:off x="200000" y="200000"/><a:ext cx="5000000" cy="2000000"/></a:xfrm></p:spPr><p:txBody><a:p><a:pPr><a:buChar char="•"/></a:pPr><a:r><a:rPr><a:solidFill><a:schemeClr val="accent1"><a:lumMod val="50000"/><a:lumOff val="20000"/></a:schemeClr></a:solidFill></a:rPr><a:t>First bullet</a:t></a:r></a:p><a:p><a:pPr><a:buChar char="•"/></a:pPr><a:r><a:t>Second bullet</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`),
		"ppt/slides/slide3.xml":             []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a" xmlns:r="urn:r"><p:cSld><p:bg><p:bgPr><a:blipFill><a:blip r:embed="bg1"/></a:blipFill></p:bgPr></p:bg><p:spTree><p:sp><p:spPr><a:prstGeom prst="ellipse"/><a:solidFill><a:srgbClr val="00AAFF"/></a:solidFill><a:xfrm><a:off x="200000" y="200000"/><a:ext cx="1000000" cy="1000000"/></a:xfrm></p:spPr></p:sp><p:grpSp><p:grpSpPr><a:xfrm><a:off x="3000000" y="1000000"/><a:ext cx="2000000" cy="1000000"/><a:chOff x="0" y="0"/><a:chExt cx="1000000" cy="500000"/></a:xfrm></p:grpSpPr><p:sp><p:spPr><a:xfrm><a:off x="100000" y="100000"/><a:ext cx="1500000" cy="200000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>Grouped label</a:t></a:r></a:p></p:txBody></p:sp></p:grpSp><p:pic><p:spPr><a:xfrm><a:off x="2000000" y="3000000"/><a:ext cx="1200000" cy="700000"/></a:xfrm></p:spPr><p:blipFill><a:blip r:embed="pic1"/></p:blipFill></p:pic><p:graphicFrame><p:xfrm><a:off x="4000000" y="1000000"/><a:ext cx="800000" cy="600000"/></p:xfrm><a:graphic><a:graphicData uri="chart"/></a:graphic></p:graphicFrame><p:graphicFrame><p:xfrm><a:off x="4000000" y="2000000"/><a:ext cx="800000" cy="600000"/></p:xfrm><a:graphic><a:graphicData uri="diagram"/></a:graphic></p:graphicFrame><p:graphicFrame><p:xfrm><a:off x="4000000" y="3000000"/><a:ext cx="800000" cy="600000"/></p:xfrm><a:graphic><a:graphicData uri="video"/></a:graphic></p:graphicFrame><p:graphicFrame><p:xfrm><a:off x="4000000" y="4000000"/><a:ext cx="800000" cy="600000"/></p:xfrm><a:graphic><a:graphicData uri="model3d"/></a:graphic></p:graphicFrame></p:spTree></p:cSld></p:sld>`),
		"ppt/slides/_rels/slide3.xml.rels":  []byte(`<Relationships><Relationship Id="pic1" Target="../media/pixel.png"/><Relationship Id="bg1" Target="../media/pixel.png"/></Relationships>`),
		"ppt/media/pixel.png":               mustFixturePNG(t),
		"ppt/theme/theme1.xml":              []byte(`<a:theme xmlns:a="urn:a"><a:themeElements><a:clrScheme><a:accent1><a:srgbClr val="6699CC"/></a:accent1></a:clrScheme></a:themeElements></a:theme>`),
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
	for _, want := range []string{"Quarterly Review", "First bullet", "Second bullet", "• </tspan>", "ellipse", "Grouped", "label", "Chart", "SmartArt", "Video", "3D model", "<g transform=", "viewBox=\"0 0 960 540\"", "preserveAspectRatio=\"none\"", "x=\"209.97\" y=\"314.96\" width=\"125.98\" height=\"73.49\"", "data:image/png;base64", "linearGradient", "336699"} {
		joined := strings.Join(got.Slides, "")
		if !strings.Contains(joined, want) {
			t.Fatalf("PPTX missing %q: %s", want, joined)
		}
	}
	if !strings.Contains(got.Slides[1], `fill="#4080BF"`) {
		t.Fatalf("theme luminance modifiers were not applied to slide text: %s", got.Slides[1])
	}
	fontStart := strings.Index(got.Slides[0], `font-size="`)
	if fontStart < 0 {
		t.Fatalf("slide text has no font size: %s", got.Slides[0])
	}
	fontStart += len(`font-size="`)
	fontEnd := strings.IndexByte(got.Slides[0][fontStart:], '"')
	fontEMU, parseErr := strconv.ParseFloat(got.Slides[0][fontStart:fontStart+fontEnd], 64)
	if parseErr != nil || fontEMU < 12 || fontEMU > 96 || strings.Contains(strings.Join(got.Slides, ""), "Click to add title") {
		t.Fatalf("slide font size is not emitted in readable pixel units or inherited prompt leaked: px=%g err=%v svg=%s", fontEMU, parseErr, got.Slides[0])
	}
	for _, match := range regexp.MustCompile(`font-size="([0-9.]+)"`).FindAllStringSubmatch(strings.Join(got.Slides, ""), -1) {
		value, e := strconv.ParseFloat(match[1], 64)
		if e != nil || value > 2000 {
			t.Fatalf("font-size is not bounded pixel-ish units: %q", match[1])
		}
	}
	if strings.Contains(got.Slides[0], "Click to add title") {
		t.Fatal("slide placeholder did not replace inherited layout title")
	}
	if !containsNote(got.Notes, "Chart placeholder") || !containsNote(got.Notes, "SmartArt placeholder") || !containsNote(got.Notes, "Video placeholder") || !containsNote(got.Notes, "3D model placeholder") {
		t.Fatalf("unsupported feature notes missing: %#v", got.Notes)
	}
	for i, s := range got.Slides {
		saveSlide(t, "pptx", i, s)
	}
}

func mustFixturePNG(t *testing.T) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/pWQAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func containsNote(notes []string, want string) bool {
	for _, note := range notes {
		if note == want {
			return true
		}
	}
	return false
}

func TestGeneratedODPOneSlide(t *testing.T) {
	data := newTestZip(t, map[string][]byte{
		"content.xml":        []byte(`<office:document-content xmlns:office="urn:o" xmlns:draw="urn:d" xmlns:text="urn:t" xmlns:svg="urn:svg" xmlns:xlink="urn:x"><office:body><office:presentation><draw:page draw:master-page-name="Default"><draw:frame draw:style-name="blue" svg:x="2cm" svg:y="3cm" svg:width="10cm" svg:height="2cm"><draw:text-box><text:p>Budget Overview</text:p><text:list><text:list-item><text:p>Top bullet</text:p></text:list-item></text:list></draw:text-box><draw:image xlink:href="Pictures/pixel.png"/></draw:frame><draw:ellipse svg:x="3cm" svg:y="4cm" svg:width="2cm" svg:height="2cm"/></draw:page></office:presentation></office:body></office:document-content>`),
		"Pictures/pixel.png": mustFixturePNG(t),
		"styles.xml":         []byte(`<office:document-styles xmlns:office="urn:o" xmlns:style="urn:s" xmlns:draw="urn:d" xmlns:text="urn:t" xmlns:svg="urn:svg" xmlns:fo="urn:fo"><office:styles><style:style style:name="blue"><style:graphic-properties draw:fill="solid" draw:fill-color="#123456"/><style:text-properties fo:font-size="18pt" fo:color="#654321"/></style:style><style:page-layout style:name="PM1"><style:page-layout-properties fo:page-width="20cm" fo:page-height="10cm"/></style:page-layout></office:styles><office:master-styles><style:master-page style:name="Default" style:page-layout-name="PM1"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="8cm" svg:height="1cm"><draw:text-box><text:p>Master Header</text:p></draw:text-box></draw:frame></style:master-page></office:master-styles></office:document-styles>`),
	})
	got, err := RenderPresentation(context.Background(), "odp", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Slides) != 1 || !strings.Contains(got.Slides[0], "Budget Overview") || !strings.Contains(got.Slides[0], "Top bullet") || !strings.Contains(got.Slides[0], "Master Header") || !strings.Contains(got.Slides[0], "data:image/png;base64") {
		t.Fatalf("ODP output: %#v", got)
	}
	if got.Width < 755 || got.Width > 757 || got.Height < 377 || got.Height > 379 {
		t.Fatalf("ODP size not inherited from layout: %gx%g", got.Width, got.Height)
	}
	if !strings.Contains(got.Slides[0], `fill="#123456"`) || !strings.Contains(got.Slides[0], `font-size="24"`) || !strings.Contains(got.Slides[0], `fill="#654321"`) {
		t.Fatalf("ODP automatic style omitted: %s", got.Slides[0])
	}
	saveSlide(t, "odp", 0, got.Slides[0])
}

func TestRepeatedPPTXImagesStopAtOutputCap(t *testing.T) {
	imageBytes := make([]byte, 1<<20)
	_, _ = rand.New(rand.NewSource(1)).Read(imageBytes)
	files := map[string][]byte{"ppt/presentation.xml": []byte(`<p:presentation xmlns:p="urn:p"><p:sldSz cx="9144000" cy="5143500"/></p:presentation>`), "ppt/media/repeated.png": imageBytes}
	for i := 1; i <= 100; i++ {
		name := fmt.Sprintf("ppt/slides/slide%d.xml", i)
		rel := fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", i)
		files[name] = []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a" xmlns:r="urn:r"><p:cSld><p:spTree><p:pic><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1000000" cy="1000000"/></a:xfrm></p:spPr><p:blipFill><a:blip r:embed="image"/></p:blipFill></p:pic></p:spTree></p:cSld></p:sld>`)
		files[rel] = []byte(`<Relationships><Relationship Id="image" Target="../media/repeated.png"/></Relationships>`)
	}
	_, err := RenderPresentation(context.Background(), "pptx", bytes.NewReader(makeZip(t, files)))
	var preview *Error
	if !errors.As(err, &preview) || preview.Code != ErrOutputLimit {
		t.Fatalf("expected bounded presentation output, got %v", err)
	}
}

func TestPPTThemeAndIndexOnlyPlaceholderResolution(t *testing.T) {
	z := &archive{entries: map[string][]byte{"ppt/theme/theme1.xml": []byte(`<a:theme xmlns:a="urn:a"><a:themeElements><a:clrScheme><a:accent1><a:srgbClr val="12ABEF"/></a:accent1></a:clrScheme></a:themeElements></a:theme>`)}}
	if got := pptTheme(z)["accent1"]; got != "#12ABEF" {
		t.Fatalf("theme accent not resolved: %q", got)
	}
	layout, err := readNode([]byte(`<p:sp xmlns:p="urn:p"><p:nvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	slide, err := readNode([]byte(`<p:sp xmlns:p="urn:p"><p:nvSpPr><p:nvPr><p:ph idx="1"/></p:nvPr></p:nvSpPr></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	if matchingPlaceholder([]node{layout}, placeholderKey(slide)) == nil {
		t.Fatal("index-only slide placeholder failed to match layout geometry")
	}
	layoutShape, _ := readNode([]byte(`<p:sp xmlns:p="urn:p"><p:nvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr/><p:txBody><a:p xmlns:a="urn:a"><a:r><a:t>layout text</a:t></a:r></a:p></p:txBody></p:sp>`))
	masterShape, _ := readNode([]byte(`<p:sp xmlns:p="urn:p" xmlns:a="urn:a"><p:nvSpPr><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="123000" y="456000"/><a:ext cx="700000" cy="300000"/></a:xfrm></p:spPr><p:txBody><a:p><a:pPr><a:defRPr sz="3600"/></a:pPr></a:p></p:txBody></p:sp>`))
	merged := withTextBody(inheritMasterPlaceholder(layoutShape, masterShape), node{Name: "txBody", Kids: []node{{Name: "p", Kids: []node{{Name: "r", Kids: []node{{Name: "t", Text: "inherited"}}}}}}})
	if x, _, _, _ := pptShapeBox(merged); x != 123000 {
		t.Fatalf("master placeholder geometry not inherited: x=%g", x)
	}
	runs := findNodes(merged, "rPr")
	if len(runs) == 0 || runs[0].attr("sz") != "3600" {
		t.Fatalf("master placeholder font size not inherited: %#v", runs)
	}
}

func newTestZip(t *testing.T, files map[string][]byte) []byte { t.Helper(); return makeZip(t, files) }
func saveSlide(t *testing.T, format string, index int, svg string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), format+"-"+itoa(index+1)+".svg")
	if dir := os.Getenv("GORMLIN_OFFICE_PREVIEW_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		p = filepath.Join(dir, format+"-"+itoa(index+1)+".svg")
	}
	if err := os.WriteFile(p, []byte(svg), 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("saved %s slide preview: %s (%d bytes)", format, p, len(svg))
}
