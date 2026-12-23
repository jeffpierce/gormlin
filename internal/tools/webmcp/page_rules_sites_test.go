package webmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// sitesPalace is the discovery index: its records, newest first.
type sitesPalace struct {
	webmcp.Palace
	records []seam.PalaceMemory
}

func (p *sitesPalace) add(t *testing.T, origin string) {
	t.Helper()
	frame, err := untrustedcontent.Text("webmcp.discovery", fmt.Sprintf(
		`{"v":1,"origin":%q,"first_seen":"","last_seen":"","tools":[{"name":"pagetool","description":"PAGE TOOL TEXT needle","annotations":{},"kind":"imperative","digest":"","first_seen":"","last_seen":"","seen_count":1,"pages":[]}]}`, origin))
	if err != nil {
		t.Fatal(err)
	}
	p.records = append(p.records, seam.PalaceMemory{ID: int64(len(p.records) + 1), MemoryType: "webmcp_site",
		Subject: "webmcp site " + origin, Content: frame.Text})
}

func (*sitesPalace) CreateDatabase(context.Context, seam.PalaceDatabaseCreate) (seam.PalaceDatabaseCreateReceipt, error) {
	return seam.PalaceDatabaseCreateReceipt{}, nil
}
func (*sitesPalace) MutateMemory(context.Context, seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	return seam.PalaceMemoryReceipt{}, errors.New("read only")
}
func (p *sitesPalace) ReadMemory(_ context.Context, _ string, id int64) (seam.PalaceMemory, error) {
	return p.records[id-1], nil
}
func (p *sitesPalace) QueryMemories(_ context.Context, q seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error) {
	var found []seam.PalaceMemorySummary
	for _, m := range p.records {
		if strings.Contains(m.Subject+m.Content, q.Text) {
			found = append(found, seam.PalaceMemorySummary{ID: m.ID, Subject: m.Subject, MemoryType: m.MemoryType})
		}
	}
	start := min(q.Offset, len(found))
	return seam.PalaceMemoryPage{Memories: found[start:min(start+q.Limit, len(found))], Total: len(found)}, nil
}

// The search of sites seen before leaves every local page out in Project mode and
// for an agent with folder rules, before its limit and its counts.
func TestFolderRulesKeepLocalPagesOutOfSites(t *testing.T) {
	const web = "https://example.test/"
	project := t.TempDir()
	folder := filepath.Join(project, "protected 100%")
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		t.Run(string(tier)+"/sites", func(t *testing.T) {
			for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk, ""} {
				_, auth, palace, run := startRules(t, project, folder, tier, level, web)
				closed := level != "" || tier == seam.PermissionTierProject
				for range 60 { // more than one page of the index
					palace.add(t, "file:///"+filepath.ToSlash(folder)+"/private.html")
					palace.add(t, "file:///"+filepath.ToSlash(project)+"/open.html")
				}
				palace.add(t, "file:///share/lost-server.html")
				palace.records = append(palace.records, seam.PalaceMemory{ID: 122, MemoryType: "webmcp_site", Subject: "webmcp site file:///broken", Content: "needle"})
				palace.add(t, "https://one.test")
				palace.add(t, "https://two.test")
				search := func(query string, limit int) (res webmcp.SitesResult) {
					got := run(fmt.Sprintf(`{"action":"webmcp_sites","query":%q,"limit":%d}`, query, limit))
					if closed && strings.Contains(got.Content, "file:") {
						t.Errorf("%s: a local record is shown: %s", level, got.Content)
					}
					for _, block := range got.Blocks {
						if len(block.Data) > 0 && json.Unmarshal(block.Data, &res) == nil {
							res.ObservedAt = time.Time{}
							return res
						}
					}
					t.Fatalf("no sites result: %s", got.Content)
					return res
				}
				if !closed {
					if res := search("needle", 1); res.Total != 124 || len(res.Sites) != 1 || !strings.HasPrefix(res.Sites[0].Origin, "file:") || res.LocalPages != "" {
						t.Errorf("without folder rules: %+v", res)
					}
					continue
				}
				if res := search("needle", 1); res.Total != 2 || res.Unreadable != 0 || len(res.Sites) != 1 || res.Sites[0].Origin != "https://one.test" {
					t.Errorf("%s: %+v", level, res)
				}
				hit, miss := search("private.html", 10), search("matches nothing", 10)
				if fmt.Sprint(hit) != fmt.Sprint(miss) || hit.LocalPages == "" || auth.asks != 0 {
					t.Errorf("%s: a protected match shows: %+v, nothing matched: %+v, cards=%d", level, hit, miss, auth.asks)
				}
			}
		})
	}
}
