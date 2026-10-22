package runartifacts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
)

func TestMaterializedViewPathUsesOnlyDataRootDigestAndFilename(t *testing.T) {
	base := filepath.Join(t.TempDir(), strings.Repeat("x", 28), strings.Repeat("y", 28), strings.Repeat("z", 28))
	digestValue := strings.Repeat("a", 64)
	name := "transcript-12345678-g2.json"
	dir, path, err := retainedViewPath(base, digestValue, name)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != name || filepath.Base(dir) != digestValue || strings.Contains(path, "principal") || strings.Contains(path, "snapshot") {
		t.Fatalf("retained view path contains unrelated identity components: %s", path)
	}
	oldPath := filepath.Join(base, "run-artifacts", "retained", digestValue, strings.Repeat("p", 36), strings.Repeat("r", 36), strings.Repeat("s", 36), strings.Repeat("a", 36), name)
	if len(oldPath)-len(path) < 100 {
		t.Fatalf("identity removal did not materially shorten path: old=%d new=%d", len(oldPath), len(path))
	}
}

func TestMaterializeObjectPreservesVerifiedBytesAtCompactPath(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "data", "objects")
	store := objects.Store{Root: root}
	content := []byte("immutable retained view\n")
	ref, err := store.Put(ctx, content, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	view, err := (&Store{objects: store}).materializeObject(ctx, ref, "shared.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(view)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) || filepath.Base(view) != "shared.txt" {
		t.Fatalf("retained view lost exact content or filename: %s", view)
	}
	if strings.Contains(view, ref.Digest+string(filepath.Separator)+"principal") {
		t.Fatalf("retained view path unexpectedly contains stacked identity: %s", view)
	}
}
