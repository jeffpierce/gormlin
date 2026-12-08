package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

func rawUTF16LE(text string) []byte {
	var out []byte
	for _, unit := range utf16.Encode([]rune(text)) {
		out = append(out, byte(unit), byte(unit>>8))
	}
	return out
}

func TestJobsOutputDecodesDetachedWSLDiagnosticAtRawByteCursors(t *testing.T) {
	// Byte-for-byte reconstruction of the BOM-less pipe diagnostic collected
	// from wsl.exe on Actions job 143129885066 (504 captured bytes).
	const diagnostic = "Windows Subsystem for Linux has no installed distributions.\r\n" +
		"You can resolve this by installing a distribution with the instructions below:\r\n\r\n" +
		"Use 'wsl.exe --list --online' to list available distributions\r\n" +
		"and 'wsl.exe --install <Distro>' to install.\r\n"
	raw := rawUTF16LE(diagnostic)
	if len(raw) != 504 {
		t.Fatal("fixture no longer reproduces the captured bytes")
	}
	ordinary := []byte("normal UTF-8: café\n/etc/apt\x00/etc/apt/sources.list.d\x00")
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.CloseWithin(ctx); err != nil {
			t.Error(err)
		}
	})
	ctx := acceptedContext("local-gui")
	repo := jobs.NewStore(h, nil)
	out := joboutput.NewStore(h, objects.Store{}, repo, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "owner"}
	authority, err := jobcontrol.New(jobcontrol.Options{Store: repo, OutputStore: out, Launcher: unusedLauncher{}, Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	handler := jobtools.Handler(nil, authority, nil)
	for _, tc := range []struct {
		name, executable, requested, resolved string
		decoded                               bool
	}{
		{"runtime", `C:\Windows\System32\wsl.exe`, "wsl", "wsl", true},
		{"direct", `C:\WINDOWS\SYSTEM32\WSL.EXE`, "", "", true},
		{"requested name is not producer", `C:\Tools\other.exe`, "wsl", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			admitted, err := repo.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{
				Kind: "agent", PrincipalID: "principal", HostID: "host", OperationID: "operation",
				ToolCallID: seam.OpaqueID(tc.name), ConversationID: "conversation", StandingAgentID: "standing",
				ConfigRevision: seam.ConfigRevisionInt(1),
			}, Command: seam.JobCommand{Executable: tc.executable, Runtime: tc.requested, ResolvedRuntime: tc.resolved}})
			if err != nil {
				t.Fatal(err)
			}
			capture, err := out.Open(ctx, admitted.Job.JobTarget, owner)
			if err != nil {
				t.Fatal(err)
			}
			// Split a UTF-16 code unit across retained chunks with stdout between.
			capture.Offer(seam.JobStderr, raw[:33])
			capture.Offer(seam.JobStdout, ordinary)
			capture.Offer(seam.JobStderr, raw[33:])
			coverage, err := capture.Finish(ctx, true)
			if err != nil || coverage.RetainedBytes != int64(len(raw)+len(ordinary)) {
				t.Fatalf("capture coverage=%+v, err=%v", coverage, err)
			}
			call := func(action, rangeArgs string) tools.ToolResult {
				t.Helper()
				result, err := handler(ctx, tools.ToolCall{ID: "read", Arguments: json.RawMessage(fmt.Sprintf(
					`{"action":%q,"job_id":%q,"job_attempt_id":%q%s}`, action, admitted.Job.JobID, admitted.Job.JobAttemptID, rangeArgs))})
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			// status only returns coverage (no output bytes).
			status := call("status", "")
			var coverageStatus seam.JobStatus
			if err := json.Unmarshal([]byte(status.Content), &coverageStatus); err != nil || coverageStatus.Output == nil ||
				coverageStatus.Output.RetainedBytes != coverage.RetainedBytes || strings.Contains(status.Content, "text_utf8") {
				t.Fatalf("status changed: %s (%v)", status.Content, err)
			}
			for _, pageSize := range []int{seam.JobOutputQueryBytes, 17} {
				var stdout, stderr, stderrText strings.Builder
				var cursor int64
				for {
					result := call("output", fmt.Sprintf(`,"cursor":%d,"max_bytes":%d`, cursor, pageSize))
					var page struct {
						NextCursor int64 `json:"next_cursor"`
						HasMore    bool  `json:"has_more"`
						Parts      []struct {
							seam.JobOutputPart
							TextUTF8  *string `json:"text_utf8"`
							Projected bool    `json:"windows_text_projected"`
						} `json:"parts"`
					}
					if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
						t.Fatal(err)
					}
					for _, part := range page.Parts {
						if part.Gap || part.Start != cursor || part.End <= part.Start {
							t.Fatalf("offsets changed: part=%+v expected_start=%d", part, cursor)
						}
						cursor = part.End
						// Text travels once, as text_utf8; data_base64 only
						// carries bytes that are not UTF-8 text (here, NULs).
						data := part.Data
						if part.TextUTF8 != nil {
							if len(part.Data) != 0 {
								t.Fatalf("part %d-%d carries both text_utf8 and data_base64", part.Start, part.End)
							}
							data = []byte(*part.TextUTF8)
						}
						switch part.Source {
						case seam.JobStdout:
							stdout.Write(data)
							if part.Projected {
								t.Fatal("ordinary UTF-8/NUL-separated output was projected")
							}
							if bytes.IndexByte(data, 0) < 0 && part.TextUTF8 == nil {
								t.Fatalf("UTF-8 text part %d-%d came only as base64", part.Start, part.End)
							}
						case seam.JobStderr:
							stderr.Write(data)
							if part.Projected && part.TextUTF8 != nil {
								stderrText.WriteString(*part.TextUTF8)
							}
						default:
							t.Fatalf("unexpected source %q", part.Source)
						}
					}
					if cursor != page.NextCursor {
						t.Fatalf("next cursor %d != end %d", page.NextCursor, cursor)
					}
					if !page.HasMore {
						break
					}
				}
				if stdout.String() != string(ordinary) || cursor != coverage.DurableThrough {
					t.Fatalf("stdout or raw extent changed: stdout=%q cursor=%d", stdout.String(), cursor)
				}
				want := string(raw)
				if tc.decoded {
					want = diagnostic
				}
				if stderr.String() != want {
					t.Fatalf("page size %d: stderr=%q, want %q", pageSize, stderr.String(), want)
				}
				if tc.decoded && stderrText.String() != want || !tc.decoded && stderrText.Len() != 0 {
					t.Fatalf("page size %d: display text=%q", pageSize, stderrText.String())
				}
			}
			// A later unprojected/evidence read must be raw, including after the
			// model projection populated the whole-output cache.
			page, err := out.Read(ctx, seam.JobOutputQuery{JobTarget: admitted.Job.JobTarget})
			var retained bytes.Buffer
			for _, part := range page.Parts {
				if part.Source == seam.JobStderr {
					retained.Write(part.Data)
				}
			}
			if err != nil || !bytes.Equal(retained.Bytes(), raw) {
				t.Fatalf("source/evidence output changed: bytes=%d, err=%v", retained.Len(), err)
			}
		})
	}
}

// Observed 2026-12-07 (Jeff): jobs output returned plain UTF-8 command output
// only as data_base64, unreadable in practice, and cut pages mid-line. Every
// UTF-8 part now carries text_utf8 (and no base64), each page with more after
// it ends on a line end, and the pages join back to the exact output.
func TestJobsOutputPagesUTF8AsTextOnLineEnds(t *testing.T) {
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
		ToolCallID: "text-pages", ConversationID: "conversation", StandingAgentID: "standing",
		ConfigRevision: seam.ConfigRevisionInt(1),
	}, Command: seam.JobCommand{Executable: "/usr/bin/go"}})
	if err != nil {
		t.Fatal(err)
	}
	capture, err := out.Open(ctx, admitted.Job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for i := range 200 {
		line := fmt.Sprintf("ok  \tgithub.com/example/pkg%03d\t0.%03ds — résumé\n", i, i)
		want.WriteString(line)
		capture.Offer(seam.JobStdout, []byte(line))
	}
	if _, err := capture.Finish(ctx, true); err != nil {
		t.Fatal(err)
	}
	handler := jobtools.Handler(nil, authority, nil)
	var got strings.Builder
	cursor := int64(0)
	for pages := 0; ; pages++ {
		if pages > 1000 {
			t.Fatal("pages did not end")
		}
		result, err := handler(ctx, tools.ToolCall{ID: "read", Arguments: json.RawMessage(fmt.Sprintf(
			`{"action":"output","job_id":%q,"job_attempt_id":%q,"cursor":%d,"max_bytes":1000}`, admitted.Job.JobID, admitted.Job.JobAttemptID, cursor))})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(result.Content, "data_base64") {
			t.Fatalf("UTF-8 output came as base64: %.200s", result.Content)
		}
		var page struct {
			NextCursor int64 `json:"next_cursor"`
			HasMore    bool  `json:"has_more"`
			Parts      []struct {
				Text *string `json:"text_utf8"`
			} `json:"parts"`
		}
		if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for _, part := range page.Parts {
			if part.Text == nil {
				t.Fatalf("part without text_utf8: %.200s", result.Content)
			}
			text.WriteString(*part.Text)
		}
		if page.HasMore && !strings.HasSuffix(text.String(), "\n") {
			t.Fatalf("page at cursor %d ends mid-line: %q", cursor, text.String()[max(0, text.Len()-40):])
		}
		got.WriteString(text.String())
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if got.String() != want.String() {
		t.Fatalf("paged text (%d bytes) is not the output (%d bytes)", got.Len(), want.Len())
	}
}
