package fs

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	it "github.com/jeffpierce/gormlin/internal/tools"
)

// scannedPDF builds a PDF whose pages are only pictures, like a scanner makes.
func scannedPDF(t *testing.T, pages int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 200, 260))
	for y := 0; y < 260; y++ {
		for x := 0; x < 200; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	var pic bytes.Buffer
	if err := jpeg.Encode(&pic, img, nil); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	var offsets []int
	obj := func(body string, stream []byte) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s", len(offsets), body)
		if stream != nil {
			out.WriteString("stream\n")
			out.Write(stream)
			out.WriteString("\nendstream")
		}
		out.WriteString("\nendobj\n")
	}
	out.WriteString("%PDF-1.4\n")
	kids := ""
	for i := 0; i < pages; i++ {
		kids += fmt.Sprintf("%d 0 R ", 4+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>\n", nil)
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>\n", kids, pages), nil)
	obj(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width 200 /Height 260 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\n", pic.Len()), pic.Bytes())
	draw := []byte("q 200 0 0 260 0 0 cm /Im0 Do Q")
	for i := 0; i < pages; i++ {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 260] /Resources << /XObject << /Im0 3 0 R >> >> /Contents %d 0 R >>\n", 5+2*i), nil)
		obj(fmt.Sprintf("<< /Length %d >>\n", len(draw)), draw)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}

func TestScannedPDFComesBackAsPageImages(t *testing.T) {
	if out := os.Getenv("GORMLIN_WRITE_SCANNED_PDF"); out != "" { // a sample for reading on the live install
		if err := os.WriteFile(out, scannedPDF(t, 3), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "scan.pdf")
	if err := os.WriteFile(path, scannedPDF(t, 23), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &objects.Store{Root: filepath.Join(dir, "objects")}
	ctx := WithImageObjects(context.Background(), store)
	result, err := Read(ctx, map[string]any{"path": path})
	if err != nil {
		t.Fatal(err)
	}
	images := 0
	for _, b := range result.Blocks {
		if b.Type == it.BlockTypeImage {
			images++
		}
	}
	if images != maxRenderedPages {
		t.Fatalf("got %d page images, want %d", images, maxRenderedPages)
	}
	last := result.Blocks[len(result.Blocks)-1]
	if !bytes.Contains([]byte(last.Text), []byte(`"next_pages":"21-23"`)) {
		t.Fatalf("meta does not offer the rest: %s", last.Text)
	}
	rest, err := Read(ctx, map[string]any{"path": path, "pages": "21-23"})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(rest.Blocks); n != 3*2+1 {
		t.Fatalf("pages 21-23: got %d blocks", n)
	}
}
