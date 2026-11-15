package settingsfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestNullSettingsFailWithoutMutation(t *testing.T) {
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := New(files, nil)
	if err := os.WriteFile(filepath.Join(root, Path), []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteSections(map[string]any{"config": map[string]bool{"on": true}, "credentials": map[string]any{}}); err == nil {
		t.Fatal("null root accepted")
	}
	raw, err := os.ReadFile(filepath.Join(root, Path))
	if err != nil || string(raw) != "null" {
		t.Fatal("rejected document changed")
	}
}

func TestNullSectionOverlayAndMapRead(t *testing.T) {
	got, found, err := overlay([]byte("null"), []byte(`{"value":1}`))
	if err != nil || !found || string(got) != `{"value":1}` {
		t.Fatalf("object over null: %s %v", got, err)
	}
	got, _, err = overlay([]byte(`{"value":1}`), []byte("null"))
	if err != nil || string(got) != "null" {
		t.Fatal("null did not replace object")
	}
	out := map[string]int{}
	if _, err := decodeSection(got, "fixture-map", &out); err == nil {
		t.Fatal("null decoded into a writable map")
	}
}

func TestJoinedEncodingFailurePreservesBothSections(t *testing.T) {
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := New(files, nil)
	if err := f.WriteSections(map[string]any{"config": 1, "credentials": 2}); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteSections(map[string]any{"config": 3, "credentials": make(chan int)}); err == nil {
		t.Fatal("invalid section encoded")
	}
	for section, want := range map[string]int{"config": 1, "credentials": 2} {
		var got int
		if _, err := f.ReadStored(section, &got); err != nil || got != want {
			t.Fatalf("%s changed: %d %v", section, got, err)
		}
	}
}
