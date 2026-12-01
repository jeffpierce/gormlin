package office

import (
	"encoding/xml"
	"fmt"
	"path"
	"strings"
)

type relationship struct {
	ID     string `xml:"Id,attr"`
	Target string `xml:"Target,attr"`
	Mode   string `xml:"TargetMode,attr"`
	Type   string `xml:"Type,attr"`
}

// parseRelationships records external targets as metadata only. No URL is opened.
// OPC package-relative ../ targets are checked after resolution against the package root.
func parseRelationships(data []byte) (map[string]relationship, error) {
	if err := tokens(data, func(xml.Token) error { return nil }); err != nil {
		return nil, err
	}
	var doc struct {
		Items []relationship `xml:"Relationship"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, previewError(ErrXMLInvalid, err)
	}
	out := map[string]relationship{}
	for _, r := range doc.Items {
		if r.ID == "" || r.Target == "" {
			continue
		}
		if r.Mode != "External" && (strings.Contains(r.Target, "://") || strings.HasPrefix(r.Target, "//")) {
			return nil, previewError(ErrArchiveInvalid, fmt.Errorf("internal relationship has remote target"))
		}
		r.Target = strings.ReplaceAll(r.Target, "\\", "/")
		out[r.ID] = r
	}
	return out, nil
}

func resolvePart(base, target string) string {
	target = strings.TrimPrefix(target, "/")
	resolved := path.Clean(path.Join(path.Dir(base), target))
	if resolved == ".." || strings.HasPrefix(resolved, "../") || path.IsAbs(resolved) {
		return ""
	}
	return resolved
}
