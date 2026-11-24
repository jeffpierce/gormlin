package config

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBrowserDownloadDirectoryPatch(t *testing.T) {
	base := Defaults()
	dir := t.TempDir()
	got, err := applyBrowserGeneral(base, seam.GeneralPatch{BrowserDownloadDirectory: &dir})
	if err != nil || got.BrowserDownloadDirectory != dir {
		t.Fatalf("existing folder: %q, %v", got.BrowserDownloadDirectory, err)
	}
	if view := generalSettings(got); view.BrowserDownloadDirectory != dir || view.BrowserDownloadDefaultDirectory == "" {
		t.Fatalf("view: %+v", view.BrowserDownloadDirectory)
	}
	missing := filepath.Join(dir, "nope")
	var field *FieldError
	if _, err := applyBrowserGeneral(base, seam.GeneralPatch{BrowserDownloadDirectory: &missing}); !errors.As(err, &field) || field.Field != "BrowserDownloadDirectory" {
		t.Fatalf("missing folder accepted: %v", err)
	}
	blank := "  "
	if got, err := applyBrowserGeneral(got, seam.GeneralPatch{BrowserDownloadDirectory: &blank}); err != nil || got.BrowserDownloadDirectory != "" {
		t.Fatalf("blank: %q, %v", got.BrowserDownloadDirectory, err)
	}
	if noGeneralFields(seam.GeneralPatch{BrowserDownloadDirectory: &blank}) {
		t.Fatal("download folder patch read as empty")
	}
}
