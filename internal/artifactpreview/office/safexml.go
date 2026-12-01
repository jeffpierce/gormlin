package office

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
)

const maxXMLBytes = 16 << 20

func xmlDecoder(data []byte) (*xml.Decoder, error) {
	if len(data) > maxXMLBytes {
		return nil, previewError(ErrArchiveLimit, fmt.Errorf("XML part exceeds %d bytes", maxXMLBytes))
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	d.Entity = map[string]string{"amp": "&", "lt": "<", "gt": ">", "apos": "'", "quot": "\""}
	return d, nil
}

func tokens(data []byte, visit func(xml.Token) error) error {
	d, err := xmlDecoder(data)
	if err != nil {
		return err
	}
	depth := 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return previewError(ErrXMLInvalid, err)
		}
		switch t.(type) {
		case xml.Directive:
			return previewError(ErrXMLInvalid, fmt.Errorf("XML directives and entity declarations are disabled"))
		case xml.StartElement:
			depth++
			if depth > 256 {
				return previewError(ErrXMLInvalid, fmt.Errorf("XML nesting exceeds 256"))
			}
		case xml.EndElement:
			depth--
		}
		if err := visit(t); err != nil {
			return err
		}
	}
}
