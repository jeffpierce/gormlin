package webmcp

import (
	"encoding/json"
	"sort"
	"time"
)

// Identity includes observed paths: revisiting an unchanged tool on a new page
// is discovery evidence too. Timestamps/counts are not the refresh identity.
func pendingDigest(doc *siteDoc) string {
	type identity struct {
		Name, Digest string
		Pages        []string
	}
	rows := make([]identity, 0, len(doc.Tools))
	for _, t := range doc.Tools {
		rows = append(rows, identity{t.Name, t.Digest, t.Pages})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	raw, _ := json.Marshal(rows)
	return sha256Hex(raw)[7:]
}

// Pending observations already use the same bounded document representation
// as persisted history. Merge metadata without losing any admitted page path.
func mergePendingSite(old *siteDoc, site *pendingSite) *siteDoc {
	pending := site.doc
	if pending == nil {
		return mergeSite(old, site.origin, site.path, site.tools, time.Now())
	}
	doc := &siteDoc{V: indexDocVersion, Origin: site.origin, FirstSeen: pending.FirstSeen, LastSeen: pending.LastSeen}
	byName := map[string]siteTool{}
	if old != nil {
		doc.FirstSeen = old.FirstSeen
		for _, t := range old.Tools {
			byName[t.Name] = t
		}
	}
	for _, t := range pending.Tools {
		if previous, ok := byName[t.Name]; ok {
			t.FirstSeen = previous.FirstSeen
			t.SeenCount += previous.SeenCount
			pages := previous.Pages
			for i := len(t.Pages) - 1; i >= 0; i-- {
				pages = recentPages(pages, t.Pages[i])
			}
			t.Pages = pages
		}
		byName[t.Name] = t
	}
	for _, t := range byName {
		doc.Tools = append(doc.Tools, t)
	}
	sort.Slice(doc.Tools, func(i, j int) bool {
		if doc.Tools[i].LastSeen != doc.Tools[j].LastSeen {
			return doc.Tools[i].LastSeen > doc.Tools[j].LastSeen
		}
		return doc.Tools[i].Name < doc.Tools[j].Name
	})
	if len(doc.Tools) > maxIndexTools {
		doc.Tools = doc.Tools[:maxIndexTools]
	}
	return doc
}
