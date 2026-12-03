package office

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func documentFixture(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	return makeZip(t, files)
}

func TestGeneratedDOCXPreview(t *testing.T) {
	xml := []byte(`<w:document xmlns:w="urn:w" xmlns:r="urn:r"><w:body>
<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Quarterly Plan</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="28"/></w:rPr><w:t>First action</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>Nested action</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>Merged cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:drawing><a:blip xmlns:a="urn:a" r:embed="img1"/></w:drawing></w:r></w:p>
<w:p><w:hyperlink r:id="link1"><w:r><w:t>Outside link label</w:t></w:r></w:hyperlink></w:p>
</w:body></w:document>`)
	data := documentFixture(t, map[string][]byte{
		"word/document.xml":            xml,
		"word/_rels/document.xml.rels": []byte(`<Relationships><Relationship Id="img1" Target="media/pixel.png"/><Relationship Id="link1" Target="https://example.invalid" TargetMode="External"/></Relationships>`),
		"word/media/pixel.png":         mustFixturePNG(t),
		"word/numbering.xml":           []byte(`<numbering><abstractNum abstractNumId="0"><lvl ilvl="0"><numFmt val="bullet"/></lvl><lvl ilvl="1"><numFmt val="bullet"/></lvl></abstractNum><num numId="1"><abstractNumId val="0"/></num></numbering>`),
		"word/footnotes.xml":           []byte(`<footnotes xmlns:w="urn:w"><footnote w:id="1"><w:p><w:r><w:t>Source note</w:t></w:r></w:p></footnote></footnotes>`),
	})
	got, err := RenderDocument(context.Background(), "docx", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<h1>Quarterly Plan</h1>", "<ul><li", "margin-left:2em", "colspan=\"2\"", "gormlin-image:0", "Outside link label", "Footnotes", "Source note"} {
		if !strings.Contains(got.HTML, want) {
			t.Fatalf("missing %q in output %s", want, got.HTML)
		}
	}
	if strings.Contains(got.HTML, "https://example.invalid") {
		t.Fatal("external hyperlink URL must not be exposed")
	}
	if len(got.Images) != 1 || got.Images[0].MediaType != "image/png" {
		t.Fatalf("images: %#v", got.Images)
	}
	savePreview(t, "docx", got.HTML)
}

func TestGeneratedODTAndRTFPreviews(t *testing.T) {
	odt := documentFixture(t, map[string][]byte{
		"content.xml": []byte(`<office:document-content xmlns:office="urn:o" xmlns:text="urn:t" xmlns:table="urn:table" xmlns:draw="urn:d" xmlns:xlink="urn:x"><office:body><office:text>
<text:h text:outline-level="1">Meeting Notes</text:h><text:p>Keep <text:span text:style-name="strong">bold text</text:span></text:p>
<text:list><text:list-item><text:p>Top item</text:p><text:list><text:list-item><text:p>Child item</text:p></text:list-item></text:list></text:list-item></text:list>
<table:table><table:table-row><table:table-cell table:number-columns-spanned="2"><text:p>Merged</text:p></table:table-cell><table:covered-table-cell/></table:table-row></table:table>
<text:p><draw:image xlink:href="Pictures/pixel.png"/></text:p><text:note><text:note-body><text:p>ODT footnote</text:p></text:note-body></text:note>
</office:text></office:body></office:document-content>`),
		"Pictures/pixel.png": mustFixturePNG(t),
		"styles.xml":         []byte(`<office:document-styles xmlns:style="urn:s" xmlns:text="urn:t" xmlns:fo="urn:fo"><style:style style:name="strong"><style:text-properties fo:font-weight="bold"/></style:style></office:document-styles>`),
	})
	got, err := RenderDocument(context.Background(), "odt", bytes.NewReader(odt))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<h1>Meeting Notes</h1>", "Top item", "Child item", "colspan=\"2\"", "gormlin-image:0", "ODT footnote"} {
		if !strings.Contains(got.HTML, want) {
			t.Fatalf("ODT missing %q: %s", want, got.HTML)
		}
	}
	savePreview(t, "odt", got.HTML)
	rtf := []byte(`{\rtf1\ansi{\colortbl;\red0\green0\blue255;}\fs32\b Annual Report\b0\par Plain \i emphasized\i0\par \page End}`)
	r, err := RenderDocument(context.Background(), "rtf", bytes.NewReader(rtf))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Annual Report", "<strong>", "<em>", "<hr class=\"page-break\">", "End"} {
		if !strings.Contains(r.HTML, want) {
			t.Fatalf("RTF missing %q: %s", want, r.HTML)
		}
	}
	savePreview(t, "rtf", r.HTML)
}

func savePreview(t *testing.T, format, html string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, format+".html")
	if err := os.WriteFile(p, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("saved %s preview: %s (%d bytes)", format, p, len(html))
}

func TestDOCXFalseFlagsBreaksAndStableImages(t *testing.T) {
	data := makeZip(t, map[string][]byte{
		"word/document.xml":            []byte(`<w:document xmlns:w="urn:w" xmlns:r="urn:r" xmlns:a="urn:a"><w:body><w:p><w:r><w:rPr><w:b w:val="0"/><w:i w:val="false"/><w:u w:val="none"/><w:strike w:val="0"/></w:rPr><w:t>plain</w:t><w:br/><w:t>line</w:t><w:br w:type="page"/></w:r></w:p><w:tbl><w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/><w:shd w:fill="000080"/></w:tcPr><w:p><w:r><w:rPr><w:color w:val="FFFFFF"/></w:rPr><w:t>White header</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc></w:tr></w:tbl><w:p><w:r><w:drawing><a:blip r:embed="one"/></w:drawing><w:drawing><a:blip r:embed="two"/></w:drawing></w:r></w:p></w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships><Relationship Id="one" Target="media/a.png"/><Relationship Id="two" Target="media/b.png"/></Relationships>`),
		"word/media/a.png":             mustFixturePNG(t), "word/media/b.png": mustFixturePNG(t),
	})
	got, err := RenderDocument(context.Background(), "docx", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.HTML, "plain<br>line<hr class=\"page-break\">") || strings.Contains(got.HTML, "<strong>") || strings.Contains(got.HTML, "<em>") || strings.Contains(got.HTML, "<u>") || strings.Contains(got.HTML, "<s>") {
		t.Fatalf("false flags or line breaks rendered incorrectly: %s", got.HTML)
	}
	for _, want := range []string{`rowspan="2"`, `background-color:#000080`, `color:#ffffff`, `White header`} {
		if !strings.Contains(got.HTML, want) {
			t.Fatalf("merged shaded cell missing %q: %s", want, got.HTML)
		}
	}
	if !strings.Contains(got.HTML, "gormlin-image:0") || !strings.Contains(got.HTML, "gormlin-image:1") || len(got.Images) != 2 {
		t.Fatalf("image order/indexing incorrect: %#v %s", got.Images, got.HTML)
	}
}

func TestDOCXStyleBasedBulletsAndNumberContinuation(t *testing.T) {
	data := makeZip(t, map[string][]byte{
		"word/document.xml":  []byte(`<w:document xmlns:w="urn:w"><w:body><w:p><w:pPr><w:pStyle w:val="ListBullet"/></w:pPr><w:r><w:t>Styled bullet</w:t></w:r></w:p><w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="2"/></w:numPr></w:pPr><w:r><w:t>Number one</w:t></w:r></w:p><w:p><w:r><w:t>Between lists</w:t></w:r></w:p><w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="2"/></w:numPr></w:pPr><w:r><w:t>Number two</w:t></w:r></w:p></w:body></w:document>`),
		"word/styles.xml":    []byte(`<w:styles xmlns:w="urn:w"><w:style w:type="paragraph" w:styleId="ListBullet"><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr></w:style></w:styles>`),
		"word/numbering.xml": []byte(`<w:numbering xmlns:w="urn:w"><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:numFmt w:val="bullet"/></w:lvl></w:abstractNum><w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num><w:num w:numId="2"><w:abstractNumId w:val="1"/></w:num></w:numbering>`),
	})
	got, err := RenderDocument(context.Background(), "docx", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<ul><li style="margin-left:0em">Styled bullet</li></ul>`, `Number one`, `<ol start="2"><li style="margin-left:0em">Number two</li></ol>`} {
		if !strings.Contains(got.HTML, want) {
			t.Fatalf("style-based or continued list missing %q: %s", want, got.HTML)
		}
	}
}

func TestODTMixedContentOrderAndStyleSanitization(t *testing.T) {
	data := makeZip(t, map[string][]byte{"content.xml": []byte(`<office:document-content xmlns:office="urn:o" xmlns:text="urn:t" xmlns:style="urn:s" xmlns:fo="urn:fo"><office:automatic-styles><style:style style:name="bad"><style:text-properties fo:font-size="1pt;background:url(http://127.0.0.1/P);position:fixed"/></style:style></office:automatic-styles><office:body><office:text><text:p>Hello <text:span text:style-name="bad">bold</text:span> world</text:p></office:text></office:body></office:document-content>`)})
	got, err := RenderDocument(context.Background(), "odt", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Index(got.HTML, "Hello ") > strings.Index(got.HTML, "bold") || strings.Index(got.HTML, "bold") > strings.Index(got.HTML, " world") {
		t.Fatalf("mixed content order changed: %s", got.HTML)
	}
	if strings.Contains(got.HTML, "background:url") || strings.Contains(got.HTML, "position:fixed") {
		t.Fatalf("untrusted style leaked: %s", got.HTML)
	}
}

func TestDOCXExternalPictureIsNotFetchedOrEmitted(t *testing.T) {
	data := makeZip(t, map[string][]byte{
		"word/document.xml":            []byte(`<w:document xmlns:w="urn:w" xmlns:a="urn:a" xmlns:r="urn:r"><w:body><w:p><w:r><w:drawing><a:blip r:embed="remote"/></w:drawing></w:r></w:p></w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships><Relationship Id="remote" Target="http://127.0.0.1:1/probe.png" TargetMode="External"/></Relationships>`),
	})
	got, err := RenderDocument(context.Background(), "docx", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Images) != 0 || strings.Contains(got.HTML, "src=") || strings.Contains(got.HTML, "127.0.0.1") {
		t.Fatalf("external picture was emitted: %#v %s", got.Images, got.HTML)
	}
}

func TestRTFUnicodeFallbackAndGroupLimit(t *testing.T) {
	got, err := RenderDocument(context.Background(), "rtf", strings.NewReader(`{\rtf1 Unicode \u8364? and then plain}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.HTML, "Unicode € and then plain") {
		t.Fatalf("RTF fallback consumed later text: %s", got.HTML)
	}
	uc2, err := RenderDocument(context.Background(), "rtf", strings.NewReader(`{\rtf1\uc2\u8364?? tail}`))
	if err != nil || !strings.Contains(uc2.HTML, "€ tail") {
		t.Fatalf("RTF \\uc2 fallback was not consumed exactly: %v %s", err, uc2.HTML)
	}
	tooDeep := "{\\rtf1" + strings.Repeat("{", 20<<20)
	_, err = RenderDocument(context.Background(), "rtf", strings.NewReader(tooDeep))
	var preview *Error
	if !errors.As(err, &preview) || preview.Code != ErrArchiveLimit {
		t.Fatalf("expected bounded group-depth error, got %v", err)
	}
}
