package contextplan

import "unicode/utf8"

// Chunks divides text into UTF-8-safe pieces no larger than maxBytes. A
// non-positive bound returns the original text as one piece.
func Chunks(text string, maxBytes int) []string {
	if text == "" {
		return nil
	}
	if maxBytes <= 0 {
		return []string{text}
	}
	chunks := make([]string, 0, (len(text)+maxBytes-1)/maxBytes)
	for len(text) > 0 {
		cut := maxBytes
		if cut >= len(text) {
			chunks = append(chunks, text)
			break
		}
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		if cut == 0 {
			_, size := utf8.DecodeRuneInString(text)
			if size == 0 {
				break
			}
			cut = size
		}
		chunks = append(chunks, text[:cut])
		text = text[cut:]
	}
	return chunks
}
