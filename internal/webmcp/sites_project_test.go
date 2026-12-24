package webmcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type sitesPalace struct {
	Palace
	contents []string
}

func (p sitesPalace) QueryMemories(_ context.Context, q seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error) {
	page := seam.PalaceMemoryPage{Total: len(p.contents)}
	for i := q.Offset; i < min(q.Offset+q.Limit, len(p.contents)); i++ {
		page.Memories = append(page.Memories, seam.PalaceMemorySummary{ID: int64(i), MemoryType: indexMemoryType})
	}
	return page, nil
}

func (p sitesPalace) ReadMemory(_ context.Context, _ string, id int64) (seam.PalaceMemory, error) {
	return seam.PalaceMemory{Content: p.contents[id]}, nil
}

// A page indexed in Full access and outside the project is neither shown nor
// counted in Project mode, with no folder rule set.
func TestSitesKeepsToTheProject(t *testing.T) {
	project, other := t.TempDir(), t.TempDir()
	var palace sitesPalace
	var origins []string
	for _, folder := range []string{other, project, other} {
		path := filepath.Join(folder, "page.html")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		origin := "file:///" + strings.TrimPrefix(filepath.ToSlash(path), "/")
		content, _, err := frameDoc(&siteDoc{V: indexDocVersion, Origin: origin})
		if err != nil {
			t.Fatal(err)
		}
		origins, palace.contents = append(origins, origin), append(palace.contents, content)
	}
	s, _ := probeService()
	s.cfg.Palace, s.index = palace, newIndexWriter(s)
	s.index.dbReady = true

	full, err := s.Sites(context.Background(), "", 1)
	if err != nil || len(full.Sites) != 1 || full.Sites[0].Origin != origins[0] || full.Total == nil || *full.Total != 3 {
		t.Fatalf("Full access: %+v, %v", full, err)
	}
	ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{project}, nil, tools.CredentialSources{}))
	for _, limit := range []int{1, 10} {
		got, err := s.Sites(ctx, "", limit)
		if err != nil || len(got.Sites) != 1 || got.Sites[0].Origin != origins[1] || got.Total != nil {
			t.Errorf("Project mode, limit %d: %+v, %v", limit, got, err)
		}
	}
}
