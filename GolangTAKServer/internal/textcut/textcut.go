// Package textcut shortens text without breaking a character.
package textcut

import "unicode/utf8"

// Bytes returns the start of the text that fits in the given number of bytes.
func Bytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:max(limit, 0)]
}
