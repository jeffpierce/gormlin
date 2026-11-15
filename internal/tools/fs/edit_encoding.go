package fs

import (
	"bytes"
	"fmt"
	"unicode/utf16"
)

func editableText(data []byte) (string, string, error) {
	if decoded, encoding, ok := decodeUTF16Text(data); ok {
		// A round trip detects malformed surrogate pairs instead of silently
		// replacing them during an unrelated edit.
		if !bytes.Equal(encodeEditedText(string(decoded), encoding), data) {
			return "", "", fmt.Errorf("malformed UTF-16 cannot be edited without losing source bytes")
		}
		return string(decoded), encoding, nil
	}
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		return "", "", fmt.Errorf("malformed UTF-16 cannot be edited without losing source bytes")
	}
	return string(data), "", nil
}

func encodeEditedText(content, encoding string) []byte {
	if encoding == "" {
		return []byte(content)
	}
	data := []byte{0xff, 0xfe}
	if encoding == "utf-16be" {
		data = []byte{0xfe, 0xff}
	}
	for _, unit := range utf16.Encode([]rune(content)) {
		if encoding == "utf-16be" {
			data = append(data, byte(unit>>8), byte(unit))
		} else {
			data = append(data, byte(unit), byte(unit>>8))
		}
	}
	return data
}
