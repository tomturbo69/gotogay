package js

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Strings are stored as WTF-8: UTF-8 in which an unpaired surrogate is
// encoded as its three-byte form. This keeps the common case compact while
// preserving JavaScript's UTF-16 semantics at the points that index strings.

type strBuf struct{ b []byte }

func (s *strBuf) byte(c byte)    { s.b = append(s.b, c) }
func (s *strBuf) String() string { return string(s.b) }
func (s *strBuf) str(t string) {
	if len(t) > 0 {
		s.b = append(s.b, joinPoint(s.b, t)...)
	}
}

func (s *strBuf) rune(r rune) {
	if r >= 0xd800 && r < 0xe000 {
		s.str(string([]byte{0xed, 0x80 | byte(r>>6)&0x3f, 0x80 | byte(r)&0x3f}))
		return
	}
	s.b = utf8.AppendRune(s.b, r)
}

// joinPoint merges a high surrogate at the end of b with a low surrogate at
// the start of t, truncating b's copy; it returns what to append.
func joinPoint(b []byte, t string) string {
	n := len(b)
	if n >= 3 && len(t) >= 3 && b[n-3] == 0xed && b[n-2] >= 0xa0 && b[n-2] < 0xb0 && t[0] == 0xed && t[1] >= 0xb0 {
		r := utf16.DecodeRune(surrogate(string(b[n-3:])), surrogate(t))
		var e [4]byte
		utf8.EncodeRune(e[:], r)
		copy(b[n-3:], e[:3])
		return string(e[3:]) + t[3:]
	}
	return t
}

func surrogate(s string) rune { return 0xd000 | rune(s[1]&0x3f)<<6 | rune(s[2]&0x3f) }

func concat(a, b string) string {
	if n := len(a); n >= 3 && len(b) >= 3 && a[n-3] == 0xed && b[0] == 0xed {
		var s strBuf
		s.str(a)
		s.str(b)
		return s.String()
	}
	return a + b
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// decodeRune is utf8.DecodeRuneInString extended to lone surrogates.
func decodeRune(s string) (rune, int) {
	if s[0] < utf8.RuneSelf {
		return rune(s[0]), 1
	}
	if s[0] == 0xed && len(s) >= 3 && s[1] >= 0xa0 {
		return surrogate(s), 3
	}
	return utf8.DecodeRuneInString(s)
}

func toUTF16(s string) []uint16 {
	out := make([]uint16, 0, len(s))
	for i := 0; i < len(s); {
		r, n := decodeRune(s[i:])
		i += n
		if r >= 0x10000 {
			a, b := utf16.EncodeRune(r)
			out = append(out, uint16(a), uint16(b))
		} else {
			out = append(out, uint16(r))
		}
	}
	return out
}

func fromUTF16(u []uint16) string {
	b := strBuf{make([]byte, 0, len(u))}
	for i := 0; i < len(u); i++ {
		r := rune(u[i])
		if r >= 0xd800 && r < 0xdc00 && i+1 < len(u) && u[i+1] >= 0xdc00 && u[i+1] < 0xe000 {
			r = utf16.DecodeRune(r, rune(u[i+1]))
			i++
		}
		b.rune(r)
	}
	return b.String()
}

// strLen is the length in UTF-16 code units.
func strLen(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		// Count lead bytes; four-byte sequences make a surrogate pair.
		if c := s[i]; c < 0x80 || c >= 0xc0 {
			n++
			if c >= 0xf0 {
				n++
			}
		}
	}
	return n
}

// Len returns the JavaScript length of s.
func Len(s string) int { return strLen(s) }

// byteToUnit converts a byte offset in s to a code unit index.
func byteToUnit(s string, off int) int { return strLen(s[:off]) }

const jsSpace = " \t\n\r\v\f\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

func trimJS(s string) string { return strings.Trim(s, jsSpace) }
