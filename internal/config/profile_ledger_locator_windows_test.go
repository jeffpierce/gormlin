//go:build windows

package config_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func TestLocateProfileLedgerReportsBusyOnLockedRootCache(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	canonical := filepath.Join(root, "ledger", "gormlin-ledger.db")
	createLocatedAuthority(t, ctx, root, canonical, log)
	fresh, _, err := config.Seed(config.Flags{DataRoot: root}, log)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(root, "GrShaderCache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cacheFile := filepath.Join(cacheDir, "data_0")
	if err := os.WriteFile(cacheFile, []byte("CEF cache scratch"), 0o600); err != nil {
		t.Fatal(err)
	}
	lockWithoutSharing(t, cacheFile)

	_, err = config.LocateProfileLedger(ctx, root, fresh)
	assertSourceBusy(t, err, cacheFile)
}

func TestLocateProfileLedgerReportsBusyOnLockedAlternateOutsideCache(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	canonical := filepath.Join(root, "ledger", "gormlin-ledger.db")
	createLocatedAuthority(t, ctx, root, canonical, log)
	alternate := filepath.Join(root, "secondary", "authority.db")
	createLocatedAuthority(t, ctx, root, alternate, log)
	fresh, _, err := config.Seed(config.Flags{DataRoot: root}, log)
	if err != nil {
		t.Fatal(err)
	}
	lockWithoutSharing(t, alternate)
	_, err = config.LocateProfileLedger(ctx, root, fresh)
	assertSourceBusy(t, err, alternate)
}

func assertSourceBusy(t *testing.T, err error, lockedPath string) {
	t.Helper()
	var typed seam.TypedError
	if err == nil || !errors.As(err, &typed) || typed.UnderlyingCause.Type != "profile_source_busy" ||
		typed.Message != "The selected source profile is in use. Close applications using it before copying, then try again." {
		t.Fatalf("sharing violation was not returned as the typed busy cause: %v", err)
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "open" || !strings.EqualFold(filepath.Clean(pathErr.Path), filepath.Clean(lockedPath)) {
		t.Fatalf("underlying locked path error was not preserved: err=%v", err)
	}
}

func lockWithoutSharing(t *testing.T, path string) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("lock fixture file: %v", err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(handle) })
}
