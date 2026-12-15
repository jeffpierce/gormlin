package dom

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// axShapeError says why a computed tree result was refused in structural terms
// only (JSON offset, field, type); it never carries page text, so it may be
// logged and shown to the model.
type axShapeError struct{ text string }

func (e axShapeError) Error() string { return e.text }

// AccessibilityShapeCause returns the structural cause of a refused computed
// tree result, or "" when err is not one.
func AccessibilityShapeCause(err error) string {
	var shape axShapeError
	if errors.As(err, &shape) {
		return shape.text
	}
	return ""
}

func describeAXDecodeError(err error, rawBytes int) string {
	var syntax *json.SyntaxError
	var typed *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return fmt.Sprintf("accessibility tree result is not valid JSON at byte %d of %d", syntax.Offset, rawBytes)
	case errors.As(err, &typed):
		return fmt.Sprintf("accessibility tree field %q is JSON %s, not %s", typed.Field, typed.Value, typed.Type)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Sprintf("accessibility tree result ends early after %d bytes", rawBytes)
	default:
		return err.Error()
	}
}

// decodeAXNodes streams the native accessibility reader's {"nodes":[...]} result.
// The first keep nodes are decoded in full; the rest are only counted, so a
// real-size page (tens of thousands of nodes, megabytes of JSON) costs the
// returned prefix rather than a full in-memory tree. found is false when the
// result has no "nodes" array at all (a null or missing array is not a tree).
func decodeAXNodes(raw []byte, keep int) (nodes []axNode, total int, found bool, err error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := expectDelim(decoder, '{'); err != nil {
		return nil, 0, false, err
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, 0, false, err
		}
		key, _ := token.(string)
		if key != "nodes" || found {
			var skip json.RawMessage
			if err := decoder.Decode(&skip); err != nil {
				return nil, 0, false, err
			}
			continue
		}
		token, err = decoder.Token()
		if err != nil {
			return nil, 0, false, err
		}
		if token == nil {
			continue // "nodes": null
		}
		if delim, ok := token.(json.Delim); !ok || delim != '[' {
			return nil, 0, false, fmt.Errorf("accessibility nodes is %T, not an array", token)
		}
		found = true
		nodes = make([]axNode, 0, 64)
		for decoder.More() {
			if total < keep {
				var node axNode
				if err := decoder.Decode(&node); err != nil {
					return nil, 0, false, err
				}
				nodes = append(nodes, node)
			} else {
				var skip struct{}
				if err := decoder.Decode(&skip); err != nil {
					return nil, 0, false, err
				}
			}
			total++
		}
		if err := expectDelim(decoder, ']'); err != nil {
			return nil, 0, false, err
		}
	}
	if err := expectDelim(decoder, '}'); err != nil {
		return nil, 0, false, err
	}
	return nodes, total, found, nil
}

func expectDelim(decoder *json.Decoder, want json.Delim) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != want {
		return errors.New("accessibility tree result is not the expected JSON shape")
	}
	return nil
}
