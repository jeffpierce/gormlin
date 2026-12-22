package runartifacts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestProjectArtifactPublishReadBoundary(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	credentialDir := filepath.Join(root, ".codex")
	if err := os.MkdirAll(credentialDir, 0o700); err != nil {
		t.Fatal(err)
	}
	credential := filepath.Join(credentialDir, "auth.json")
	if err := os.WriteFile(credential, []byte("credential"), 0o600); err != nil {
		t.Fatal(err)
	}
	ordinary := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(ordinary, []byte("ordinary project file"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := t.TempDir()
	t.Setenv("HOME", profile)
	t.Setenv("USERPROFILE", profile)
	key := filepath.Join(profile, ".ssh", "id_test")
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(key, filepath.Join(root, "linked.txt")); err != nil {
		t.Fatal(err)
	}
	boundary := tools.NewReadBoundary([]string{root}, nil, tools.CredentialSources{CodexHome: credentialDir})
	ctx := tools.WithReadBoundary(context.Background(), boundary)
	store := &Store{objects: objects.Store{Root: filepath.Join(t.TempDir(), "objects")}}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	outsideCredential := filepath.Join(home, ".git-credentials")
	for name, c := range map[string]struct {
		input seam.RunArtifactFileInput
		class string
	}{
		"outside credentials":      {seam.RunArtifactFileInput{Path: outsideCredential, LocationIntent: "outside"}, "cloud_credentials"},
		"project credentials":      {seam.RunArtifactFileInput{Path: ".codex/auth.json", LocationIntent: "workspace"}, "cloud_credentials"},
		"hard link to credentials": {seam.RunArtifactFileInput{Path: "linked.txt", LocationIntent: "workspace"}, "ssh_keys"},
	} {
		t.Run(name, func(t *testing.T) {
			err, logs := withRefusalLog(t, func() error {
				_, err := store.captureFile(ctx, root, c.input)
				return err
			})
			assertProjectReadDenied(t, err)
			for _, field := range []string{"tool read refused by the project read boundary", "read_rule=project_read_credential_location",
				"read_path_class=" + c.class, "read_cause="} {
				if !strings.Contains(logs, field) {
					t.Fatalf("boundary refusal log lacks %q: %s", field, logs)
				}
			}
		})
	}

	item, err := store.captureFile(ctx, root, seam.RunArtifactFileInput{Path: "notes.txt", LocationIntent: "workspace"})
	if err != nil {
		t.Fatalf("ordinary project file was refused: %v", err)
	}
	if item.ref.Digest == "" || item.ref.Size != int64(len("ordinary project file")) {
		t.Fatalf("ordinary project file was not captured: %+v", item.ref)
	}
}

// withRefusalLog runs one refused call with the process logger captured for
// just that call. The refusal logs through the process-wide logger, so an
// empty capture can be a missing log line or another logger put in its place
// meanwhile; it says which.
func withRefusalLog(t *testing.T, call func() error) (error, string) {
	t.Helper()
	var logs bytes.Buffer
	captured, previous := slog.New(slog.NewTextHandler(&logs, nil)), slog.Default()
	slog.SetDefault(captured)
	defer slog.SetDefault(previous)
	err := call()
	if slog.Default() != captured {
		t.Fatal("something else replaced the process logger during the call: the test cannot see the refusal's log")
	}
	return err, logs.String()
}

func assertProjectReadDenied(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), tools.CodeToolTierDenied) {
		t.Fatalf("want ERR-TOOL-TIER-DENIED, got %v", err)
	}
	var evidence interface{ ToolFailureEvidence() *tools.Failure }
	if !errors.As(err, &evidence) {
		t.Fatalf("refusal has no typed tool failure evidence: %T", err)
	}
	failure := evidence.ToolFailureEvidence()
	if failure == nil || failure.ReadRule == "" || failure.ReadPathClass == "" || failure.ReadCause == "" {
		t.Fatalf("refusal omitted read boundary cause fields: %+v", failure)
	}
}

func gitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
}
