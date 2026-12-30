// Package css implements CSS parsing, selector matching, the cascade and
// computed style.
package css

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

type Kind uint8

const (
	Ident Kind = iota
	Func       // Text is the name, Args the content
	AtWord
	Hash
	String
	URL
	Num
	Pct
	Dim
	Delim
	Comma
	Colon
	Semi
	Space
	Paren // Args
	Brack // Args
	Brace // Args
)

// Token is a CSS component value: a token, function or bracketed block.
type Token struct {
	Kind Kind
	Text string // for numbers, the source representation
	Num  float64
	Unit string
	Args []Token
}

type lexer struct {
	s string
	i int
}

// Tokenize splits CSS source into nested component values.
func Tokenize(s string) []Token {
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "\ufffd")
	}
	l := &lexer{s: s}
	return l.list(0, 0)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isWS(c byte) bool    { return c == ' ' || c == '\n' || c == '\t' || c == '\r' || c == '\f' }
func isNameStart(c byte) bool {
	return c|0x20 >= 'a' && c|0x20 <= 'z' || c == '_' || c >= 0x80
}
func isName(c byte) bool { return isNameStart(c) || isDigit(c) || c == '-' }

func (l *lexer) at(k int) byte {
	if l.i+k < len(l.s) {
		return l.s[l.i+k]
	}
	return 0
}

func (l *lexer) identStart(k int) bool {
	c := l.at(k)
	if c == '-' {
		n := l.at(k + 1)
		return isNameStart(n) || n == '-' || n == '\\'
	}
	return isNameStart(c) || c == '\\' && l.at(k+1) != '\n' && l.at(k+1) != 0
}

func (l *lexer) name() string {
	start := l.i
	for l.i < len(l.s) && isName(l.s[l.i]) {
		l.i++
	}
	if l.at(0) != '\\' {
		return l.s[start:l.i]
	}
	var b strings.Builder
	b.WriteString(l.s[start:l.i])
	for l.i < len(l.s) {
		if c := l.s[l.i]; isName(c) {
			b.WriteByte(c)
			l.i++
		} else if c == '\\' && l.at(1) != '\n' {
			l.escape(&b)
		} else {
			break
		}
	}
	return b.String()
}

func (l *lexer) escape(b *strings.Builder) {
	l.i++ // backslash
	j := l.i
	for j < len(l.s) && j < l.i+6 && strings.IndexByte("0123456789abcdefABCDEF", l.s[j]) >= 0 {
		j++
	}
	if j > l.i {
		n, _ := strconv.ParseUint(l.s[l.i:j], 16, 32)
		if n == 0 || n > utf8.MaxRune {
			n = 0xfffd
		}
		b.WriteRune(rune(n))
		if j < len(l.s) && isWS(l.s[j]) {
			j++
		}
		l.i = j
		return
	}
	r, n := utf8.DecodeRuneInString(l.s[l.i:])
	if n > 0 {
		b.WriteRune(r)
	}
	l.i += n
}

func (l *lexer) str(q byte) string {
	l.i++
	var b strings.Builder
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == q:
			l.i++
			return b.String()
		case c == '\n':
			return b.String()
		case c == '\\':
			if l.at(1) == '\n' {
				l.i += 2
			} else {
				l.escape(&b)
			}
		default:
			b.WriteByte(c)
			l.i++
		}
	}
	return b.String()
}

func (l *lexer) number() Token {
	start := l.i
	if c := l.at(0); c == '+' || c == '-' {
		l.i++
	}
	for isDigit(l.at(0)) {
		l.i++
	}
	if l.at(0) == '.' && isDigit(l.at(1)) {
		l.i++
		for isDigit(l.at(0)) {
			l.i++
		}
	}
	if l.at(0)|0x20 == 'e' && (isDigit(l.at(1)) || (l.at(1) == '+' || l.at(1) == '-') && isDigit(l.at(2))) {
		l.i += 2
		for isDigit(l.at(0)) {
			l.i++
		}
	}
	t := Token{Kind: Num, Text: l.s[start:l.i]}
	t.Num, _ = strconv.ParseFloat(t.Text, 64)
	if l.at(0) == '%' {
		l.i++
		t.Kind = Pct
	} else if l.identStart(0) {
		t.Kind = Dim
		t.Unit = strings.ToLower(l.name())
	}
	return t
}

func (l *lexer) list(end byte, depth int) []Token {
	var out []Token
	for l.i < len(l.s) {
		c := l.s[l.i]
		switch {
		case c == end && end != 0:
			l.i++
			return out
		case isWS(c):
			for l.i < len(l.s) && isWS(l.s[l.i]) {
				l.i++
			}
			if n := len(out); n > 0 && out[n-1].Kind != Space {
				out = append(out, Token{Kind: Space})
			}
		case c == '/' && l.at(1) == '*':
			k := strings.Index(l.s[l.i+2:], "*/")
			if k < 0 {
				l.i = len(l.s)
			} else {
				l.i += k + 4
			}
		case c == '"' || c == '\'':
			out = append(out, Token{Kind: String, Text: l.str(c)})
		case isDigit(c), c == '.' && isDigit(l.at(1)),
			(c == '+' || c == '-') && (isDigit(l.at(1)) || l.at(1) == '.' && isDigit(l.at(2))):
			out = append(out, l.number())
		case c == '#' && (isName(l.at(1)) || l.at(1) == '\\'):
			l.i++
			out = append(out, Token{Kind: Hash, Text: l.name()})
		case c == '@' && l.identStart(1):
			l.i++
			out = append(out, Token{Kind: AtWord, Text: strings.ToLower(l.name())})
		case strings.HasPrefix(l.s[l.i:], "<!--"):
			l.i += 4
		case strings.HasPrefix(l.s[l.i:], "-->"):
			l.i += 3
		case l.identStart(0):
			name := l.name()
			if l.at(0) != '(' {
				out = append(out, Token{Kind: Ident, Text: name})
				break
			}
			l.i++
			if strings.EqualFold(name, "url") {
				if u, ok := l.url(); ok {
					out = append(out, Token{Kind: URL, Text: u})
					break
				}
			}
			out = append(out, Token{Kind: Func, Text: strings.ToLower(name), Args: l.nested(')', depth)})
		case c == '(':
			l.i++
			out = append(out, Token{Kind: Paren, Args: l.nested(')', depth)})
		case c == '[':
			l.i++
			out = append(out, Token{Kind: Brack, Args: l.nested(']', depth)})
		case c == '{':
			l.i++
			out = append(out, Token{Kind: Brace, Args: l.nested('}', depth)})
		case c == ',':
			l.i++
			out = append(out, Token{Kind: Comma})
		case c == ':':
			l.i++
			out = append(out, Token{Kind: Colon})
		case c == ';':
			l.i++
			out = append(out, Token{Kind: Semi})
		default:
			l.i++
			out = append(out, Token{Kind: Delim, Text: string(rune(c))})
		}
	}
	return out
}

func (l *lexer) nested(end byte, depth int) []Token {
	if depth > 200 { // hostile input
		l.i = len(l.s)
		return nil
	}
	return l.list(end, depth+1)
}

// url reads the rest of url(...).
func (l *lexer) url() (string, bool) {
	for isWS(l.at(0)) {
		l.i++
	}
	var u string
	if c := l.at(0); c == '"' || c == '\'' {
		u = l.str(c)
	} else {
		var b strings.Builder
		for l.i < len(l.s) && l.s[l.i] != ')' && !isWS(l.s[l.i]) {
			if l.s[l.i] == '\\' {
				l.escape(&b)
			} else {
				b.WriteByte(l.s[l.i])
				l.i++
			}
		}
		u = b.String()
	}
	for l.i < len(l.s) && l.s[l.i] != ')' {
		l.i++
	}
	l.i++
	return u, true
}

// Serialize converts component values back to CSS text.
func Serialize(ts []Token) string {
	var b strings.Builder
	serialize(&b, trim(ts))
	return b.String()
}

func serialize(b *strings.Builder, ts []Token) {
	for i, t := range ts {
		switch t.Kind {
		case Ident:
			b.WriteString(t.Text)
		case Func:
			b.WriteString(t.Text + "(")
			serialize(b, t.Args)
			b.WriteByte(')')
		case AtWord:
			b.WriteString("@" + t.Text)
		case Hash:
			b.WriteString("#" + t.Text)
		case String:
			b.WriteString(quote(t.Text))
		case URL:
			b.WriteString("url(" + quote(t.Text) + ")")
		case Num:
			b.WriteString(t.Text)
		case Pct:
			b.WriteString(t.Text + "%")
		case Dim:
			b.WriteString(t.Text + t.Unit)
		case Delim:
			b.WriteString(t.Text)
		case Comma:
			b.WriteByte(',')
			if i+1 < len(ts) && ts[i+1].Kind != Space {
				b.WriteByte(' ')
			}
		case Colon:
			b.WriteByte(':')
		case Semi:
			b.WriteByte(';')
		case Space:
			b.WriteByte(' ')
		case Paren, Brack, Brace:
			q := map[Kind]string{Paren: "()", Brack: "[]", Brace: "{}"}[t.Kind]
			b.WriteByte(q[0])
			serialize(b, t.Args)
			b.WriteByte(q[1])
		}
	}
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\a `).Replace(s) + `"`
}

func trim(ts []Token) []Token {
	for len(ts) > 0 && ts[0].Kind == Space {
		ts = ts[1:]
	}
	for len(ts) > 0 && ts[len(ts)-1].Kind == Space {
		ts = ts[:len(ts)-1]
	}
	return ts
}

// split divides ts at top-level tokens of kind k.
func split(ts []Token, k Kind) [][]Token {
	var out [][]Token
	start := 0
	for i := range ts {
		if ts[i].Kind == k {
			out = append(out, trim(ts[start:i]))
			start = i + 1
		}
	}
	return append(out, trim(ts[start:]))
}

// words removes whitespace, leaving the significant values.
func words(ts []Token) []Token {
	n := 0
	for i := range ts {
		if ts[i].Kind != Space {
			n++
		}
	}
	if n == len(ts) {
		return ts
	}
	out := make([]Token, 0, n)
	for i := range ts {
		if ts[i].Kind != Space {
			out = append(out, ts[i])
		}
	}
	return out
}

func (t *Token) is(word string) bool {
	return t.Kind == Ident && strings.EqualFold(t.Text, word)
}
func (t *Token) delim(c string) bool { return t.Kind == Delim && t.Text == c }

// spaced serialises a value whose whitespace has been removed by words.
func spaced(ts []Token) string {
	var out []Token
	for i, t := range ts {
		if i > 0 && t.Kind != Comma && t.Kind != Space && ts[i-1].Kind != Space {
			out = append(out, Token{Kind: Space})
		}
		out = append(out, t)
	}
	return Serialize(out)
}
