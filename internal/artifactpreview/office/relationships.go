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

// parseRelationships records external targets as metadata only. No URL is ever opened.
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
	out := make(map[string]relationship, len(doc.Items))
	for _, r := range doc.Items {
		if r.ID == "" || r.Target == "" {
			continue
		}
		if r.Mode != "External" {
			if strings.Contains(r.Target, "://") || strings.HasPrefix(r.Target, "//") {
				return nil, previewError(ErrArchiveInvalid, fmt.Errorf("internal relationship has a remote target"))
			}
			clean := path.Clean(strings.ReplaceAll(r.Target, "\\", "/"))
			if clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
				return nil, previewError(ErrArchiveInvalid, fmt.Errorf("relationship escapes package"))
			}
			r.Target = clean
		}
		out[r.ID] = r
	}
	return out, nil
}

func resolvePart(base, target string) string {
	if strings.HasPrefix(target, "/") {
		return path.Clean(strings.TrimPrefix(target, "/"))
	}
	return path.Clean(path.Join(path.Dir(base), target))
}
