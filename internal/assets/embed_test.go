package assets

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

// TestBundleStateCoherent accepts BOTH legitimate embed states: a clean
// checkout embeds only PLACEHOLDER.txt, while a tree that has run
// tools/build.ps1 embeds the real bundle beside the marker (the script
// intentionally leaves internal/assets/dist populated). The original leaf
// test asserted the placeholder-only state, which made `go test ./...` fail
// on every built tree; the wave-2 join reconciled it to assert coherence
// instead. Placeholder-detection itself stays pinned by TestIsPlaceholder,
// which uses deterministic in-memory trees.
func TestBundleStateCoherent(t *testing.T) {
	entries, err := fs.ReadDir(Bundle(), ".")
	if err != nil {
		t.Fatalf("read embedded bundle: %v", err)
	}
	if IsPlaceholder(Bundle()) {
		if len(entries) != 1 || entries[0].Name() != "PLACEHOLDER.txt" || entries[0].IsDir() {
			t.Fatalf("Bundle() entries = %#v, want one file named PLACEHOLDER.txt", entries)
		}
		return
	}
	for _, entry := range entries {
		if entry.Name() == "index.html" && !entry.IsDir() {
			return
		}
	}
	t.Fatalf("Bundle() is not the placeholder but has no index.html: %#v", entries)
}

func TestIsPlaceholder(t *testing.T) {
	tests := []struct {
		name string
		fsys fstest.MapFS
		want bool
	}{
		{
			name: "placeholder-only",
			fsys: fstest.MapFS{"PLACEHOLDER.txt": &fstest.MapFile{}},
			want: true,
		},
		{
			name: "frontend-index",
			fsys: fstest.MapFS{"index.html": &fstest.MapFile{}},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsPlaceholder(tt.fsys); got != tt.want {
				t.Fatalf("IsPlaceholder() = %v, want %v", got, tt.want)
			}
		})
	}
}
