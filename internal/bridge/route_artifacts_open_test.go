package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

func (h *artifactHarness) open(schema string, id string, version int) seam.ArtifactsOpenReply {
	var r seam.ArtifactsOpenReply
	h.call(KindCommand, schema, seam.ArtifactsOpenCommand{ID: id, Version: version}, &r)
	return r
}

func TestArtifactsOpenExternalWritesTheFileAndLaunchesIt(t *testing.T) {
	h := newArtifactHarness(t)
	body := fixturePDF(2)
	rc := h.seed("conv-1", "pdf", "application/pdf", "Quarterly report.pdf", "Q report", body)
	r := h.open(seam.SchemaArtifactsOpenExternal, rc.ID, 1)
	want := filepath.Join(h.root, "artifact-open", rc.ID+"-v1", "Quarterly report.pdf")
	if !r.OK || r.Path != want || r.FileName != "Quarterly report.pdf" {
		t.Fatalf("open: %+v (want %s)", r, want)
	}
	got, err := os.ReadFile(want)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("written file differs from the stored bytes: %v", err)
	}
	if calls := h.launcher.snapshot(); len(calls) != 1 || calls[0] != (launchCall{"open", want}) {
		t.Fatalf("launcher calls: %+v", calls)
	}
	// Opening again reuses the verified file instead of rewriting it, which
	// matters on Windows where the first launch may hold it open.
	again := h.open(seam.SchemaArtifactsOpenExternal, rc.ID, 0)
	if !again.OK || again.Version != 1 {
		t.Fatalf("second open: %+v", again)
	}
	recs := h.logs.find(slog.LevelInfo, "artifact open_external")
	if len(recs) != 2 || recs[0].attrs["receipt"] != true || recs[0].attrs["id"] != rc.ID || recs[0].attrs["family"] != "pdf" ||
		recs[0].attrs["version"] != int64(1) || recs[0].attrs["reused_file"] != false || recs[1].attrs["reused_file"] != true {
		t.Fatalf("INFO receipts: %+v", recs)
	}
	for _, r := range recs {
		if _, has := r.attrs["content"]; has {
			t.Fatal("receipt must never carry content")
		}
	}

	rev := h.open(seam.SchemaArtifactsReveal, rc.ID, 1)
	if !rev.OK || rev.Path != want {
		t.Fatalf("reveal: %+v", rev)
	}
	if calls := h.launcher.snapshot(); len(calls) != 3 || calls[2] != (launchCall{"reveal", want}) {
		t.Fatalf("reveal did not reach the launcher: %+v", calls)
	}
	if n := len(h.logs.find(slog.LevelInfo, "artifact reveal")); n != 1 {
		t.Fatalf("reveal receipt count = %d", n)
	}
}

// The filename comes from an agent. Whatever it says, the file lands as one
// plain name inside artifact-open/<id>-v<n>/.
func TestArtifactsOpenExternalSanitizesHostileFilenames(t *testing.T) {
	h := newArtifactHarness(t)
	cases := []struct{ in, want string }{
		{`..\..\..\Windows\evil.txt`, "evil.txt"},
		{"../../outside.txt", "outside.txt"},
		{"CON.txt", "_CON.txt"},
		{"NUL.md", "_NUL.md"},
		{"com3.log", "_com3.log"},
		{"invoice\u202Etxt.pdf", "invoicetxt.pdf"},
		{"notes.txt . . ", "notes.txt"},
	}
	for _, c := range cases {
		rc := h.seed("conv-1", "text", "text/plain", c.in, "hostile", []byte("payload for "+c.in))
		r := h.open(seam.SchemaArtifactsOpenExternal, rc.ID, 1)
		dir := filepath.Join(h.root, "artifact-open", rc.ID+"-v1")
		if !r.OK || r.Failure != nil || r.FileName != c.want || r.Path != filepath.Join(dir, c.want) {
			t.Fatalf("%q: %+v (want name %q)", c.in, r, c.want)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != c.want {
			t.Fatalf("%q: folder holds %v (%v)", c.in, entries, err)
		}
	}
	// Nothing was written outside artifact-open.
	filepath.WalkDir(h.root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, "evil.txt") && !strings.Contains(path, "artifact-open") {
			t.Errorf("file written outside artifact-open: %s", path)
		}
		return nil
	})
}

// A file the system would run is never launched from the panel; it can still
// be revealed and downloaded as bytes.
func TestArtifactsOpenExternalRefusesLaunchableTypes(t *testing.T) {
	h := newArtifactHarness(t)
	rc := h.seed("conv-1", "file", "application/octet-stream", "setup.exe", "Installer", []byte("MZ-not-really"))
	r := h.open(seam.SchemaArtifactsOpenExternal, rc.ID, 1)
	if r.OK || r.Failure == nil || r.Failure.Code != "ERR-ARTIFACT-OPEN-BLOCKED" || len(h.launcher.snapshot()) != 0 {
		t.Fatalf("exe opened: %+v launches=%v", r, h.launcher.snapshot())
	}
	if _, err := os.Stat(filepath.Join(h.root, "artifact-open", rc.ID+"-v1", "setup.exe")); err == nil {
		t.Fatal("a refused launch must not leave the file behind")
	}
	if recs := h.logs.find(slog.LevelInfo, "artifact open_external refused"); len(recs) != 1 || recs[0].attrs["receipt"] != true || recs[0].attrs["code"] != "ERR-ARTIFACT-OPEN-BLOCKED" {
		t.Fatalf("refusal receipt: %+v", recs)
	}
	if rev := h.open(seam.SchemaArtifactsReveal, rc.ID, 1); !rev.OK {
		t.Fatalf("reveal of a blocked type must still work: %+v", rev)
	}
	disguised := h.seed("conv-1", "file", "application/octet-stream", "report\u202Egnp.exe", "RTLO", []byte("x"))
	if r := h.open(seam.SchemaArtifactsOpenExternal, disguised.ID, 1); r.OK || r.Failure == nil || r.Failure.Code != "ERR-ARTIFACT-OPEN-BLOCKED" {
		t.Fatalf("bidi-disguised exe: %+v", r)
	}
}

// The agent chooses a "file" artifact's name, so the launch rule is an allowlist: types the OS would run that no list
// of bad extensions could keep complete (found by probing: rdp, msc, iso, jnlp, ...) and names with no or a doubled
// extension are refused too.
func TestArtifactsOpenExternalRefusesEverythingOutsideTheAllowlist(t *testing.T) {
	h := newArtifactHarness(t)
	for _, name := range []string{"x.rdp", "x.msc", "x.iso", "x.jnlp", "x.xbap", "x.settingcontent-ms", "x.library-ms", "x.slk", "x.iqy", "x.xlam", "x.vhd", "x.cab", "report.pdf.exe", "README"} {
		rc := h.seed("conv-1", "file", "application/octet-stream", name, "probe", []byte("x"))
		if r := h.open(seam.SchemaArtifactsOpenExternal, rc.ID, 1); r.OK || r.Failure == nil || r.Failure.Code != "ERR-ARTIFACT-OPEN-BLOCKED" {
			t.Errorf("%s must not launch: %+v", name, r)
		}
	}
	if n := len(h.launcher.snapshot()); n != 0 {
		t.Fatalf("%d launches for refused names", n)
	}
}

func TestArtifactsOpenFailuresAreTypedAndMissingBytesNeverLaunch(t *testing.T) {
	h := newArtifactHarness(t)
	if r := h.open(seam.SchemaArtifactsOpenExternal, strings.Repeat("c", 32), 1); r.OK || r.Failure == nil || r.Failure.Code != "ERR-ARTIFACT-NOT-FOUND" {
		t.Fatalf("unknown id: %+v", r)
	}
	if r := h.open(seam.SchemaArtifactsOpenExternal, "../../etc", 1); r.OK || r.Failure == nil || r.Failure.Code != "ERR-ARTIFACT-INVALID" {
		t.Fatalf("traversal id: %+v", r)
	}
	rc := h.seed("conv-1", "text", "text/plain", "a.txt", "A", []byte("bytes"))
	os.Remove(filepath.Join(h.root, "objects", "sha256", rc.Digest[:2], rc.Digest[2:4], rc.Digest))
	r := h.open(seam.SchemaArtifactsOpenExternal, rc.ID, 1)
	if r.OK || r.Failure == nil || r.Failure.Code != "ERR-ARTIFACT-OBJECT-MISSING" || len(h.launcher.snapshot()) != 0 {
		t.Fatalf("missing object: %+v", r)
	}
	if n := len(h.logs.find(slog.LevelWarn, "artifact open_external could not write file")); n != 1 {
		t.Fatalf("a write failure is actionable and must WARN once, got %d", n)
	}
}

// open_external and reveal are operator-initiated: a phone viewer is refused,
// and neither schema nor method is reachable through the artifact agent tool.
func TestArtifactsOpenIsOperatorOnly(t *testing.T) {
	h := newArtifactHarness(t)
	rc := h.seed("conv-1", "text", "text/plain", "a.txt", "A", []byte("bytes"))
	h.deps.SurfaceKind = "phone"
	for _, schema := range []string{seam.SchemaArtifactsOpenExternal, seam.SchemaArtifactsReveal} {
		n := len(h.page.snapshot())
		h.router.handle(string(KindCommand), rawEnvelope(t, schema, "phone-"+schema, seam.ArtifactsOpenCommand{ID: rc.ID, Version: 1}), h.deps)
		waitForPosts(t, h.page, n+1)
		raw, _ := json.Marshal(h.page.snapshot()[n].payload)
		if !strings.Contains(string(raw), SchemaBridgeError) {
			t.Fatalf("%s from a phone viewer must be refused, got %s", schema, raw)
		}
	}
	if len(h.launcher.snapshot()) != 0 {
		t.Fatalf("phone viewer launched something: %+v", h.launcher.snapshot())
	}

	var def struct {
		Properties struct {
			Action struct {
				Enum []string `json:"enum"`
			} `json:"action"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(artifact.Definition().InputSchema, &def); err != nil {
		t.Fatal(err)
	}
	for _, action := range def.Properties.Action.Enum {
		if strings.Contains(action, "open") || strings.Contains(action, "reveal") {
			t.Fatalf("artifact tool advertises %q", action)
		}
	}
	handler := artifact.Handler(h.store)
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}, StandingAgentID: "agent", OperationID: "op",
		ConversationTarget: seam.ConversationCoordinate{ConversationID: "conv-1"}})
	for _, action := range []string{"open_external", "reveal", "open"} {
		_, err := handler(ctx, tools.ToolCall{Arguments: json.RawMessage(`{"action":"` + action + `","id":"` + rc.ID + `"}`)})
		if err == nil {
			t.Fatalf("artifact tool accepted action %q", action)
		}
	}
	if len(h.launcher.snapshot()) != 0 {
		t.Fatalf("the agent tool launched something: %+v", h.launcher.snapshot())
	}
}
