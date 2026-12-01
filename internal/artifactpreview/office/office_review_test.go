package office

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestPPTXPixelTextColorAndSlidePlaceholderGeometry(t *testing.T) {
	files := map[string][]byte{
		"ppt/presentation.xml":             []byte(`<p:presentation xmlns:p="urn:p"><p:sldSz cx="9144000" cy="5143500"/></p:presentation>`),
		"ppt/slides/_rels/slide1.xml.rels": []byte(`<Relationships><Relationship Id="layout" Type="slideLayout" Target="../slideLayouts/slideLayout1.xml"/></Relationships>`),
		"ppt/slides/slide1.xml": []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree>
<p:sp><p:spPr><a:solidFill><a:srgbClr val="1F4E79"/></a:solidFill><a:xfrm><a:off x="0" y="0"/><a:ext cx="3000000" cy="700000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:rPr sz="2400" b="1"><a:solidFill><a:srgbClr val="ED7D31"/></a:solidFill></a:rPr><a:t>Plan Build Ship</a:t></a:r></a:p></p:txBody></p:sp>
<p:sp><p:nvSpPr><p:nvPr><p:ph type="title" idx="1"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="914400" y="2743200"/><a:ext cx="5000000" cy="800000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>Moved title</a:t></a:r></a:p></p:txBody></p:sp>
</p:spTree></p:cSld></p:sld>`),
		"ppt/slideLayouts/slideLayout1.xml": []byte(`<p:sldLayout xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="title" idx="1"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="457200" y="274638"/><a:ext cx="5000000" cy="800000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>layout prompt</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sldLayout>`),
	}
	got, err := RenderPresentation(context.Background(), "pptx", bytes.NewReader(newTestZip(t, files)))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Slides) != 1 {
		t.Fatalf("slides=%d", len(got.Slides))
	}
	svg := got.Slides[0]
	for _, want := range []string{`viewBox="0 0 960 540"`, `fill="#ED7D31"`, `font-size="32.00"`, `font-weight="bold"`, `text x="102.00" y="316.00"`, "Moved title"} {
		if !strings.Contains(svg, want) {
			t.Fatalf("rendered SVG missing %q: %s", want, svg)
		}
	}
	if strings.Contains(svg, "layout prompt") || strings.Contains(svg, `scale(0.000104`) {
		t.Fatalf("layout prompt leaked or old EMU transform remains: %s", svg)
	}
	for _, match := range regexp.MustCompile(`font-size="([0-9.]+)"`).FindAllStringSubmatch(svg, -1) {
		if value, _ := strconv.ParseFloat(match[1], 64); value > 2000 {
			t.Fatalf("font-size outside pixel range: %s", match[1])
		}
	}
	saveSlide(t, "pptx-review", 0, svg)
}

func TestPPTXThemeStyleReferencesAndTextColorMap(t *testing.T) {
	z := &archive{}
	theme := []byte(`<a:theme xmlns:a="urn:a"><a:themeElements><a:clrScheme><a:dk1><a:srgbClr val="112233"/></a:dk1><a:accent1><a:srgbClr val="ED7D31"/></a:accent1></a:clrScheme><a:fmtScheme><a:fillStyleLst><a:solidFill><a:schemeClr val="accent1"/></a:solidFill></a:fillStyleLst><a:lnStyleLst><a:ln w="12700"><a:solidFill><a:schemeClr val="accent1"/></a:solidFill></a:ln></a:lnStyleLst></a:fmtScheme></a:themeElements></a:theme>`)
	if _, err := readNode(theme); err != nil {
		t.Fatal(err)
	}
	pptThemePart(z, theme)
	z.colorMap = map[string]string{"tx1": "dk1"}
	shape, err := readNode([]byte(`<p:sp xmlns:p="urn:p" xmlns:a="urn:a"><p:style><a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef><a:lnRef idx="1"><a:schemeClr val="accent1"/></a:lnRef></p:style></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	if got := pptStyleReference(shape, "fillRef", z); got != "#ED7D31" {
		t.Fatalf("fillRef=%q fills=%#v theme=%#v", got, z.styleFills, z.theme)
	}
	if got := pptStyleReference(shape, "lnRef", z); got != "#ED7D31" {
		t.Fatalf("lnRef=%q", got)
	}
	if got := pptDefaultTextColor(z); got != "#112233" {
		t.Fatalf("mapped tx1=%q", got)
	}
}

func TestRTFZeroDisablesUnderlineAndStrike(t *testing.T) {
	got, err := RenderDocument(context.Background(), "rtf", strings.NewReader(`{\rtf1\ul underlined\ul0 plain; \strike struck\strike0 plain}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.HTML, "<u>underlined</u>") || !strings.Contains(got.HTML, "plain") || strings.Contains(got.HTML, "<u>plain") {
		t.Fatalf("RTF underline toggle stayed on: %s", got.HTML)
	}
	if !strings.Contains(got.HTML, "<s>struck</s>") || strings.Contains(got.HTML, "<s>plain") {
		t.Fatalf("RTF strike toggle stayed on: %s", got.HTML)
	}
}

func TestODPParagraphStyleStrokeAndPageBackground(t *testing.T) {
	data := newTestZip(t, map[string][]byte{
		"content.xml": []byte(`<office:document-content xmlns:office="urn:o" xmlns:draw="urn:d" xmlns:text="urn:t" xmlns:svg="urn:svg" xmlns:presentation="urn:pres"><office:body><office:presentation><draw:page draw:style-name="day"><draw:frame draw:style-name="box" presentation:style-name="wrong" svg:x="1cm" svg:y="1cm" svg:width="8cm" svg:height="3cm"><draw:text-box><text:p text:style-name="P1">Quarterly Plan</text:p></draw:text-box></draw:frame></draw:page></office:presentation></office:body></office:document-content>`),
		"styles.xml":  []byte(`<office:document-styles xmlns:office="urn:o" xmlns:style="urn:s" xmlns:draw="urn:d" xmlns:fo="urn:fo"><office:styles><style:style style:name="box" style:family="graphic"><style:graphic-properties draw:stroke="none" draw:fill="none"/></style:style><style:style style:name="wrong" style:family="graphic"><style:graphic-properties draw:stroke="solid" draw:stroke-color="#FF0000" draw:fill="solid" draw:fill-color="#FF0000"/></style:style><style:style style:name="P1" style:family="paragraph"><style:text-properties fo:font-size="32pt" fo:font-weight="bold" fo:color="#112233"/></style:style><style:style style:name="day" style:family="drawing-page"><style:drawing-page-properties draw:fill="solid" draw:fill-color="#F0F0F0"/></style:style></office:styles><office:automatic-styles><style:page-layout style:name="PM"><style:page-layout-properties fo:page-width="20cm" fo:page-height="10cm"/></style:page-layout></office:automatic-styles></office:document-styles>`),
	})
	got, err := RenderPresentation(context.Background(), "odp", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	svg := got.Slides[0]
	for _, want := range []string{`fill="#F0F0F0"`, `stroke="none"`, `font-weight="bold"`, `fill="#112233"`, "Quarterly", "Plan"} {
		if !strings.Contains(svg, want) {
			t.Fatalf("ODP rendered SVG missing %q: %s", want, svg)
		}
	}
	if strings.Contains(svg, `#FF0000`) {
		t.Fatalf("presentation:style-name overrode draw:style-name: %s", svg)
	}
	if !strings.Contains(svg, `font-size="42.666`) {
		t.Fatalf("ODP 32pt paragraph size was lost: %s", svg)
	}
	saveSlide(t, "odp-review", 0, svg)
}
