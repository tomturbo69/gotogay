// Package html parses HTML into a dom tree. The parser follows the structure
// of the WHATWG algorithm (tokenizer plus tree construction with an open
// element stack and active formatting list) and recovers from the common
// classes of malformed markup in the same way browsers do.
package html

import (
	stdhtml "html"
	"strings"

	"gotogay/dom"
)

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokText
	tokStart
	tokEnd
	tokComment
	tokDoctype
)

type token struct {
	kind      tokenKind
	data      string // tag name, text or comment
	attrs     []dom.Attr
	selfClose bool
}

type tokenizer struct {
	src string
	pos int
	// rawTag is set while inside an element whose content is not markup.
	rawTag string
	cdata  bool // CDATA sections are recognised (foreign content)
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }
func isAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// rawText elements contain plain text; the value reports whether character
// references are still decoded.
var rawText = map[string]bool{
	"script": false, "style": false, "xmp": false, "iframe": false, "noembed": false,
	"noframes": false, "noscript": false, "title": true, "textarea": true,
}

func (z *tokenizer) next() token {
	if z.pos >= len(z.src) {
		return token{kind: tokEOF}
	}
	if z.rawTag != "" {
		return z.raw()
	}
	s := z.src[z.pos:]
	if s[0] != '<' || len(s) == 1 {
		return z.text()
	}
	switch c := s[1]; {
	case isAlpha(c):
		return z.tag(false)
	case c == '/':
		if len(s) > 2 && isAlpha(s[2]) {
			return z.tag(true)
		}
		if len(s) > 2 && s[2] == '>' {
			z.pos += 3
			return z.next()
		}
		if len(s) == 2 {
			return z.text()
		}
		return z.bogusComment(2)
	case c == '!':
		if strings.HasPrefix(s, "<!--") {
			body := s[4:]
			// "<!-->" and "<!--->" are complete, empty comments.
			for _, short := range []string{">", "->"} {
				if strings.HasPrefix(body, short) {
					z.pos += 4 + len(short)
					return token{kind: tokComment}
				}
			}
			end, n := strings.Index(body, "-->"), 3
			if alt := strings.Index(body, "--!>"); alt >= 0 && (end < 0 || alt < end) {
				end, n = alt, 4
			}
			if end < 0 {
				z.pos = len(z.src)
				return token{kind: tokComment, data: body}
			}
			z.pos += 4 + end + n
			return token{kind: tokComment, data: body[:end]}
		}
		if len(s) >= 9 && strings.EqualFold(s[2:9], "doctype") {
			t := z.bogusComment(9)
			return token{kind: tokDoctype, data: strings.TrimSpace(t.data)}
		}
		if z.cdata && strings.HasPrefix(s, "<![CDATA[") {
			body := s[9:]
			end := strings.Index(body, "]]>")
			if end < 0 {
				z.pos = len(z.src)
				return token{kind: tokText, data: body}
			}
			z.pos += 9 + end + 3
			return token{kind: tokText, data: body[:end]}
		}
		return z.bogusComment(2)
	case c == '?':
		return z.bogusComment(1)
	}
	return z.text()
}

func (z *tokenizer) bogusComment(skip int) token {
	s := z.src[z.pos+skip:]
	end := strings.IndexByte(s, '>')
	if end < 0 {
		z.pos = len(z.src)
		return token{kind: tokComment, data: s}
	}
	z.pos += skip + end + 1
	return token{kind: tokComment, data: s[:end]}
}

func decode(s string) string {
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if strings.IndexByte(s, '&') < 0 {
		return s
	}
	return stdhtml.UnescapeString(s)
}

// decodeAttr leaves "&name" alone when it is followed by "=" or an
// alphanumeric, so that query strings such as "?a=1&copy=2" survive.
func decodeAttr(s string) string {
	if strings.IndexByte(s, '&') < 0 {
		return s
	}
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '&')
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i:]
		j := 1
		if j < len(s) && s[j] == '#' {
			j++
		}
		for j < len(s) && (isAlpha(s[j]) || s[j] >= '0' && s[j] <= '9') {
			j++
		}
		switch {
		case j < len(s) && s[j] == ';':
			b.WriteString(stdhtml.UnescapeString(s[:j+1]))
			j++
		case j < len(s) && s[j] == '=' && s[1] != '#':
			b.WriteString(s[:j])
		default:
			// Without a semicolon only an exact legacy name decodes.
			d := stdhtml.UnescapeString(s[:j])
			if s[1:j] != "" && s[1] != '#' && len([]rune(d)) > 1 {
				d = s[:j]
			}
			b.WriteString(d)
		}
		s = s[j:]
	}
}

func (z *tokenizer) text() token {
	s := z.src[z.pos:]
	i := 1
	for i < len(s) {
		k := strings.IndexByte(s[i:], '<')
		if k < 0 {
			i = len(s)
			break
		}
		i += k
		if i+1 < len(s) && (isAlpha(s[i+1]) || s[i+1] == '/' || s[i+1] == '!' || s[i+1] == '?') {
			break
		}
		i++
	}
	z.pos += i
	return token{kind: tokText, data: decode(s[:i])}
}

func (z *tokenizer) raw() token {
	s, tag := z.src[z.pos:], z.rawTag
	dec := rawText[tag]
	z.rawTag = ""
	for i := 0; ; {
		k := strings.Index(s[i:], "</")
		if k < 0 {
			i = len(s)
		} else {
			i += k
			end := i + 2 + len(tag)
			if end > len(s) || !strings.EqualFold(s[i+2:end], tag) ||
				end < len(s) && !isSpace(s[end]) && s[end] != '>' && s[end] != '/' {
				i += 2
				continue
			}
		}
		if i == 0 {
			return z.next()
		}
		z.pos += i
		if dec {
			return token{kind: tokText, data: decode(s[:i])}
		}
		return token{kind: tokText, data: s[:i]}
	}
}

func (z *tokenizer) tag(end bool) token {
	s, i := z.src, z.pos+1
	t := token{kind: tokStart}
	if end {
		t.kind = tokEnd
		i++
	}
	start := i
	for i < len(s) && !isSpace(s[i]) && s[i] != '>' && s[i] != '/' {
		i++
	}
	t.data = strings.ToLower(s[start:i])
	for {
		for i < len(s) && (isSpace(s[i]) || s[i] == '/') {
			t.selfClose = s[i] == '/'
			i++
		}
		if i >= len(s) { // unterminated tags are dropped
			z.pos = len(s)
			return token{kind: tokEOF}
		}
		if s[i] == '>' {
			z.pos = i + 1
			return t
		}
		t.selfClose = false
		start = i
		i++ // a leading '=' is part of the name
		for i < len(s) && !isSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
			i++
		}
		a := dom.Attr{Name: strings.ToLower(s[start:i])}
		j := i
		for j < len(s) && isSpace(s[j]) {
			j++
		}
		if j < len(s) && s[j] == '=' {
			j++
			for j < len(s) && isSpace(s[j]) {
				j++
			}
			if j < len(s) && (s[j] == '"' || s[j] == '\'') {
				k := strings.IndexByte(s[j+1:], s[j])
				if k < 0 {
					z.pos = len(s)
					return token{kind: tokEOF}
				}
				a.Value = decodeAttr(s[j+1 : j+1+k])
				i = j + 1 + k + 1
			} else {
				start = j
				for j < len(s) && !isSpace(s[j]) && s[j] != '>' {
					j++
				}
				a.Value = decodeAttr(s[start:j])
				i = j
			}
		}
		dup := false
		for _, o := range t.attrs {
			dup = dup || o.Name == a.Name
		}
		if !dup {
			t.attrs = append(t.attrs, a)
		}
	}
}
