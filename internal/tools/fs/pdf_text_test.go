package fs

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// buildPDF writes a valid PDF with one page per content stream.
func buildPDF(contents ...string) []byte {
	var buf bytes.Buffer
	offsets := []int{}
	obj := func(body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	buf.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := []string{}
	for i := range contents {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+2*i))
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(contents)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i, c := range contents {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents %d 0 R /Resources << /Font << /F1 3 0 R >> >> >>", 5+2*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(c), c))
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return buf.Bytes()
}

func TestReadPDFTextPagesAndFailures(t *testing.T) {
	pdfBytes := buildPDF("BT /F1 12 Tf 20 100 Td (First page words) Tj ET", "BT /F1 12 Tf 20 100 Td (Second page words) Tj ET")
	text, total, err := readPDFText(pdfBytes, "")
	if err != nil || total != 2 || !strings.Contains(text, "First page words") || !strings.Contains(text, "--- page 2 of 2 ---") {
		t.Fatalf("all pages: %q %d %v", text, total, err)
	}
	text, _, err = readPDFText(pdfBytes, "2")
	if err != nil || strings.Contains(text, "First page") || !strings.Contains(text, "Second page words") {
		t.Fatalf("page 2: %q %v", text, err)
	}
	if _, _, err = readPDFText(pdfBytes, "3"); err == nil || !strings.Contains(err.Error(), "outside this PDF's 2 pages") {
		t.Fatalf("out of range: %v", err)
	}
	if _, _, err = readPDFText(buildPDF("q Q"), ""); err != errPDFNoText {
		t.Fatalf("scanned: %v", err)
	}
	truncated := pdfBytes[:len(pdfBytes)/2]
	if _, _, err = readPDFText(append(truncated, []byte("\nstartxref\n999999\n%%EOF")...), ""); err == nil {
		t.Fatal("a corrupt PDF must return an error, not text or a panic")
	}
}
