// Package js is an independent ECMAScript runtime. Source is parsed to an AST,
// compiled to a tree of Go closures with resolved variable slots, and run on
// a small object model with its own built-ins, regular expressions and job
// queue. It has no knowledge of the DOM.
package js

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tkind uint8

const (
	tEOF tkind = iota
	tIdent
	tKeyword
	tPrivate // #name
	tNumber
	tString
	tTemplate // one chunk; tok.tail marks the last
	tRegExp
	tPunct
)

type tok struct {
	kind    tkind
	text    string // identifier, punctuator, string value, regexp body
	raw     string // template raw text, regexp flags
	num     float64
	pos     int
	end     int
	nl      bool // preceded by a line terminator
	tail    bool
	escaped bool // identifier contained an escape
	badEsc  bool // template chunk with an invalid escape
}

// SyntaxError describes a parse failure.
type SyntaxError struct {
	Msg  string
	File string
	Line int
	Col  int
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("%s (%s:%d:%d)", e.Msg, e.File, e.Line, e.Col)
}

var keywords = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`break case catch class const continue debugger default delete do else export extends
		false finally for function if import in instanceof new null return super switch this throw true try typeof var void while with enum`) {
		keywords[k] = true
	}
}

type lexer struct {
	file string
	src  string
	pos  int
}

func (l *lexer) fail(pos int, format string, a ...any) {
	pos = max(0, min(pos, len(l.src)))
	line := 1 + strings.Count(l.src[:pos], "\n")
	col := pos - strings.LastIndexByte(l.src[:pos], '\n')
	panic(&SyntaxError{fmt.Sprintf(format, a...), l.file, line, col})
}

func (l *lexer) peek(k int) byte {
	if l.pos+k < len(l.src) {
		return l.src[l.pos+k]
	}
	return 0
}

// space skips whitespace and comments and reports whether a line terminator
// was crossed.
func (l *lexer) space() bool {
	nl := false
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n' || c == '\r':
			nl = true
			l.pos++
		case c == ' ' || c == '\t' || c == '\v' || c == '\f':
			l.pos++
		case c == '/' && l.peek(1) == '/', c == '<' && strings.HasPrefix(l.src[l.pos:], "<!--"),
			c == '-' && (nl || l.pos == 0) && strings.HasPrefix(l.src[l.pos:], "-->"),
			c == '#' && l.pos == 0 && l.peek(1) == '!':
			for l.pos < len(l.src) && l.src[l.pos] != '\n' && l.src[l.pos] != '\r' {
				l.pos++
			}
		case c == '/' && l.peek(1) == '*':
			end := strings.Index(l.src[l.pos+2:], "*/")
			if end < 0 {
				l.fail(l.pos, "Unterminated comment")
			}
			nl = nl || strings.ContainsAny(l.src[l.pos:l.pos+2+end], "\n\r")
			l.pos += end + 4
		case c >= utf8.RuneSelf:
			r, n := utf8.DecodeRuneInString(l.src[l.pos:])
			if r == 0x2028 || r == 0x2029 {
				nl = true
			} else if r != 0xfeff && !unicode.Is(unicode.Zs, r) {
				return nl
			}
			l.pos += n
		default:
			return nl
		}
	}
	return nl
}

func idStart(r rune) bool {
	return r|0x20 >= 'a' && r|0x20 <= 'z' || r == '$' || r == '_' || r >= utf8.RuneSelf && (unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || unicode.Is(unicode.Other_ID_Start, r))
}
func idPart(r rune) bool {
	return idStart(r) || r >= '0' && r <= '9' || r >= utf8.RuneSelf && (unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Pc, r) || r == 0x200c || r == 0x200d)
}

var puncts = []string{
	">>>=", "...", "===", "!==", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=",
	"=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<", ">>", "**",
	"{", "}", "(", ")", "[", "]", ";", ",", "<", ">", "+", "-", "*", "/", "%", "&", "|", "^", "!", "~", "?", ":", "=", ".", "@",
}

// next scans a token. regexOK says whether '/' starts a regular expression.
func (l *lexer) next(regexOK bool) tok {
	t := tok{nl: l.space()}
	t.pos = l.pos
	if l.pos >= len(l.src) {
		t.end = l.pos
		return t
	}
	c := l.src[l.pos]
	switch {
	case c >= '0' && c <= '9' || c == '.' && l.peek(1) >= '0' && l.peek(1) <= '9':
		l.number(&t)
	case c == '"' || c == '\'':
		l.str(&t, c)
	case c == '`':
		l.pos++
		l.template(&t)
	case c == '#':
		l.pos++
		t.kind = tPrivate
		t.text = "#" + l.ident(&t)
	case c == '/' && regexOK:
		l.regexp(&t)
	default:
		if r, _ := utf8.DecodeRuneInString(l.src[l.pos:]); idStart(r) || c == '\\' {
			t.kind = tIdent
			t.text = l.ident(&t)
			if keywords[t.text] && !t.escaped {
				t.kind = tKeyword
			}
			break
		}
		for _, p := range puncts {
			if strings.HasPrefix(l.src[l.pos:], p) {
				if p == "?." && l.peek(2) >= '0' && l.peek(2) <= '9' {
					continue // a ? .5 : b
				}
				t.kind, t.text = tPunct, p
				l.pos += len(p)
				break
			}
		}
		if t.kind == tEOF {
			l.fail(l.pos, "Invalid or unexpected token")
		}
	}
	t.end = l.pos
	return t
}

func (l *lexer) ident(t *tok) string {
	start := l.pos
	for l.pos < len(l.src) {
		if c := l.src[l.pos]; c < utf8.RuneSelf {
			if !idPart(rune(c)) {
				break
			}
			l.pos++
			continue
		}
		r, n := utf8.DecodeRuneInString(l.src[l.pos:])
		if !idPart(r) {
			break
		}
		l.pos += n
	}
	s := l.src[start:l.pos]
	for l.peek(0) == '\\' {
		t.escaped = true
		l.pos++
		if l.peek(0) != 'u' {
			l.fail(l.pos, "Invalid Unicode escape sequence")
		}
		l.pos++
		r, ok := l.unicodeEscape()
		if !ok || !idPart(r) {
			l.fail(l.pos, "Invalid Unicode escape sequence")
		}
		s += string(r)
		start = l.pos
		for l.pos < len(l.src) && idPart(rune(l.src[l.pos])) {
			l.pos++
		}
		s += l.src[start:l.pos]
	}
	if s == "" {
		l.fail(l.pos, "Invalid or unexpected token")
	}
	return s
}

func (l *lexer) digits(base string) string {
	start := l.pos
	for l.pos < len(l.src) && (strings.IndexByte(base, l.src[l.pos]|0x20) >= 0 || l.src[l.pos] == '_' || l.src[l.pos] >= '0' && strings.IndexByte(base, l.src[l.pos]) >= 0) {
		l.pos++
	}
	return strings.ReplaceAll(l.src[start:l.pos], "_", "")
}

func (l *lexer) number(t *tok) {
	t.kind = tNumber
	start := l.pos
	if l.src[l.pos] == '0' && l.pos+1 < len(l.src) {
		base, set := 0, ""
		switch l.src[l.pos+1] | 0x20 {
		case 'x':
			base, set = 16, "0123456789abcdef"
		case 'o':
			base, set = 8, "01234567"
		case 'b':
			base, set = 2, "01"
		}
		if base != 0 {
			l.pos += 2
			d := l.digits(set)
			if d == "" {
				l.fail(l.pos, "Invalid or unexpected token")
			}
			t.num = parseRadix(d, base)
			l.endNumber()
			return
		}
	}
	const dec = "0123456789"
	d := l.digits(dec)
	if len(d) > 1 && d[0] == '0' && strings.Trim(d, "01234567") == "" && l.peek(0) != '.' {
		t.num = parseRadix(d, 8) // legacy octal
		l.endNumber()
		return
	}
	if l.peek(0) == '.' {
		l.pos++
		l.digits(dec)
	}
	if l.peek(0)|0x20 == 'e' {
		l.pos++
		if c := l.peek(0); c == '+' || c == '-' {
			l.pos++
		}
		if l.digits(dec) == "" {
			l.fail(l.pos, "Invalid or unexpected token")
		}
	}
	t.num, _ = strconv.ParseFloat(strings.ReplaceAll(l.src[start:l.pos], "_", ""), 64)
	l.endNumber()
}

func (l *lexer) endNumber() {
	if l.peek(0) == 'n' {
		l.fail(l.pos, "BigInt is not supported")
	}
	if idStart(rune(l.peek(0))) {
		l.fail(l.pos, "Invalid or unexpected token")
	}
}

func parseRadix(d string, base int) float64 {
	if v, err := strconv.ParseUint(d, base, 53); err == nil {
		return float64(v)
	}
	n, ok := new(big.Int).SetString(d, base)
	if !ok {
		return math.NaN()
	}
	f, _ := new(big.Float).SetInt(n).Float64()
	return f
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10
	}
	return -1
}

func (l *lexer) hex(n int) (rune, bool) {
	v := 0
	for range n {
		h := hexVal(l.peek(0))
		if h < 0 {
			return 0, false
		}
		v = v*16 + h
		l.pos++
	}
	return rune(v), true
}

// unicodeEscape reads what follows "\u".
func (l *lexer) unicodeEscape() (rune, bool) {
	if l.peek(0) != '{' {
		return l.hex(4)
	}
	l.pos++
	v := 0
	for l.peek(0) != '}' {
		h := hexVal(l.peek(0))
		if h < 0 || v > 0x10ffff {
			return 0, false
		}
		v = v*16 + h
		l.pos++
	}
	l.pos++
	return rune(v), v <= 0x10ffff
}

// escape handles the character after a backslash, appending UTF-16 aware
// output to b. It reports false for invalid escapes.
func (l *lexer) escape(b *strBuf) bool {
	c := l.peek(0)
	l.pos++
	switch c {
	case 'n':
		b.byte('\n')
	case 't':
		b.byte('\t')
	case 'r':
		b.byte('\r')
	case 'b':
		b.byte('\b')
	case 'f':
		b.byte('\f')
	case 'v':
		b.byte('\v')
	case 'x':
		r, ok := l.hex(2)
		b.rune(r)
		return ok
	case 'u':
		r, ok := l.unicodeEscape()
		b.rune(r)
		return ok
	case '\r':
		if l.peek(0) == '\n' {
			l.pos++
		}
	case '\n':
	case '0', '1', '2', '3', '4', '5', '6', '7':
		v := int(c - '0')
		legacy := c != '0'
		for range 2 {
			if d := l.peek(0); d >= '0' && d <= '7' && v*8+int(d-'0') < 256 {
				v = v*8 + int(d-'0')
				l.pos++
				legacy = true
			}
		}
		b.rune(rune(v))
		return !legacy
	default:
		if c >= utf8.RuneSelf {
			l.pos--
			r, n := utf8.DecodeRuneInString(l.src[l.pos:])
			l.pos += n
			if r != 0x2028 && r != 0x2029 {
				b.rune(r)
			}
			break
		}
		b.byte(c)
	}
	return true
}

func (l *lexer) str(t *tok, q byte) {
	t.kind = tString
	l.pos++
	start := l.pos
	var b strBuf
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' || l.src[l.pos] == '\r' {
			l.fail(t.pos, "Invalid or unexpected token")
		}
		switch l.src[l.pos] {
		case q:
			b.str(l.src[start:l.pos])
			t.text = b.String()
			l.pos++
			return
		case '\\':
			b.str(l.src[start:l.pos])
			l.pos++
			before := l.pos
			if !l.escape(&b) && (l.src[before] == 'x' || l.src[before] == 'u') {
				l.fail(before, "Invalid escape sequence")
			}
			start = l.pos
		default:
			l.pos++
		}
	}
}

// template scans a chunk up to "${" or the closing backquote.
func (l *lexer) template(t *tok) {
	t.kind = tTemplate
	start := l.pos
	chunk := l.pos
	var b strBuf
	for {
		if l.pos >= len(l.src) {
			l.fail(t.pos, "Unterminated template literal")
		}
		switch c := l.src[l.pos]; {
		case c == '`' || c == '$' && l.peek(1) == '{':
			b.str(l.src[chunk:l.pos])
			t.text = strings.ReplaceAll(b.String(), "\r\n", "\n")
			t.raw = strings.ReplaceAll(l.src[start:l.pos], "\r\n", "\n")
			t.tail = c == '`'
			l.pos++
			if !t.tail {
				l.pos++
			}
			t.end = l.pos
			return
		case c == '\\':
			b.str(l.src[chunk:l.pos])
			l.pos++
			if !l.escape(&b) {
				t.badEsc = true
			}
			chunk = l.pos
		default:
			l.pos++
		}
	}
}

func (l *lexer) regexp(t *tok) {
	t.kind = tRegExp
	l.pos++
	start := l.pos
	class := false
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' {
			l.fail(t.pos, "Invalid regular expression: missing /")
		}
		switch l.src[l.pos] {
		case '\\':
			l.pos++
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				t.text = l.src[start:l.pos]
				l.pos++
				f := l.pos
				for l.pos < len(l.src) && idPart(rune(l.src[l.pos])) {
					l.pos++
				}
				t.raw = l.src[f:l.pos]
				return
			}
		}
		l.pos++
	}
}
