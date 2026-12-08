package ms365mcp

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"os"
	"path/filepath"
	"testing"
)

func TestReviewedPresetPathAcceptsAliasButNotSeparateLocation(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	for _, path := range []string{first, second} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(first, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if !reviewedPathEqual(alias, first) || reviewedPathEqual(alias, second) || reviewedPathEqual(first, filepath.Join(dir, "missing")) {
		t.Fatal("canonical preset path identity failed")
	}
	for _, path := range []string{first, alias} {
		if err := os.WriteFile(filepath.Join(path, "test.js"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !reviewedPathEqual(filepath.Join(first, "test.js"), filepath.Join(alias, "test.js")) {
		t.Fatal("canonical preset entry mismatch through alias")
	}
}

func TestReviewedAccountReportRefusalDoesNotExposeProbeOutput(t *testing.T) {
	for _, raw := range []string{
		`token secret fixture`,
		`{"accounts":[{"id":"good.home","username":"owner@example.test"}]} trailing secret fixture`,
		`{"accounts":[{"id":"good.home","username":"owner@example.test","selected":true},{"id":"other.home","username":"other@example.test","selected":true}]}`,
		`{"accounts":[{"id":"invalid secret fixture","username":"owner@example.test"}]}`,
		`{"accounts":[{"id":"same.home","username":"first@example.test"},{"id":"same.home","username":"owner@example.test","selected":true}]}`,
		`{"accounts":[{"id":"other.home","username":"owner.home"},{"id":"owner.home","username":"owner@example.test","selected":true}]}`,
	} {
		_, err := decodeSendAccount(raw)
		if err == nil || err.Error() != errSendNotReviewed.Error() {
			t.Fatalf("unsafe success or refusal: %v", err)
		}
	}
}

func TestReviewedPresetMatchesCanonicalEntry(t *testing.T) {
	base := t.TempDir()
	layout := NewLayout(filepath.Join(base, "app"))
	if err := os.MkdirAll(filepath.Dir(layout.Entry()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.Entry(), []byte("// fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(filepath.Dir(layout.Entry()), alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	route := reviewedPresetSend(layout, "send-mail", nil)
	config := seam.MCPServerConfig{Transport: seam.MCPTransportStdio, Arguments: []string{filepath.Join(alias, filepath.Base(layout.Entry()))}}
	if !route.MatchesConfig(config) {
		t.Fatal("canonical alias did not match the actual preset entry")
	}
	config.Transport = "streamable-http"
	if route.MatchesConfig(config) {
		t.Fatal("HTTP launch matched stdio preset")
	}
}

func TestReviewedPresetCacheAliasStillRequiresTheSameFilename(t *testing.T) {
	base := t.TempDir()
	auth := filepath.Join(base, "auth")
	if err := os.Mkdir(auth, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(auth, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	key := "MS365_MCP_SELECTED_ACCOUNT_PATH"
	expect := map[string]string{key: filepath.Join(auth, ".selected-account.json")}
	actual := map[string]string{key: filepath.Join(alias, ".selected-account.json")}
	if !reviewedSendEnvEqual(expect, actual) {
		t.Fatal("alias to correct absent optional file was refused")
	}
	actual[key] = filepath.Join(alias, ".other-account.json")
	if reviewedSendEnvEqual(expect, actual) {
		t.Fatal("different file authorized by parent alone")
	}
	actual[key] = ".selected-account.json"
	if reviewedSendEnvEqual(expect, actual) {
		t.Fatal("accepted relative cache path")
	}
}
