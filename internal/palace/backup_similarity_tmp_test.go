package palace

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupExcludesOnlySimilarityTemporaryDirectory(t *testing.T) {
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	deny := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("network forbidden in backup fixture")
	}}
	http.DefaultTransport = deny
	http.DefaultClient = &http.Client{Transport: deny}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })

	root := t.TempDir()
	store, err := Open(context.Background(), root, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	temporary := filepath.Join(root, similarityTemporaryDirName)
	other := filepath.Join(root, similarityTemporaryDirName+"-other")
	for _, dir := range []string{temporary, other} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "data"), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := store.Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(result.Path, similarityTemporaryDirName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("similarity temporary data must be omitted: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(result.Path, similarityTemporaryDirName+"-other", "data")); err != nil || string(data) != "fixture" {
		t.Fatalf("other Palace data must be preserved: %q, %v", data, err)
	}
}
