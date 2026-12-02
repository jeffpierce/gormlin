package palacecontext

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stubCut struct {
	arm  string
	stub seam.PalaceBootstrapStub
}

func testStubArm(boot *seam.PalaceBootstrapResponse, arm string) (*[]seam.PalaceBootstrapStub, string) {
	switch arm {
	case "recent":
		return &boot.Recent, boot.Scope.Personal
	case "sessions":
		return &boot.Sessions, boot.Scope.Sessions
	case "project":
		return &boot.Project, boot.Scope.Project
	case "shared":
		return &boot.Shared, boot.Scope.Shared
	default:
		return &boot.About, boot.Scope.About
	}
}

// missingStubs are the bootstrap's stubs, each database:id counted once in
// wire order, that the envelope did not carry under any arm.
func missingStubs(boot seam.PalaceBootstrapResponse, envelope contextEnvelope) []stubCut {
	sent, seen := map[string]bool{}, map[string]bool{}
	var missing []stubCut
	for _, arm := range []string{"recent", "sessions", "project", "shared", "about"} {
		if envelope.Bootstrap != nil {
			rows, database := testStubArm(envelope.Bootstrap, arm)
			for _, stub := range *rows {
				sent[database+":"+strconv.FormatInt(stub.ID, 10)] = true
			}
		}
	}
	for _, arm := range []string{"recent", "sessions", "project", "shared", "about"} {
		rows, database := testStubArm(&boot, arm)
		for _, stub := range *rows {
			key := database + ":" + strconv.FormatInt(stub.ID, 10)
			if !seen[key] && !sent[key] {
				stub.WrittenBy = nil // the envelope never carries a stub's written_by (jeff:218)
				missing = append(missing, stubCut{arm: arm, stub: stub})
			}
			seen[key] = true
		}
	}
	return missing
}

func fitsWith(t *testing.T, envelope contextEnvelope, add func(*contextEnvelope)) bool {
	t.Helper()
	trial := cloneEnvelope(envelope)
	add(&trial)
	raw, err := json.Marshal(trial)
	if err != nil {
		t.Fatal(err)
	}
	return len(raw) <= seam.PalaceTurnContextBootstrapMaxBytes
}

func fitsWithoutWhiffs(t *testing.T, envelope contextEnvelope, cut stubCut) bool {
	return fitsWith(t, envelope, func(e *contextEnvelope) {
		e.Whiffs = nil
		rows, _ := testStubArm(e.Bootstrap, cut.arm)
		*rows = append(*rows, cut.stub)
	})
}

// w2fix review D1: once the handoff itself was cut, 8827a87e5 had already cut
// every whiff, stub and the previous handoff and never put them back - a
// 20,000 B handoff left the model 1,486 B of roles with ~14.5 KB free (27,000 B now, over the 26 KiB first-turn bound). Now
// every dropped record that fits goes back, and only real cuts are named.
func TestBootstrapTurnRefillsAfterHandoffCut(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	handoff := *boot.Handoff
	handoff.Content = strings.Repeat("x", 27000)
	boot.Handoff = &handoff
	envelope, lines := prepareBootstrapTurn(t, boot, hits)
	if envelope.Bootstrap == nil || envelope.Bootstrap.Handoff != nil {
		t.Fatal("a 27,000 B handoff was sent inside a 26 KiB envelope")
	}
	raw, _ := json.Marshal(envelope)
	missing := missingStubs(boot, envelope)
	t.Logf("sent %d bytes: %d whiffs, previous_handoff=%v, %d stubs missing", len(raw), len(envelope.Whiffs),
		envelope.Bootstrap.PreviousHandoff != nil, len(missing))
	if boot.PreviousHandoff != nil && envelope.Bootstrap.PreviousHandoff == nil {
		t.Fatal("the previous handoff stub was not put back after the handoff went")
	}
	for _, cut := range missing {
		if fitsWith(t, envelope, func(e *contextEnvelope) {
			rows, _ := testStubArm(e.Bootstrap, cut.arm)
			*rows = append(*rows, cut.stub)
		}) {
			t.Fatalf("stub %s:%d fits but was left out", cut.arm, cut.stub.ID)
		}
	}
	sent := map[int64]bool{}
	for _, hit := range envelope.Whiffs {
		sent[hit.MemoryID] = true
	}
	whiffsOut := 0
	for _, hit := range hits {
		if !sent[hit.MemoryID] {
			whiffsOut++
			if fitsWith(t, envelope, func(e *contextEnvelope) { e.Whiffs = append(e.Whiffs, hit) }) {
				t.Fatalf("whiff %s:%d fits but was left out", hit.Database, hit.MemoryID)
			}
		}
	}
	line := logLine(lines, "palace automatic context cut the handoff")
	if line == nil || line["level"] != "ERROR" {
		t.Fatalf("handoff cut not logged at ERROR: %v", line)
	}
	named := strings.Split(line["envelope_cut"].(string), ",")
	if len(named) != 1+whiffsOut+len(missing) {
		t.Fatalf("envelope_cut names %d records, want the handoff, %d whiffs and %d stubs: %v", len(named), whiffsOut, len(missing), named)
	}
}

// w2fix review D3: project and shared both read gormlin, so gormlin:300-302
// were sent twice while prime's recent stubs were cut. Each database:id is
// sent once, under the role cut last (shared; review a2 D3), and the role
// that lost its copy says where it is.
func TestBootstrapStubsSentOnceAcrossRoles(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	envelope, lines := prepareBootstrapTurn(t, boot, hits[:0])
	if envelope.Bootstrap == nil || !slices.Equal(stubIDs(envelope.Bootstrap.Shared), []int64{302, 301, 300}) ||
		!slices.Equal(stubIDs(envelope.Bootstrap.Project), []int64{299, 298, 297}) {
		t.Fatalf("project/shared not deduped into shared: %+v", envelope.Bootstrap)
	}
	notice := ""
	for _, role := range envelope.Bootstrap.Roles {
		if role.Role == "project" {
			notice = role.Notice
		}
	}
	if notice != "entries 302, 301, 300 of gormlin are listed under shared, not repeated here" {
		t.Fatalf("project role does not say its entries are listed under shared: %q", notice)
	}
	prepared := logLine(lines, "palace automatic context prepared")
	want := "project:gormlin:302=shared,project:gormlin:301=shared,project:gormlin:300=shared"
	if prepared == nil || prepared["stubs_deduped"] != want {
		t.Fatalf("prepared line does not name the deduped stubs: %v", prepared)
	}
	t.Logf("no whiffs: context_bytes=%v envelope_cut=%v", prepared["context_bytes"], prepared["envelope_cut"])
}
