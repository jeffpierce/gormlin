package webmcp

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

// The Palace discovery index: database "webmcp", one memory per origin whose
// content is the framed site document. Everything in it but the origin and the
// timestamps was written by a page.
const (
	IndexDatabase     = "webmcp"
	indexMemoryType   = "webmcp_site"
	indexDocVersion   = 1
	maxIndexDocBytes  = 256 << 10
	maxIndexTools     = 64
	maxIndexDescUnits = 1024
	maxIndexSchema    = 4 << 10
	maxIndexPages     = 8
	maxIndexOrigin    = 900
	indexSource       = "webmcp.discovery"
	indexSubject      = "webmcp site "
)

type siteDoc struct {
	V         int        `json:"v"`
	Origin    string     `json:"origin"`
	FirstSeen string     `json:"first_seen"`
	LastSeen  string     `json:"last_seen"`
	Tools     []siteTool `json:"tools"`
}

type siteTool struct {
	Name          string                     `json:"name"`
	Title         string                     `json:"title,omitempty"`
	Description   string                     `json:"description"`
	InputSchema   json.RawMessage            `json:"input_schema,omitempty"`
	SchemaOmitted bool                       `json:"input_schema_omitted,omitempty"`
	Annotations   seam.WebMCPToolAnnotations `json:"annotations"`
	Kind          seam.WebMCPToolKind        `json:"kind"`
	Autosubmit    bool                       `json:"autosubmit,omitempty"`
	Digest        string                     `json:"digest"`
	FirstSeen     string                     `json:"first_seen"`
	LastSeen      string                     `json:"last_seen"`
	SeenCount     int                        `json:"seen_count"`
	Pages         []string                   `json:"pages"`
}

// mergeSite folds this visit's tools into the stored document. A tool absent
// from the visit keeps its old last_seen rather than being deleted.
func mergeSite(old *siteDoc, origin, path string, recs []toolRec, now time.Time) *siteDoc {
	stamp := now.UTC().Format(time.RFC3339)
	doc := &siteDoc{V: indexDocVersion, Origin: origin, FirstSeen: stamp, LastSeen: stamp}
	byName := map[string]siteTool{}
	if old != nil {
		doc.FirstSeen = old.FirstSeen
		for _, t := range old.Tools {
			byName[t.Name] = t
		}
	}
	for _, rec := range recs {
		t, seen := byName[rec.tool.Name]
		if !seen {
			t.FirstSeen = stamp
		}
		t.Name, t.Annotations, t.Kind, t.Autosubmit, t.Digest = rec.tool.Name, rec.tool.Annotations, rec.tool.Kind, rec.tool.Autosubmit, rec.digest
		t.Title, _ = clipUnits(rec.tool.Title, seam.WebMCPMaxToolTitleUnits)
		t.Description, _ = clipUnits(rec.tool.Description, maxIndexDescUnits)
		t.InputSchema, t.SchemaOmitted = nil, false
		if schema, err := canonicalJSON(rec.tool.InputSchema); err == nil && len(schema) <= maxIndexSchema {
			t.InputSchema = schema
		} else {
			t.SchemaOmitted = true
		}
		t.LastSeen, t.SeenCount = stamp, t.SeenCount+1
		t.Pages = recentPages(t.Pages, path)
		byName[rec.tool.Name] = t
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

// recentPages puts path first, removes its older copy and keeps the newest 8.
func recentPages(pages []string, path string) []string {
	out := []string{path}
	for _, p := range pages {
		if p != path && len(out) < maxIndexPages {
			out = append(out, p)
		}
	}
	return out
}

var errFrame = errors.New("stored document is not a webmcp frame")

// frameDoc renders the document as framed content, dropping the least recently
// seen tools until it fits 256 KiB. dropped counts them.
func frameDoc(doc *siteDoc) (content string, dropped int, err error) {
	for {
		raw, merr := marshalPlain(doc)
		if merr != nil {
			return "", dropped, merr
		}
		if len(raw) <= maxIndexDocBytes || len(doc.Tools) == 0 {
			frame, ferr := untrustedcontent.Text(indexSource, string(raw))
			return frame.Text, dropped, ferr
		}
		doc.Tools = doc.Tools[:len(doc.Tools)-1]
		dropped++
	}
}

// parseFramed reads a stored document back: the frame is its header, BEGIN
// line, one JSON line and END line, and the nonce on BEGIN must be on END.
func parseFramed(content string) (*siteDoc, error) {
	lines := strings.Split(content, "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "SECURITY FRAME ") {
		return nil, errFrame
	}
	const begin, end = "BEGIN UNTRUSTED CONTENT [frame=", "END UNTRUSTED CONTENT [frame="
	if !strings.HasPrefix(lines[1], begin) || !strings.HasSuffix(lines[1], "]") {
		return nil, errFrame
	}
	nonce := strings.TrimSuffix(strings.TrimPrefix(lines[1], begin), "]")
	if nonce == "" || lines[3] != end+nonce+"]" {
		return nil, errFrame
	}
	var doc siteDoc
	if err := decodeBody(lines[2], &doc); err != nil || doc.V != indexDocVersion {
		return nil, errFrame
	}
	return &doc, nil
}

// siteMemory builds the Palace memory of a site document.
func siteMemory(doc *siteDoc, content string) seam.PalaceMemory {
	keywords := make([]string, 0, len(doc.Tools))
	for _, t := range doc.Tools {
		k, _ := clipBytes(cleanName(t.Name, 128), 128)
		keywords = append(keywords, k)
	}
	tag := "webmcp-origin:" + doc.Origin
	if len(tag) > 240 {
		tag = "webmcp-origin-sha256:" + sha256Hex([]byte(doc.Origin))[7:23]
	}
	return seam.PalaceMemory{MemoryType: indexMemoryType, Subject: indexSubject + doc.Origin, Content: content,
		Keywords: keywords, Tags: []string{"webmcp", tag}}
}
