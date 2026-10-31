package webmcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The digest fields, in the order they are named in the contract. A grant keeps
// a short hash per field so a changed tool can say what changed.
const (
	fieldName        = "name"
	fieldTitle       = "title"
	fieldDescription = "description"
	fieldSchema      = "input_schema"
	fieldAnnotations = "annotations"
	fieldKind        = "kind"
	fieldAutosubmit  = "autosubmit"
)

var digestFields = []string{fieldName, fieldTitle, fieldDescription, fieldSchema, fieldAnnotations, fieldKind, fieldAutosubmit}

type digestDoc struct {
	Name        string                     `json:"name"`
	Title       string                     `json:"title"`
	Description string                     `json:"description"`
	InputSchema json.RawMessage            `json:"input_schema"`
	Annotations seam.WebMCPToolAnnotations `json:"annotations"`
	Kind        seam.WebMCPToolKind        `json:"kind"`
	Autosubmit  bool                       `json:"autosubmit"`
}

// marshalPlain is json encoding without HTML escaping, so the same value always
// yields the same bytes.
func marshalPlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// canonicalJSON re-encodes raw with sorted object keys, no insignificant
// whitespace and numbers exactly as written.
func canonicalJSON(raw []byte) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	out, err := marshalPlain(v)
	return out, err
}

func digestOf(tool seam.WebMCPPageTool) (digestDoc, error) {
	schema, err := canonicalJSON(tool.InputSchema)
	if err != nil {
		return digestDoc{}, fmt.Errorf("canonical input_schema: %w", err)
	}
	return digestDoc{Name: tool.Name, Title: tool.Title, Description: tool.Description, InputSchema: schema,
		Annotations: tool.Annotations, Kind: tool.Kind, Autosubmit: tool.Autosubmit}, nil
}

// ToolDigest is the one implementation of the tool digest: "sha256:" plus 64
// hex digits over the canonical JSON of name, title, description, input_schema,
// annotations, kind and autosubmit.
func ToolDigest(tool seam.WebMCPPageTool) (string, error) {
	doc, err := digestOf(tool)
	if err != nil {
		return "", err
	}
	raw, err := marshalPlain(doc)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// fieldHashes is a short hash of each digest field, kept in a stored grant.
func fieldHashes(tool seam.WebMCPPageTool) (map[string]string, error) {
	doc, err := digestOf(tool)
	if err != nil {
		return nil, err
	}
	parts := map[string]any{fieldName: doc.Name, fieldTitle: doc.Title, fieldDescription: doc.Description,
		fieldSchema: doc.InputSchema, fieldAnnotations: doc.Annotations, fieldKind: doc.Kind, fieldAutosubmit: doc.Autosubmit}
	out := make(map[string]string, len(parts))
	for name, part := range parts {
		raw, err := marshalPlain(part)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(raw)
		out[name] = hex.EncodeToString(sum[:6])
	}
	return out, nil
}

// changedFields names the digest fields whose hash differs from a grant's. A
// grant without field hashes (written by hand) can only say the digest differs.
func changedFields(stored, now map[string]string) []string {
	if len(stored) == 0 {
		return []string{"digest"}
	}
	changed := []string{}
	for _, name := range digestFields {
		if stored[name] != now[name] {
			changed = append(changed, name)
		}
	}
	if len(changed) == 0 {
		return []string{"digest"}
	}
	return changed
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
