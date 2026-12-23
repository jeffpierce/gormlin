package mcpresult

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Filter the already-scanned object, not its operator copy. Copy members in
// order, including repeated names, without round-tripping values via float64.
func modelMeta(raw []byte) ([]byte, error) {
	if len(raw) == 0 || raw[0] != '{' {
		return raw, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		if strings.HasPrefix(key.(string), "io.modelcontextprotocol/") {
			continue
		}
		if out.Len() == 0 {
			out.WriteByte('{')
		} else {
			out.WriteByte(',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	if out.Len() == 0 {
		return nil, nil
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// Adapters can omit metadata or expose it outside the text frame. Check
// keys rather than just remoteBlock's known fields (e.g. annotations).
func onlyFramedText(raw json.RawMessage, source remoteBlock) bool {
	var fields map[string]json.RawMessage
	switch source.Type {
	case "text":
		return json.Unmarshal(raw, &fields) == nil && len(fields) == 2 && fields["type"] != nil && fields["text"] != nil
	case "resource":
		if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 || fields["type"] == nil || fields["resource"] == nil {
			return false
		}
		fields = nil
		return json.Unmarshal(source.Resource, &fields) == nil && len(fields) == 1 && fields["text"] != nil
	default:
		return false
	}
}

// Bind the decision before hydration can replace an attachment with text.
func modelView(blocks []seam.ContentBlock, metadata map[string]any, framed, textOnly bool) map[string]any {
	complete := textOnly
	framed = framed && textOnly
	for key := range metadata {
		if strings.HasSuffix(key, "_retained_in") || key == "content_blocks_retained_from" {
			complete = false
		}
	}
	for _, b := range blocks {
		if b.Type != seam.ContentBlockText && !(b.Type == seam.ContentBlockResource && b.URI == "" && b.Text != "") {
			complete = false
		}
		if retainedFields(b.Data) {
			complete = false
		}
	}
	return map[string]any{"complete": complete, "framed": framed}
}

func retainedFields(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return true
	}
	for k := range fields {
		if strings.HasSuffix(k, "_retained_in") {
			return true
		}
	}
	return false
}
