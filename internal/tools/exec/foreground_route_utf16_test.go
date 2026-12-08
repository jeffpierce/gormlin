package exec

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func utf16LE(text string) []byte {
	var out []byte
	for _, unit := range utf16.Encode([]rune(text)) {
		out = append(out, byte(unit), byte(unit>>8))
	}
	return out
}

// Reported by Dot on PR #49 at 07704d1: when a Windows tool writes UTF-16LE,
// the preview shows decoded text, and the omitted cursor was found by
// counting line feeds in the raw bytes. That lands between the two bytes of
// a code unit, and on a long line it rewinds to the line's start (cursor 0
// for a one-line output). The shown head plus the text paged from the
// cursor must be the whole decoded output, once.
func TestForegroundUTF16TruncationCursorIsExact(t *testing.T) {
	for name, text := range map[string]string{
		"many lines": func() string {
			var b strings.Builder
			for i := range 3000 {
				fmt.Fprintf(&b, "Windows build step %04d café ok\r\n", i)
			}
			return b.String()
		}(),
		"one long line": strings.Repeat("wsl --list naïve distro output ", 4000) + "\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			raw := utf16LE(text)
			service := retainedCommand(t, func(capture seam.JobOutputCapture) {
				for start := 0; start < len(raw); start += 4096 {
					capture.Offer(seam.JobStdout, raw[start:min(start+4096, len(raw))])
				}
			})
			ctx := fullTierContext()
			encoded, err := runForeground(ctx, service, service, seam.JobProducer{}, seam.JobParent{}, tools.ToolCall{ID: "call-1"}, Params{Command: "wsl"}, Prepared{}, &memoryRetainer{})
			if err != nil {
				t.Fatal(err)
			}
			var result ForegroundResult
			if err := json.Unmarshal([]byte(encoded.Content), &result); err != nil {
				t.Fatal(err)
			}
			if result.StdoutOmittedCursor == nil {
				t.Fatalf("no stdout cursor: %.300s", encoded.Content)
			}
			cursor := *result.StdoutOmittedCursor
			if cursor%2 != 0 {
				t.Fatalf("cursor %d splits a UTF-16 code unit", cursor)
			}
			marker := strings.Index(result.Stdout, "\n\n--- OUTPUT_TRUNCATED")
			if marker < 0 {
				t.Fatalf("stdout was not truncated: %d bytes", len(result.Stdout))
			}
			head := result.Stdout[:marker]
			rest := pageStream(t, ctx, service, service.job.JobTarget, cursor, seam.JobStdout)
			whole := text
			if !strings.HasPrefix(whole, head) {
				t.Fatalf("shown head is not a prefix of the output")
			}
			omitted := whole[len(head):]
			if rest != omitted && rest != strings.TrimPrefix(omitted, "\n") {
				t.Fatalf("cursor %d pages %d bytes; the omitted text is %d bytes (rest starts %q, omitted starts %q)",
					cursor, len(rest), len(omitted), rest[:min(40, len(rest))], omitted[:min(40, len(omitted))])
			}
		})
	}
}

// A credential in the shown head is masked without changing its length, so
// the cursor stays exact: reading from it gives exactly the omitted lines.
func TestForegroundTruncationAfterAMaskedValueKeepsAnExactCursor(t *testing.T) {
	var whole strings.Builder
	for i := range 3000 {
		if i == 5 {
			whole.WriteString("curl -H 'Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789ABCD' ok\n")
			continue
		}
		fmt.Fprintf(&whole, "fetch step %04d ok\n", i)
	}
	raw := whole.String()
	service := retainedCommand(t, func(capture seam.JobOutputCapture) { capture.Offer(seam.JobStdout, []byte(raw)) })
	exec := tools.ExecutionContextFrom(fullTierContext())
	exec.PermissionTier = seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceAdminDefault}
	ctx := tools.WithExecutionContext(context.Background(), exec)
	encoded, err := runForeground(ctx, service, service, seam.JobProducer{}, seam.JobParent{}, tools.ToolCall{ID: "call-1"}, Params{Command: "fetch"}, Prepared{}, &memoryRetainer{})
	if err != nil {
		t.Fatal(err)
	}
	var result ForegroundResult
	if err := json.Unmarshal([]byte(encoded.Content), &result); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Stdout, "abcdefghijklmnop") || result.StdoutOmittedCursor == nil {
		t.Fatalf("credential shown or no cursor: %.300s", encoded.Content)
	}
	head := result.Stdout[:strings.Index(result.Stdout, "\n\n--- OUTPUT_TRUNCATED")]
	shownLines := strings.Count(head, "\n") + 1
	want := int64(len(strings.Join(strings.SplitAfter(raw, "\n")[:shownLines], "")))
	if *result.StdoutOmittedCursor != want || strings.Contains(result.OutputReadAction, "restart point") {
		t.Fatalf("cursor %d, want the first omitted line at %d; action %s", *result.StdoutOmittedCursor, want, result.OutputReadAction)
	}
	if rest := pageStream(t, ctx, service, service.job.JobTarget, want, seam.JobStdout); rest != raw[want:] {
		t.Fatalf("reading from the cursor is not exactly the omitted lines")
	}
}

// When the shown text's length changed before the cut (a value masked with
// different text), there is no exact first omitted byte: the cursor is the
// last point where shown text and captured bytes agree, and it is labelled.
func TestShownPrefixAfterALengthChangingMaskIsARestartPoint(t *testing.T) {
	raw := "token sk-0123456789abcdef here\nline two\nline three\n"
	shown := "token <redacted> here\nline two\nline three\n"
	prefix := strings.Index(shown, "line three")
	at, exact := rawOffsetOfShownPrefix(raw, shown, prefix)
	if exact || at != int64(strings.Index(raw, "sk-")) {
		t.Fatalf("got %d exact=%v, want restart at %d", at, exact, strings.Index(raw, "sk-"))
	}
	if at, exact := rawOffsetOfShownPrefix(raw, shown, 3); !exact || at != 3 {
		t.Fatalf("a cut before the mask is exact: got %d exact=%v", at, exact)
	}
	route := outputRoute{Cursor: 6, StdoutCursor: new(int64(6)), Restart: []seam.JobOutputSource{seam.JobStdout}}
	if action := route.readAction(seam.JobTarget{JobID: "job"}); !strings.Contains(action, "stdout's cursor 6 is a restart point") {
		t.Fatalf("restart not labelled: %s", action)
	}
}

// Reported by Dot on PR #49 at ec0688d: a long line is previewed by byte
// count, so a character on the head or tail cut was split; the preview ended
// in U+FFFD and the exact cursor started on a continuation byte. Both cuts
// now fall on character boundaries, and the cursor is where the head stops.
func TestLongLinePreviewCutsOnCharactersAndTheCursorFollowsTheHead(t *testing.T) {
	const cut = (maxOutputBytes - 512) / 2
	text := strings.Repeat("a", cut-1) + "é" + strings.Repeat("b", 20000) + "é" + strings.Repeat("c", cut-1) + "\n"
	service := retainedCommand(t, func(capture seam.JobOutputCapture) { capture.Offer(seam.JobStdout, []byte(text)) })
	ctx := fullTierContext()
	encoded, err := runForeground(ctx, service, service, seam.JobProducer{}, seam.JobParent{}, tools.ToolCall{ID: "call-1"}, Params{Command: "long"}, Prepared{}, &memoryRetainer{})
	if err != nil {
		t.Fatal(err)
	}
	var result ForegroundResult
	if err := json.Unmarshal([]byte(encoded.Content), &result); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(result.Stdout, utf8.RuneError) {
		t.Fatalf("preview split a character: %q ... %q", result.Stdout[cut-8:cut+8], result.Stdout[len(result.Stdout)-cut-8:len(result.Stdout)-cut+8])
	}
	marker := strings.Index(result.Stdout, "\n\n--- OUTPUT_TRUNCATED")
	head := result.Stdout[:marker]
	if result.StdoutOmittedCursor == nil || *result.StdoutOmittedCursor != int64(len(head)) || !utf8.RuneStart(text[*result.StdoutOmittedCursor]) {
		t.Fatalf("cursor %v is not where the %d-byte head stops on a character", result.StdoutOmittedCursor, len(head))
	}
	if rest := pageStream(t, ctx, service, service.job.JobTarget, *result.StdoutOmittedCursor, seam.JobStdout); head+rest != text {
		t.Fatalf("head (%d bytes) and paged rest (%d bytes) are not the output (%d bytes)", len(head), len(rest), len(text))
	}
}
