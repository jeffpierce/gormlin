package onboardingworkspace

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func pickerManager(t *testing.T, initial string, pick Picker) *Manager {
	t.Helper()
	m := New(context.Background(), seam.OpaqueID("operator"), func(context.Context) (uint64, workspace.Root, error) {
		return 7, workspace.Root{Path: initial, Source: workspace.SourceLaunchDir}, nil
	}, pick, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(m.Close)
	return m
}

func settledSelection(t *testing.T, m *Manager, id string) seam.WorkspaceSelection {
	t.Helper()
	m.wg.Wait()
	snapshot, err := m.Read(context.Background(), id)
	if err != nil || snapshot.Selection == nil {
		t.Fatalf("read selection %q: snapshot=%+v, error=%v", id, snapshot, err)
	}
	return *snapshot.Selection
}

func TestPickerAcceptsExactNonGitDirectoryAndReplaysReceipt(t *testing.T) {
	initial := t.TempDir()
	path := filepath.Join(initial, "Selected Folder")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	// A valid selected spelling is not rewritten by the non-Git fallback.
	path += string(os.PathSeparator) + "."
	var calls atomic.Int32
	m := pickerManager(t, initial, func(context.Context, string) (string, bool, error) {
		calls.Add(1)
		return path, false, nil
	})
	if _, err := m.Choose(context.Background(), "non-git"); err != nil {
		t.Fatal(err)
	}
	got := settledSelection(t, m, "non-git")
	if got.Status != "selected" || got.Path != path || got.Cause != "" || got.ConfigRevision != 7 {
		t.Fatalf("selected non-Git directory changed or refused: %+v", got)
	}
	replay, err := m.Choose(context.Background(), "non-git")
	if err != nil || replay.Selection == nil || *replay.Selection != got || calls.Load() != 1 {
		t.Fatalf("selection replay opened another picker or changed receipt: %+v, %v, calls=%d", replay, err, calls.Load())
	}
}

func TestPickerNormalizesObservedGitTopLevel(t *testing.T) {
	path, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = path
	output, err := cmd.Output()
	if err != nil {
		t.Skipf("Git working tree unavailable for read-only normalization check: %v", err)
	}
	want := filepath.Clean(filepath.FromSlash(strings.TrimSpace(string(output))))
	if path == want {
		t.Fatal("normalization fixture must start below the Git top level")
	}
	m := pickerManager(t, path, func(context.Context, string) (string, bool, error) { return path, false, nil })
	if _, err := m.Choose(context.Background(), "git"); err != nil {
		t.Fatal(err)
	}
	got := settledSelection(t, m, "git")
	if got.Status != "selected" || got.Path != want || got.Cause != "" {
		t.Fatalf("observed Git top level was not preserved: %+v; want %q", got, want)
	}
}

func TestPickerRejectsInvalidPathsAndRetainsFailedReceipt(t *testing.T) {
	initial := t.TempDir()
	file := filepath.Join(initial, "regular-file")
	if err := os.WriteFile(file, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, cause string }{
		{"relative", "relative-folder", "workspace_path_not_absolute"},
		{"missing", filepath.Join(initial, "missing"), "workspace_path_unavailable"},
		{"file", file, "workspace_path_not_directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			m := pickerManager(t, initial, func(context.Context, string) (string, bool, error) {
				calls.Add(1)
				return tc.path, false, nil
			})
			if _, err := m.Choose(context.Background(), tc.name); err != nil {
				t.Fatal(err)
			}
			got := settledSelection(t, m, tc.name)
			if got.Status != "failed" || got.Path != "" || got.Cause != tc.cause {
				t.Fatalf("invalid selection lost its actual cause: %+v", got)
			}
			replay, err := m.Choose(context.Background(), tc.name)
			if err != nil || replay.Selection == nil || *replay.Selection != got || calls.Load() != 1 {
				t.Fatalf("failed receipt changed on exact replay: %+v, %v, calls=%d", replay, err, calls.Load())
			}
		})
	}
}

func TestPickerCancellationDoesNotSelectReturnedPath(t *testing.T) {
	initial := t.TempDir()
	for _, nativeCancel := range []bool{true, false} {
		name := "host-cancel"
		if nativeCancel {
			name = "native-cancel"
		}
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			m := pickerManager(t, initial, func(ctx context.Context, _ string) (string, bool, error) {
				close(started)
				if !nativeCancel {
					<-ctx.Done()
				}
				return initial, nativeCancel, ctx.Err()
			})
			if _, err := m.Choose(context.Background(), name); err != nil {
				t.Fatal(err)
			}
			<-started
			if !nativeCancel {
				if _, err := m.Cancel(context.Background(), name); err != nil {
					t.Fatal(err)
				}
			}
			got := settledSelection(t, m, name)
			if got.Status != "cancelled" || got.Path != "" || got.Cause != "" {
				t.Fatalf("cancelled picker published a selection: %+v", got)
			}
		})
	}
}
