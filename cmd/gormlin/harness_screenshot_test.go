package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func TestHarnessScreenshotPrivateChangeDuringStagingDoesNotSave(t *testing.T) {
	probe := &harnessSecureProbe{}
	state := harnessCaptureState{}
	probe.Set(func() harnessCaptureState { return state })
	check, blocked := probe.beginPrivate()
	if blocked != "" {
		t.Fatalf("initial capture refused: %s", blocked)
	}
	store := &objects.Store{Root: t.TempDir()}
	checks := 0
	ref, err := saveHarnessScreenshot(context.Background(), store, []byte("mock screenshot"), func() error {
		checks++
		if checks == 2 {
			state.privateRevision++
			state.privateChangedTab = "private-fixture"
		}
		tab, cause := check()
		if cause == "" {
			return nil
		}
		if tab != "private-fixture" || cause != "private_agent_access_changed" {
			t.Fatalf("wrong provenance: %q / %q", tab, cause)
		}
		return browsertools.PrivateRefusal("harness_screenshot", true)
	}, nil)
	var typed *browsertools.Error
	if checks != 2 || ref != (objects.Ref{}) ||
		!errors.As(err, &typed) || typed.Code != browsertools.CodePrivateTabAgentRefused {
		t.Fatalf("want typed refusal with no reference, checks=%d ref=%+v err=%v", checks, ref, err)
	}
	if err := filepath.WalkDir(store.Root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			t.Errorf("refused capture retained bytes at %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
