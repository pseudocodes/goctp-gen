// Package header parses the declaration subset used by CTP data and API headers.
package header

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type token struct {
	text      string
	line, col int
}

func lex(src string) ([]token, error) {
	var out []token
	line, col := 1, 1
	for pos := 0; pos < len(src); {
		start := pos
		l, c := line, col
		add := true
		ch := src[pos]
		switch {
		case ch == '\n':
			pos++
			line++
			col = 1
			continue
		case ch == ' ' || ch == '\t' || ch == '\r':
			pos++
			col++
			continue
		case strings.HasPrefix(src[pos:], "//") || ch == '#':
			n := strings.IndexByte(src[pos:], '\n')
			if n < 0 {
				pos = len(src)
			} else {
				pos += n
			}
			if ch == '/' && !strings.HasPrefix(src[start:pos], "///") {
				add = false
			}
		case strings.HasPrefix(src[pos:], "/*"):
			n := strings.Index(src[pos+2:], "*/")
			if n < 0 {
				return nil, fmt.Errorf("%d:%d: unclosed comment", line, col)
			}
			pos += n + 4
			fragment := src[start:pos]
			if n := strings.Count(fragment, "\n"); n > 0 {
				line += n
				col = 1 + len(fragment) - strings.LastIndex(fragment, "\n") - 1
			} else {
				col += len(fragment)
			}
			continue
		case ch == '"' || ch == '\'':
			pos++
			for pos < len(src) && src[pos] != ch && src[pos] != '\n' {
				if src[pos] == '\\' {
					pos++
				}
				pos++
			}
			if pos >= len(src) || src[pos] != ch {
				return nil, fmt.Errorf("%d:%d: unterminated literal", line, col)
			}
			pos++
		case isWord(ch):
			for pos < len(src) && isWord(src[pos]) {
				pos++
			}
		default:
			r, n := utf8.DecodeRuneInString(src[pos:])
			if unicode.IsSpace(r) {
				add = false
			}
			pos += n
		}
		if add {
			out = append(out, token{src[start:pos], l, c})
		}
		col += utf8.RuneCountInString(src[start:pos])
	}
	return append(out, token{"", line, col}), nil
}
func isWord(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
func ident(s string) bool {
	return s != "" && (s[0] == '_' || s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z') && strings.IndexFunc(s, func(r rune) bool { return r > 127 || !isWord(byte(r)) }) < 0
}
