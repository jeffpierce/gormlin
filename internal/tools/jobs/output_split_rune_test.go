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

type splitRunePage struct {
	NextCursor int64 `json:"next_cursor"`
	HasMore    bool  `json:"has_more"`
	Parts      []struct {
		Start  int64   `json:"start"`
		End    int64   `json:"end"`
		Source string  `json:"source"`
		Gap    bool    `json:"gap"`
		Data   []byte  `json:"data_base64"`
		Text   *string `json:"text_utf8"`
	} `json:"parts"`
}

// Reported by Dot on PR #49 at 07704d1: a pipe read can end inside a
// multibyte character, and when the other stream's output lands between the
// two halves they are separate parts. Each half alone is not valid UTF-8, so
// both came back as data_base64 although the stream is valid text. Both
// streams' text must read back exactly, as text, and every part keeps the
// byte range it was captured at.
func TestJobsOutputKeepsACharacterSplitAcrossInterleavedPartsAsText(t *testing.T) {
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
		ToolCallID: "split-rune", ConversationID: "conversation", StandingAgentID: "standing",
		ConfigRevision: seam.ConfigRevisionInt(1),
	}, Command: seam.JobCommand{Executable: "/usr/bin/go"}})
	if err != nil {
		t.Fatal(err)
	}
	capture, err := out.Open(ctx, admitted.Job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	type offered struct {
		source seam.JobOutputSource
		data   []byte
		start  int64
	}
	var offers []offered
	var at int64
	offer := func(source seam.JobOutputSource, data []byte) {
		offers = append(offers, offered{source, data, at})
		at += int64(len(data))
		capture.Offer(source, data)
	}
	want := map[seam.JobOutputSource]*strings.Builder{seam.JobStdout: {}, seam.JobStderr: {}}
	for i := range 40 {
		// "é" is C3 A9, "€" is E2 82 AC: split after the first byte, and
		// after the second, with stderr written in between.
		line := []byte(fmt.Sprintf("step %02d café ok €%d\n", i, i))
		cut := strings.Index(string(line), "é") + 1
		if i%2 == 1 {
			cut = strings.Index(string(line), "€") + 2
		}
		warn := []byte(fmt.Sprintf("warn %02d déjà\n", i))
		offer(seam.JobStdout, line[:cut])
		offer(seam.JobStderr, warn)
		offer(seam.JobStdout, line[cut:])
		want[seam.JobStdout].Write(line)
		want[seam.JobStderr].Write(warn)
	}
	if _, err := capture.Finish(ctx, true); err != nil {
		t.Fatal(err)
	}
	handler := jobtools.Handler(nil, authority, nil)
	for _, maxBytes := range []int{65536, 700} {
		got := map[string]*strings.Builder{"stdout": {}, "stderr": {}}
		cursor := int64(0)
		for pages := 0; ; pages++ {
			if pages > 1000 {
				t.Fatal("pages did not end")
			}
			result, err := handler(ctx, tools.ToolCall{ID: "read", Arguments: json.RawMessage(fmt.Sprintf(
				`{"action":"output","job_id":%q,"job_attempt_id":%q,"cursor":%d,"max_bytes":%d}`, admitted.Job.JobID, admitted.Job.JobAttemptID, cursor, maxBytes))})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(result.Content, "data_base64") {
				t.Fatalf("max_bytes %d: valid UTF-8 split across parts came back as base64: %.400s", maxBytes, result.Content)
			}
			var page splitRunePage
			if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
				t.Fatal(err)
			}
			for _, part := range page.Parts {
				if part.Gap || part.Text == nil {
					t.Fatalf("max_bytes %d: part %d-%d has no text: %.400s", maxBytes, part.Start, part.End, result.Content)
				}
				// Every part keeps a captured byte range: each of its bytes was
				// offered by its own stream at that offset.
				for b := part.Start; b < part.End; b++ {
					owned := false
					for _, o := range offers {
						if string(o.source) == part.Source && b >= o.start && b < o.start+int64(len(o.data)) {
							owned = true
						}
					}
					if !owned {
						t.Fatalf("max_bytes %d: part %s %d-%d holds byte %d that its stream did not write", maxBytes, part.Source, part.Start, part.End, b)
					}
				}
				got[part.Source].WriteString(*part.Text)
			}
			if !page.HasMore {
				break
			}
			cursor = page.NextCursor
		}
		for source, w := range want {
			if got[string(source)].String() != w.String() {
				t.Fatalf("max_bytes %d: %s text does not read back exactly:\n got %q\nwant %q", maxBytes, source, got[string(source)].String()[:120], w.String()[:120])
			}
		}
	}
}

// Reported by Dot on PR #49 at ec0688d: max_bytes may be as small as 1, and
// a page that holds only part of one character cannot be trimmed back to a
// character boundary without being empty, so the part went out as
// data_base64. Two one-byte pages of é came back as two base64 parts. Each
// page now reads ahead just far enough to finish the character it ends in.
func TestTinyPagesReadAheadToFinishACharacter(t *testing.T) {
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
		ToolCallID: "tiny-pages", ConversationID: "conversation", StandingAgentID: "standing",
		ConfigRevision: seam.ConfigRevisionInt(1),
	}, Command: seam.JobCommand{Executable: "/usr/bin/go"}})
	if err != nil {
		t.Fatal(err)
	}
	capture, err := out.Open(ctx, admitted.Job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	const text = "é a€b😀c\n"
	capture.Offer(seam.JobStdout, []byte(text))
	if _, err := capture.Finish(ctx, true); err != nil {
		t.Fatal(err)
	}
	handler := jobtools.Handler(nil, authority, nil)
	for _, maxBytes := range []int{1, 2, 3} {
		var got strings.Builder
		cursor := int64(0)
		for pages := 0; ; pages++ {
			if pages > 100 {
				t.Fatalf("max_bytes %d: pages did not end", maxBytes)
			}
			result, err := handler(ctx, tools.ToolCall{ID: "read", Arguments: json.RawMessage(fmt.Sprintf(
				`{"action":"output","job_id":%q,"job_attempt_id":%q,"cursor":%d,"max_bytes":%d}`, admitted.Job.JobID, admitted.Job.JobAttemptID, cursor, maxBytes))})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(result.Content, "data_base64") {
				t.Fatalf("max_bytes %d at cursor %d: valid text came back as base64: %.300s", maxBytes, cursor, result.Content)
			}
			var page splitRunePage
			if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
				t.Fatal(err)
			}
			for _, part := range page.Parts {
				if part.Text != nil {
					got.WriteString(*part.Text)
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
		if got.String() != text {
			t.Fatalf("max_bytes %d: read %q, want %q", maxBytes, got.String(), text)
		}
	}
}
