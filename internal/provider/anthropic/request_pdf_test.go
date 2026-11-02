package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects the PDF wire shape: a hydrated attachment is a base64 document block.
func TestTranslatePDFBlockWireShape(t *testing.T) {
	block := seam.ContentBlock{Type: seam.ContentBlockDocument, MediaType: "application/pdf", Filename: "paper.pdf", Size: 4,
		Data: json.RawMessage(`{"encoding":"base64","data":"JVBERg=="}`)}
	got, err := translateContentBlock(block, seam.BindingCoordinate{})
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(got)
	for _, want := range []string{`"type":"document"`, `"media_type":"application/pdf"`, `"title":"paper.pdf"`, `"type":"base64"`} {
		if !strings.Contains(string(wire), want) {
			t.Fatalf("wire %s lacks %s", wire, want)
		}
	}
}
