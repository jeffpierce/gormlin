// Package mcpcatalog shares bounded catalog pagination across host faces.
package mcpcatalog

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	PageTools = 64
	PageBytes = 65536
)

// Page preserves each complete remote descriptor and advances by source index,
// including over an individually oversized descriptor.
func Page(server string, descriptors []seam.MCPRemoteTool, offset int) (seam.MCPCatalogPage, error) {
	if offset < 0 {
		return seam.MCPCatalogPage{}, fmt.Errorf("catalog offset %d is negative", offset)
	}
	page := seam.MCPCatalogPage{Server: server, ToolCount: len(descriptors), Offset: offset, Tools: make([]json.RawMessage, 0, PageTools)}
	cursor := offset
	if cursor > len(descriptors) {
		cursor = len(descriptors)
	}
	for cursor < len(descriptors) && len(page.Tools) < PageTools {
		d := descriptors[cursor]
		encoded, err := json.Marshal(d.Descriptor)
		if len(d.Descriptor) == 0 || err != nil {
			return seam.MCPCatalogPage{}, fmt.Errorf("catalog descriptor %d is not valid JSON", cursor)
		}
		cursor++
		// Count the descriptor's actual JSON wire representation, including
		// escaping. Counting source bytes can understate an HTML-heavy schema.
		if len(encoded) > PageBytes {
			page.OmittedCount++
			continue
		}
		if page.CatalogBytes+len(encoded) > PageBytes {
			cursor--
			break
		}
		page.Tools = append(page.Tools, append(json.RawMessage(nil), d.Descriptor...))
		page.CatalogBytes += len(encoded)
	}
	page.ReturnedCount = len(page.Tools)
	page.Truncated = cursor < len(descriptors) || page.OmittedCount > 0
	if cursor < len(descriptors) {
		next := cursor
		page.NextOffset = &next
	}
	return page, nil
}
