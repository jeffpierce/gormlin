package untrustedcontent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// SanitizeJSONValues removes unsafe invisible characters from JSON string
// values while preserving object keys, duplicate members, number precision,
// and the original JSON value shape.
func SanitizeJSONValues(raw []byte) ([]byte, Counts, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var output bytes.Buffer
	counts, err := sanitizeJSONValue(decoder, &output)
	if err != nil {
		return nil, Counts{}, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return nil, Counts{}, fmt.Errorf("JSON has trailing data")
		}
		return nil, Counts{}, err
	}
	return output.Bytes(), counts, nil
}

func sanitizeJSONValue(decoder *json.Decoder, output *bytes.Buffer) (Counts, error) {
	token, err := decoder.Token()
	if err != nil {
		return Counts{}, err
	}
	var counts Counts
	switch value := token.(type) {
	case json.Delim:
		switch value {
		case '{':
			output.WriteByte('{')
			first := true
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return Counts{}, err
				}
				key, ok := keyToken.(string)
				if !ok {
					return Counts{}, fmt.Errorf("JSON object has a non-string key")
				}
				if !first {
					output.WriteByte(',')
				}
				if err := writeJSONValue(output, key); err != nil {
					return Counts{}, err
				}
				output.WriteByte(':')
				itemCounts, err := sanitizeJSONValue(decoder, output)
				if err != nil {
					return Counts{}, err
				}
				counts.Add(itemCounts)
				first = false
			}
			if err := consumeJSONDelimiter(decoder, '}'); err != nil {
				return Counts{}, err
			}
			output.WriteByte('}')
		case '[':
			output.WriteByte('[')
			first := true
			for decoder.More() {
				if !first {
					output.WriteByte(',')
				}
				itemCounts, err := sanitizeJSONValue(decoder, output)
				if err != nil {
					return Counts{}, err
				}
				counts.Add(itemCounts)
				first = false
			}
			if err := consumeJSONDelimiter(decoder, ']'); err != nil {
				return Counts{}, err
			}
			output.WriteByte(']')
		default:
			return Counts{}, fmt.Errorf("unexpected JSON delimiter %q", value)
		}
	case string:
		safe, removed := Sanitize(value)
		counts.Add(removed)
		if err := writeJSONValue(output, safe); err != nil {
			return Counts{}, err
		}
	default:
		if err := writeJSONValue(output, value); err != nil {
			return Counts{}, err
		}
	}
	return counts, nil
}

func consumeJSONDelimiter(decoder *json.Decoder, want json.Delim) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != want {
		return fmt.Errorf("unexpected JSON delimiter %v", token)
	}
	return nil
}

// writeJSONValue matches tools.MarshalResult: '<', '>' and '&' stay literal,
// so a model reading the sanitized JSON sees the page's text, not <.
func writeJSONValue(output *bytes.Buffer, value any) error {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return err
	}
	_, err := output.Write(bytes.TrimSuffix(encoded.Bytes(), []byte("\n")))
	return err
}
