package contract

import "unicode/utf8"

// LineEnd returns the byte position after the next line, including its
// separator, or len(data) at EOF. File windows use Python splitlines semantics:
// CRLF is one separator and Unicode line separators count too.
func LineEnd(data []byte, start int) int {
	for p := start; p < len(data); {
		r, size := utf8.DecodeRune(data[p:])
		p += size
		switch r {
		case '\r':
			if p < len(data) && data[p] == '\n' {
				p++
			}
			return p
		case '\n', '\v', '\f', '\x1c', '\x1d', '\x1e', '\u0085', '\u2028', '\u2029':
			return p
		}
	}
	return len(data)
}
