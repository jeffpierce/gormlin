package jobs_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

type edgePart struct {
	Start    int64   `json:"start"`
	End      int64   `json:"end"`
	Source   string  `json:"source"`
	Gap      bool    `json:"gap"`
	Data     []byte  `json:"data_base64"`
	Text     *string `json:"text_utf8"`
	Fragment string  `json:"utf8_fragment"`
}

type edgePage struct {
	NextCursor int64      `json:"next_cursor"`
	HasMore    bool       `json:"has_more"`
	Parts      []edgePart `json:"parts"`
}

type edgeOffer struct {
	source seam.JobOutputSource
	data   string
}

// capturedJob offers each write in order to a real job capture, finishes it,
// and returns a reader that calls the real jobs tool's output action.
func capturedJob(t *testing.T, offers []edgeOffer) func(cursor int64, maxBytes int) (edgePage, string) {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.CloseWithin(ctx)
	})
	ctx := acceptedContext("local-gui")
	repo := jobs.NewStore(h, nil)
	out := joboutput.NewStore(h, objects.Store{}, repo, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "owner"}
	authority, err := jobcontrol.New(jobcontrol.Options{Store: repo, OutputStore: out, Launcher: unusedLauncher{}, Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := repo.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{
		Kind: "agent", PrincipalID: "principal", HostID: "host", OperationID: "operation",
		ToolCallID: "edge-fragment", ConversationID: "conversation", StandingAgentID: "standing",
		ConfigRevision: seam.ConfigRevisionInt(1),
	}, Command: seam.JobCommand{Executable: "/usr/bin/go"}})
	if err != nil {
		t.Fatal(err)
	}
	capture, err := out.Open(ctx, admitted.Job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range offers {
		capture.Offer(o.source, []byte(o.data))
	}
	if _, err := capture.Finish(ctx, true); err != nil {
		t.Fatal(err)
	}
	handler := jobtools.Handler(nil, authority, nil)
	return func(cursor int64, maxBytes int) (edgePage, string) {
		t.Helper()
		result, err := handler(ctx, tools.ToolCall{ID: "read", Arguments: json.RawMessage(fmt.Sprintf(
			`{"action":"output","job_id":%q,"job_attempt_id":%q,"cursor":%d,"max_bytes":%d}`,
			admitted.Job.JobID, admitted.Job.JobAttemptID, cursor, maxBytes))})
		if err != nil {
			t.Fatal(err)
		}
		var page edgePage
		if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
			t.Fatal(err)
		}
		return page, result.Content
	}
}

// Reported by Dot on PR #49 at 4b4a54b: an emoji split across stdout parts,
// an ASCII "x" on stderr between its first two bytes, and its last bytes
// past the 64-byte read-ahead. The stdout fragment's label covered one
// continuous offset range, so stderr's "x" inside it came back as a
// utf8_fragment instead of text. A fragment label belongs only to its own
// stream's bytes: every stderr byte must read back as text.
func TestAFragmentLabelNeverCoversTheOtherStreamsBytes(t *testing.T) {
	filler := strings.Repeat("e", 100) + "\n"
	offers := []edgeOffer{
		{seam.JobStdout, "\xf0"}, {seam.JobStderr, "x"}, {seam.JobStdout, "\x9f"},
		{seam.JobStderr, filler}, {seam.JobStdout, "\x98\x80"},
	}
	read := capturedJob(t, offers)
	wantStderr := "x" + filler
	for _, maxBytes := range []int{1, 2, 3, 4, 5, 8, 64, 65536} {
		got := map[string][]byte{}
		cursor := int64(0)
		for pages := 0; ; pages++ {
			if pages > 400 {
				t.Fatalf("max_bytes %d: pages did not end", maxBytes)
			}
			page, raw := read(cursor, maxBytes)
			for _, part := range page.Parts {
				if part.Gap {
					t.Fatalf("max_bytes %d: unexpected gap: %.300s", maxBytes, raw)
				}
				if part.Start != int64(len(got["stdout"])+len(got["stderr"])) && part.Text == nil {
					t.Fatalf("max_bytes %d: part %s %d-%d skips or repeats bytes: %.300s", maxBytes, part.Source, part.Start, part.End, raw)
				}
				switch {
				case part.Source == "stderr" && (part.Fragment != "" || part.Text == nil):
					t.Fatalf("max_bytes %d: stderr %d-%d is not text (fragment %q): %.400s", maxBytes, part.Start, part.End, part.Fragment, raw)
				case part.Source == "stdout" && part.Text == nil && part.Fragment == "":
					t.Fatalf("max_bytes %d: stdout %d-%d of a valid emoji came back as binary: %.400s", maxBytes, part.Start, part.End, raw)
				case part.Fragment == "possibly_starts_inside_a_character":
					// stdout's earlier bytes are retained, so the read
					// behind the page sees them: the fragment is confirmed.
					t.Fatalf("max_bytes %d: stdout %d-%d left unconfirmed although its preceding bytes are retained: %.400s", maxBytes, part.Start, part.End, raw)
				case part.Text != nil:
					got[part.Source] = append(got[part.Source], *part.Text...)
				default:
					got[part.Source] = append(got[part.Source], part.Data...)
				}
			}
			if !page.HasMore {
				break
			}
			if page.NextCursor <= cursor {
				t.Fatalf("max_bytes %d: cursor did not advance from %d", maxBytes, cursor)
			}
			cursor = page.NextCursor
		}
		if string(got["stderr"]) != wantStderr || string(got["stdout"]) != "😀" {
			t.Fatalf("max_bytes %d: streams do not read back exactly: stdout %q stderr %q", maxBytes, got["stdout"], got["stderr"])
		}
	}
}

// Reported by Dot on PR #49 at 4b4a54b: a stream that starts at offset 0
// with 0x80 then "OK". Nothing precedes offset 0, so 0x80 is not inside a
// character: it is binary, and "OK" stays readable text.
func TestAContinuationByteAtTheStartOfOutputIsBinary(t *testing.T) {
	read := capturedJob(t, []edgeOffer{{seam.JobStdout, "\x80OK"}})
	page, raw := read(0, 65536)
	if len(page.Parts) != 2 {
		t.Fatalf("want [0,1) binary and [1,3) text, got %s", raw)
	}
	bad, ok := page.Parts[0], page.Parts[1]
	if bad.Start != 0 || bad.End != 1 || bad.Fragment != "" || bad.Text != nil || string(bad.Data) != "\x80" {
		t.Fatalf("0x80 at offset 0 is not reported as binary: %s", raw)
	}
	if ok.Start != 1 || ok.End != 3 || ok.Text == nil || *ok.Text != "OK" {
		t.Fatalf(`"OK" is not readable text: %s`, raw)
	}
}

// Reported by Dot on PR #49 at 9bf2171 (gormlin_bugs:636 a): stderr "x"
// first, then stdout 0x80 "OK". Read from cursor 0, stdout has no earlier
// byte, so its 0x80 at [1,2) is binary, not possibly inside a character.
func TestAStreamsFirstByteIsKnownWhenThatStreamHasNoEarlierByte(t *testing.T) {
	read := capturedJob(t, []edgeOffer{{seam.JobStderr, "x"}, {seam.JobStdout, "\x80OK"}})
	page, raw := read(0, 65536)
	var got []string
	for _, part := range page.Parts {
		switch {
		case part.Fragment != "":
			got = append(got, fmt.Sprintf("%s %d-%d fragment %s", part.Source, part.Start, part.End, part.Fragment))
		case part.Text != nil:
			got = append(got, fmt.Sprintf("%s %d-%d text %q", part.Source, part.Start, part.End, *part.Text))
		default:
			got = append(got, fmt.Sprintf("%s %d-%d binary", part.Source, part.Start, part.End))
		}
	}
	want := `stderr 0-1 text "x"; stdout 1-2 binary; stdout 2-4 text "OK"`
	if strings.Join(got, "; ") != want {
		t.Fatalf("parts:\n got %s\nwant %s\n%s", strings.Join(got, "; "), want, raw)
	}
}

// Reported by Dot on PR #49 at 9bf2171 (gormlin_bugs:636 b): a finished
// capture of just F0 9F. From cursor 0 both bytes are binary, since the
// character never finished; reading from cursor 1 must say the same about
// 9F instead of starts_inside_a_character.
func TestAnUnfinishedCharacterInCompleteOutputIsBinaryFromAnyCursor(t *testing.T) {
	read := capturedJob(t, []edgeOffer{{seam.JobStdout, "\xf0\x9f"}})
	for _, cursor := range []int64{0, 1} {
		page, raw := read(cursor, 65536)
		for _, part := range page.Parts {
			if part.Fragment != "" || part.Text != nil {
				t.Fatalf("cursor %d: %d-%d is not binary (fragment %q): %s", cursor, part.Start, part.End, part.Fragment, raw)
			}
		}
		if len(page.Parts) == 0 || page.Parts[len(page.Parts)-1].End != 2 {
			t.Fatalf("cursor %d: page does not cover the capture: %s", cursor, raw)
		}
	}
}
