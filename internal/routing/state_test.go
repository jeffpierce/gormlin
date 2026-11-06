package routing

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The state is a wire contract with the decision model: bounded, cut on a
// rune boundary, attachment names and counts only, host notes left out.
func TestStateIsBoundedAndCarriesOnlyNamesOfAttachments(t *testing.T) {
	long := strings.Repeat("é", StateLimitBytes) // 2 bytes per rune
	cmd := seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "host note", HostPromptMetadata: true},
		{Type: seam.ContentBlockText, Text: long},
		{Type: seam.ContentBlockImage, Filename: "shot.png", Data: []byte(`"BYTES"`)},
		{Type: seam.ContentBlockDocument, Filename: "spec.pdf"}, {Type: seam.ContentBlockDocument}}}}
	state := StateFrom(cmd)
	if state.Bytes > StateLimitBytes || state.Bytes != len(state.Text) || !state.Capped || !utf8.ValidString(state.Text) {
		t.Fatalf("state bytes=%d capped=%v valid=%v", state.Bytes, state.Capped, utf8.ValidString(state.Text))
	}
	if strings.Contains(state.Text, "host note") || strings.Contains(state.Text, "BYTES") ||
		!strings.HasSuffix(state.Text, "[Attached: 1 image (shot.png); 2 documents (spec.pdf)]") {
		t.Fatalf("state tail = %q", state.Text[len(state.Text)-80:])
	}
	if state.ImageCount != 1 || state.AttachmentCount != 3 {
		t.Fatalf("counts = %d images, %d attachments", state.ImageCount, state.AttachmentCount)
	}
	if short := StateFromText("hi"); short.Text != "hi" || short.Capped || short.Bytes != 2 {
		t.Fatalf("short state = %+v", short)
	}
}
