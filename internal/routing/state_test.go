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

// A message longer than the bound is its start and its end, joined by the
// marker and cut on rune boundaries, so a request after a long paste still
// reaches the decision model; one that fits is sent whole.
func TestLongStateKeepsItsStartAndItsEnd(t *testing.T) {
	text := "START " + strings.Repeat("log line é\n", 300) + "why does this fail?"
	cmd := seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: text[:1500]}, {Type: seam.ContentBlockText, Text: text[1500:]},
		{Type: seam.ContentBlockImage, Filename: "trace.png"}}}}
	state := StateFrom(cmd)
	if state.Bytes > StateLimitBytes || !state.Capped || state.Cut != CutHeadTail || !utf8.ValidString(state.Text) ||
		!strings.HasPrefix(state.Text, "START ") || !strings.Contains(state.Text, "\n…\n") ||
		!strings.HasSuffix(state.Text, "why does this fail?\n\n[Attached: 1 image (trace.png)]") {
		t.Fatalf("state (%d bytes, cut %s) = %q", state.Bytes, state.Cut, state.Text)
	}
	if fits := StateFromText(strings.Repeat("a", StateLimitBytes)); fits.Cut != CutWhole || fits.Capped || fits.Bytes != StateLimitBytes {
		t.Fatalf("a state that fits = %d bytes, cut %s, capped %v", fits.Bytes, fits.Cut, fits.Capped)
	}
}
