package pdfsheet

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image/png"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestDelimitedCSVTSVAndBOM(t *testing.T) {
	ctx := context.Background()
	g, e := Spreadsheet(ctx, []byte("\xef\xbb\xbfname,note\r\nAda,\"line one\nline two\"\r\n"), "x.csv", Options{})
	if e != nil {
		t.Fatal(e)
	}
	if g.Rows[1][1] != "line one\nline two" {
		t.Fatalf("multiline cell = %q", g.Rows[1][1])
	}
	g, e = Spreadsheet(ctx, []byte("a\tb\n1\t2\n"), "x.tsv", Options{})
	if e != nil || g.Rows[1][1] != "2" {
		t.Fatalf("TSV: %#v %v", g, e)
	}
	g, e = Spreadsheet(ctx, []byte{'n', ',', 'v', '\n', 'x', ',', 0x80, '\n'}, "x.csv", Options{})
	if e != nil || g.Rows[1][1] != "€" {
		t.Fatalf("Windows-1252 decode: %#v %v", g, e)
	}
	utf16 := []byte{0xff, 0xfe, 'x', 0, '\n', 0, '1', 0}
	g, e = Spreadsheet(ctx, utf16, "x.csv", Options{})
	if e != nil || g.Rows[1][0] != "1" {
		t.Fatalf("UTF16: %#v %v", g, e)
	}
}

func TestXLSXPreviewPagingAndDisplay(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	f.SetCellValue("Sheet1", "A1", 12.5)
	f.SetCellStyle("Sheet1", "A1", "A1", mustStyle(t, f, excelize.Style{NumFmt: 2}))
	f.SetCellValue("Sheet1", "A2", 45292)
	f.SetCellStyle("Sheet1", "A2", "A2", mustStyle(t, f, excelize.Style{NumFmt: 14}))
	f.SetCellValue("Sheet1", "B1", 25)
	f.SetCellFormula("Sheet1", "B1", "A1*2")
	f.MergeCell("Sheet1", "C1", "D1")
	f.SetCellValue("Sheet1", "C1", "merged")
	f.NewSheet("Other")
	for r := 1; r <= 500; r++ {
		f.SetCellValue("Other", fmt.Sprintf("A%d", r), r)
	}
	var b bytes.Buffer
	if e := f.Write(&b); e != nil {
		t.Fatal(e)
	}
	g, e := Spreadsheet(context.Background(), b.Bytes(), "x.xlsx", Options{Sheet: "Other", RowOffset: 400, RowLimit: 3})
	if e != nil {
		t.Fatal(e)
	}
	if len(g.Sheets) != 2 || g.Rows[0][0] != "401" || !g.Truncated {
		t.Fatalf("paging: %#v", g)
	}
	g, e = Spreadsheet(context.Background(), b.Bytes(), "x.xlsx", Options{})
	if e != nil {
		t.Fatal(e)
	}
	if g.Rows[0][0] != "12.50" || g.Rows[1][0] == "45292" {
		t.Fatalf("display formatting missing: %#v", g.Rows)
	}
	if g.Rows[0][1] != "25" || g.Rows[0][2] != "merged" || g.Rows[0][3] != "merged" || g.Sheets[0].TotalCols != 4 {
		t.Fatalf("cached formula or merged cell display missing: %#v", g.Rows[0])
	}
}

func mustStyle(t *testing.T, f *excelize.File, s excelize.Style) int {
	t.Helper()
	n, e := f.NewStyle(&s)
	if e != nil {
		t.Fatal(e)
	}
	return n
}

func TestODSZipLimitsAndCorruptInputs(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("content.xml")
	ioText := `<office:document-content xmlns:office="urn:o" xmlns:table="urn:t" xmlns:text="urn:x"><table:table table:name="Data"><table:table-row><table:table-cell office:value-type="string"><text:p>hello</text:p></table:table-cell></table:table-row></table:table></office:document-content>`
	w.Write([]byte(ioText))
	z.Close()
	g, e := Spreadsheet(context.Background(), b.Bytes(), "a.ods", Options{})
	if e != nil || g.Rows[0][0] != "hello" {
		t.Fatalf("ODS: %#v %v", g, e)
	}
	if _, e = Spreadsheet(context.Background(), []byte("not a zip"), "bad.xlsx", Options{}); e == nil {
		t.Fatal("corrupt workbook accepted")
	}
	var bomb bytes.Buffer
	zw := zip.NewWriter(&bomb)
	w, _ = zw.Create("huge")
	w.Write([]byte("small actual payload"))
	zw.Close()
	zipBytes := bomb.Bytes()
	for i := 0; i+46 <= len(zipBytes); i++ {
		if binary.LittleEndian.Uint32(zipBytes[i:i+4]) == 0x02014b50 {
			binary.LittleEndian.PutUint32(zipBytes[i+24:i+28], uint32(maxZipExpanded+1))
			break
		}
	}
	if e := checkZip(zipBytes); !IsCode(e, "ERR-PREVIEW-LIMIT") {
		t.Fatalf("zip expansion limit error=%v", e)
	}
}

func TestPDFMultiPageRenderAndInvalid(t *testing.T) {
	data := minimalPDF(2)
	n, e := PDFPageCount(context.Background(), data)
	if e != nil || n != 2 {
		t.Fatalf("count=%d err=%v", n, e)
	}
	pngBytes, n, e := RenderPDFPage(context.Background(), data, 1, 120)
	if e != nil || n != 2 {
		t.Fatalf("render count=%d err=%v", n, e)
	}
	im, e := png.Decode(bytes.NewReader(pngBytes))
	if e != nil || im.Bounds().Dx() > 120 {
		t.Fatalf("PNG bounds=%v err=%v", im.Bounds(), e)
	}
	if _, e = PDFPageCount(context.Background(), []byte("corrupt")); !IsCode(e, "ERR-PREVIEW-PDF-INVALID") {
		t.Fatalf("invalid PDF error=%v", e)
	}
}

func minimalPDF(pages int) []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	kids := make([]string, pages)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", i+3)
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages)
	for i := 0; i < pages; i++ {
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> >>"))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, obj := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}
