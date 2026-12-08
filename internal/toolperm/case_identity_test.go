package toolperm

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// On a folder that tells cases apart, "Notes" and "notes" are two folders. A
// deny rule, an Ask rule or a remembered conversation grant on one never
// decides a call on the other, at any tier: the rule matcher proves file
// identity before it accepts a match. On Windows the folder is made
// case-sensitive with fsutil; the test skips where that cannot be done.
func TestRulesAndGrantsOnACaseSensitiveFolderMatchOnlyTheirOwnFolder(t *testing.T) {
	base := filepath.Join(t.TempDir(), "cs")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("fsutil.exe", "file", "setCaseSensitiveInfo", base, "enable").CombinedOutput(); err != nil {
			t.Skipf("cannot make a case-sensitive folder here: %v %s", err, out)
		}
	}
	upper, lower := filepath.Join(base, "Notes"), filepath.Join(base, "notes")
	for _, dir := range []string{upper, lower} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if info1, err1 := os.Stat(upper); err1 == nil {
		if info2, err2 := os.Stat(lower); err2 == nil && os.SameFile(info1, info2) {
			t.Skip("this volume ignores case")
		}
	}
	other := filepath.Join(lower, "a.txt")
	own := filepath.Join(upper, "a.txt")
	call := func(path string) Request {
		return Request{Subjects: SubjectChain("fs", "read", "", ""), Scopes: []string{"path:" + path}, ConversationID: "c1"}
	}
	for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
		rules := []seam.PermissionRule{{Subject: "fs.read", Agent: "*", Scope: "path:" + upper, Level: level}}
		a := &Authority{deps: Deps{Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }},
			log: slog.Default(), grants: map[string]Grant{}}
		if v := a.Evaluate(call(other)); v.Source == "rule" {
			t.Fatalf("%s rule on %s decided a read of %s: %+v", level, upper, other, v)
		}
		if v := a.Evaluate(call(own)); v.Source != "rule" {
			t.Fatalf("%s rule on %s did not decide a read of its own file: %+v", level, upper, v)
		}
	}
	a := &Authority{deps: Deps{Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{}, 1 }},
		log: slog.Default(), grants: map[string]Grant{}}
	if _, err := a.addGrant(call(own), "fs.read", "path:"+upper, nil); err != nil {
		t.Fatal(err)
	}
	if v := a.Evaluate(call(other)); v.Source == "grant" {
		t.Fatalf("a grant on %s allowed a read of %s: %+v", upper, other, v)
	}
	if v := a.Evaluate(call(own)); v.Source != "grant" {
		t.Fatalf("a grant on %s did not cover its own file: %+v", upper, v)
	}
}
