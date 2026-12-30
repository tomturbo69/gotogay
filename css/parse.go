package css

import (
	"net/url"
	"strings"
)

// Sheet is a parsed style sheet.
type Sheet struct {
	Rules     []*Rule
	Imports   []Import
	FontFaces []FontFace
	Keyframes map[string][]Keyframe

	layers []string
}

type Import struct {
	URL   string
	Media string
}

type FontFace struct {
	Family string
	URLs   []string
	Local  []string
	Weight int
	Italic bool
}

type Keyframe struct {
	Offset float64 // 0 to 1
	Decls  []Decl
}

type Rule struct {
	Sels  []Selector
	Decls []Decl

	media []mediaList // all must match
	layer string
	ua    bool
	order int
}

// Decl is one longhand declaration, or an unexpanded one that uses var().
type Decl struct {
	Name      string
	Important bool

	prop *property
	val  any
	wide string  // CSS-wide keyword
	raw  []Token // value of a custom property or one containing var()
}

type sheetParser struct {
	sheet *Sheet
	base  string
}

// ParseSheet parses CSS source. Relative URLs are resolved against base.
func ParseSheet(src, base string) *Sheet {
	p := &sheetParser{sheet: &Sheet{Keyframes: map[string][]Keyframe{}}, base: base}
	ts := Tokenize(src)
	p.absolutize(ts)
	p.rules(ts, nil, nil, "")
	return p.sheet
}

func (p *sheetParser) absolutize(ts []Token) {
	if p.base == "" {
		return
	}
	for i := range ts {
		if ts[i].Kind == URL {
			ts[i].Text = ResolveURL(p.base, ts[i].Text)
		} else if ts[i].Args != nil {
			p.absolutize(ts[i].Args)
		}
	}
}

// ResolveURL resolves ref against base, returning ref unchanged on error.
func ResolveURL(base, ref string) string {
	if strings.HasPrefix(ref, "data:") || strings.HasPrefix(ref, "#") && base == "" {
		return ref
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// rules parses a rule list. parent is the selector list of the enclosing
// style rule for nested conditional groups.
func (p *sheetParser) rules(ts []Token, parent []Selector, media []mediaList, layer string) {
	for i := 0; i < len(ts); {
		if k := ts[i].Kind; k == Space || k == Semi {
			i++
			continue
		}
		start := i
		at := ts[i].Kind == AtWord
		for i < len(ts) && ts[i].Kind != Brace && !(at && ts[i].Kind == Semi) {
			i++
		}
		prelude := trim(ts[start:i])
		var body []Token
		hasBody := i < len(ts) && ts[i].Kind == Brace
		if hasBody {
			body = ts[i].Args
		}
		i++
		if at {
			p.atRule(prelude[0].Text, trim(prelude[1:]), body, hasBody, parent, media, layer)
			continue
		}
		if !hasBody {
			return
		}
		if sels, err := parseSelectorList(prelude, parent, parent != nil); err == nil {
			p.style(sels, body, media, layer)
		}
	}
}

func (p *sheetParser) atRule(name string, prelude, body []Token, hasBody bool, parent []Selector, media []mediaList, layer string) {
	inner := func(media []mediaList, layer string) {
		if parent != nil {
			p.style(parent, body, media, layer)
		} else {
			p.rules(body, nil, media, layer)
		}
	}
	switch name {
	case "import":
		if len(prelude) > 0 && (prelude[0].Kind == URL || prelude[0].Kind == String) {
			u := prelude[0].Text
			if prelude[0].Kind == String && p.base != "" {
				u = ResolveURL(p.base, u)
			}
			p.sheet.Imports = append(p.sheet.Imports, Import{URL: u, Media: Serialize(prelude[1:])})
		}
	case "media":
		if hasBody {
			inner(append(media[:len(media):len(media)], parseMedia(prelude)), layer)
		}
	case "supports":
		if hasBody && supports(prelude) {
			inner(media, layer)
		}
	case "layer":
		full := func(n string) string {
			if layer != "" {
				return layer + "." + n
			}
			return n
		}
		if !hasBody {
			for _, n := range split(prelude, Comma) {
				p.addLayer(full(Serialize(n)))
			}
			return
		}
		n := Serialize(prelude)
		if n == "" {
			n = "(anonymous)"
		}
		p.addLayer(full(n))
		inner(media, full(n))
	case "font-face":
		p.fontFace(body)
	case "keyframes", "-webkit-keyframes", "-moz-keyframes":
		if len(prelude) == 1 {
			p.keyframes(prelude[0].Text, body)
		}
	}
}

func (p *sheetParser) addLayer(n string) {
	for _, l := range p.sheet.layers {
		if l == n {
			return
		}
	}
	p.sheet.layers = append(p.sheet.layers, n)
}

func (p *sheetParser) style(sels []Selector, body []Token, media []mediaList, layer string) {
	r := &Rule{Sels: sels, media: media, layer: layer}
	flush := func() {
		if len(r.Decls) > 0 {
			p.sheet.Rules = append(p.sheet.Rules, r)
			r = &Rule{Sels: sels, media: media, layer: layer}
		}
	}
	for i := 0; i < len(body); {
		if k := body[i].Kind; k == Space || k == Semi {
			i++
			continue
		}
		start := i
		custom := body[i].Kind == Ident && strings.HasPrefix(body[i].Text, "--")
		for i < len(body) && body[i].Kind != Semi && (body[i].Kind != Brace || custom) {
			i++
		}
		if i < len(body) && body[i].Kind == Brace {
			i++
			flush()
			p.rules(body[start:i], sels, media, layer)
			continue
		}
		r.Decls = append(r.Decls, parseDeclaration(trim(body[start:i]))...)
	}
	flush()
}

func parseDeclaration(ts []Token) []Decl {
	if len(ts) < 2 || ts[0].Kind != Ident {
		return nil
	}
	c := 1
	if ts[c].Kind == Space {
		c++
	}
	if c >= len(ts) || ts[c].Kind != Colon {
		return nil
	}
	val := trim(ts[c+1:])
	important := false
	if n := len(val); n >= 2 && val[n-1].is("important") {
		k := n - 2
		if val[k].Kind == Space {
			k--
		}
		if k >= 0 && val[k].delim("!") {
			important, val = true, trim(val[:k])
		}
	}
	ds := parseValue(ts[0].Text, val)
	for i := range ds {
		ds[i].Important = important
	}
	return ds
}

func hasVar(ts []Token) bool {
	for i := range ts {
		if ts[i].Kind == Func && (ts[i].Text == "var" || ts[i].Text == "env") || ts[i].Args != nil && hasVar(ts[i].Args) {
			return true
		}
	}
	return false
}

// parseValue parses the value of a property, expanding shorthands. Invalid
// declarations yield nothing.
func parseValue(name string, val []Token) []Decl {
	if strings.HasPrefix(name, "--") {
		return []Decl{{Name: name, raw: val}}
	}
	name = strings.ToLower(name)
	p, sh := properties[name], shorthands[name]
	if p == nil && sh == nil && name != "all" || len(val) == 0 {
		return nil
	}
	if hasVar(val) {
		return []Decl{{Name: name, raw: val}}
	}
	val = words(val)
	if len(val) == 1 && val[0].Kind == Ident {
		switch w := strings.ToLower(val[0].Text); w {
		case "inherit", "initial", "unset", "revert", "revert-layer":
			var out []Decl
			for _, n := range Longhands(name) {
				out = append(out, Decl{Name: n, prop: properties[n], wide: w})
			}
			return out
		}
	}
	if p != nil {
		v, ok := p.parse(val)
		if !ok {
			return nil
		}
		return []Decl{{Name: name, prop: p, val: v}}
	}
	if sh == nil {
		return nil
	}
	longs, ok := sh(val)
	if !ok {
		return nil
	}
	var out []Decl
	for _, l := range longs {
		d := parseValue(l.name, l.val)
		if d == nil {
			return nil
		}
		out = append(out, d...)
	}
	return out
}

// Longhands returns the longhand names that a property name covers.
func Longhands(name string) []string {
	if name == "all" {
		return Properties
	}
	if properties[name] != nil {
		return []string{name}
	}
	sh := shorthands[name]
	if sh == nil {
		return nil
	}
	// Probe with values that the various grammars accept.
	for _, probe := range []string{"0", "none", "normal", "auto", "1px solid red", "red", "0 0 0 red", "1px a", "row", "stretch"} {
		if l, ok := sh(words(Tokenize(probe))); ok {
			var out []string
			for _, d := range l {
				out = append(out, Longhands(d.name)...)
			}
			return out
		}
	}
	return nil
}

// Supported reports whether the declaration would be accepted.
func Supported(name, value string) bool {
	return strings.HasPrefix(name, "--") || parseValue(name, trim(Tokenize(value))) != nil
}

// ParseDecls parses the content of a style attribute.
func ParseDecls(src, base string) []Decl {
	ts := Tokenize(src)
	(&sheetParser{base: base}).absolutize(ts)
	var out []Decl
	for _, d := range split(ts, Semi) {
		out = append(out, parseDeclaration(d)...)
	}
	return out
}

func (p *sheetParser) fontFace(body []Token) {
	f := FontFace{Weight: 400}
	for _, d := range split(body, Semi) {
		w := words(d)
		if len(w) < 3 || w[0].Kind != Ident || w[1].Kind != Colon {
			continue
		}
		v := w[2:]
		switch strings.ToLower(w[0].Text) {
		case "font-family":
			if fam, ok := parseFamily(v); ok {
				f.Family = fam[0]
			}
		case "font-weight":
			if x, ok := properties["font-weight"].parse(v[:1]); ok {
				f.Weight = x.(int)
			}
		case "font-style":
			f.Italic = v[0].is("italic") || v[0].is("oblique")
		case "src":
			for _, s := range split(v, Comma) {
				if len(s) == 0 {
					continue
				}
				if s[0].Kind == URL {
					f.URLs = append(f.URLs, s[0].Text)
				} else if s[0].Kind == Func && s[0].Text == "local" && len(s[0].Args) > 0 {
					f.Local = append(f.Local, strings.Trim(Serialize(s[0].Args), `"`))
				}
			}
		}
	}
	if f.Family != "" {
		p.sheet.FontFaces = append(p.sheet.FontFaces, f)
	}
}

func (p *sheetParser) keyframes(name string, body []Token) {
	var out []Keyframe
	start := 0
	for i := range body {
		if body[i].Kind != Brace {
			continue
		}
		var decls []Decl
		for _, d := range split(body[i].Args, Semi) {
			decls = append(decls, parseDeclaration(d)...)
		}
		for _, s := range split(body[start:i], Comma) {
			if len(s) != 1 {
				continue
			}
			off := s[0].Num / 100
			if s[0].is("to") {
				off = 1
			} else if !s[0].is("from") && s[0].Kind != Pct {
				continue
			}
			// Keep the list ordered by offset.
			k := len(out)
			for k > 0 && out[k-1].Offset > off {
				k--
			}
			out = append(out, Keyframe{})
			copy(out[k+1:], out[k:])
			out[k] = Keyframe{Offset: off, Decls: decls}
		}
		start = i + 1
	}
	p.sheet.Keyframes[name] = out
}

// ---- @supports

func supports(ts []Token) bool {
	return condition(ts, func(t Token) bool {
		if t.Kind == Func {
			if t.Text == "selector" {
				_, err := parseSelectorList(trim(t.Args), nil, false)
				return err == nil
			}
			return false
		}
		return len(parseDeclaration(trim(t.Args))) > 0
	})
}

// condition evaluates "not", "and" and "or" over parenthesised terms.
func condition(ts []Token, term func(Token) bool) bool {
	ts = words(ts)
	res, op, neg := true, "and", false
	for _, t := range ts {
		switch {
		case t.is("not"):
			neg = true
		case t.is("and"), t.is("or"):
			op = strings.ToLower(t.Text)
		case t.Kind == Paren || t.Kind == Func:
			var v bool
			inner := words(t.Args)
			if t.Kind == Paren && len(inner) > 0 && (inner[0].Kind == Paren || inner[0].is("not") || inner[0].Kind == Func) {
				v = condition(inner, term)
			} else {
				v = term(t)
			}
			if neg {
				v, neg = !v, false
			}
			if op == "and" {
				res = res && v
			} else {
				res = res || v
			}
		default:
			return false
		}
	}
	return res
}

// ---- media queries

// Media describes the output device.
type Media struct {
	W, H float64
	DPR  float64
	Dark bool
}

type mediaList [][]Token

func parseMedia(ts []Token) mediaList {
	if len(trim(ts)) == 0 {
		return nil
	}
	var m mediaList
	for _, q := range split(ts, Comma) {
		m = append(m, words(q))
	}
	return m
}

// MatchMedia evaluates a media query list.
func (m Media) Match(query string) bool { return parseMedia(Tokenize(query)).match(m) }

func (l mediaList) match(m Media) bool {
	if len(l) == 0 {
		return true
	}
	for _, q := range l {
		neg := len(q) > 0 && q[0].is("not") && len(q) > 1 && q[1].Kind == Ident
		if neg {
			q = q[1:]
		} else if len(q) > 0 && q[0].is("only") {
			q = q[1:]
		}
		ok := true
		if len(q) > 0 && q[0].Kind == Ident && !q[0].is("not") {
			ok = q[0].is("all") || q[0].is("screen")
			q = q[1:]
			if len(q) > 0 && q[0].is("and") {
				q = q[1:]
			}
		}
		if ok && len(q) > 0 {
			ok = condition(q, m.feature)
		}
		if ok != neg {
			return true
		}
	}
	return false
}

func (m Media) feature(t Token) bool {
	w := words(t.Args)
	if len(w) == 0 {
		return false
	}
	x := &context{em: 16, rem: 16, lh: 19, vw: m.W, vh: m.H}
	val := func(ts []Token) (float64, bool) {
		if len(ts) == 3 && ts[1].delim("/") && ts[2].Num != 0 {
			return ts[0].Num / ts[2].Num, true
		}
		if len(ts) != 1 {
			return 0, false
		}
		if ts[0].Kind == Dim && (ts[0].Unit == "dppx" || ts[0].Unit == "x") {
			return ts[0].Num, true
		}
		if ts[0].Kind == Dim && ts[0].Unit == "dpi" {
			return ts[0].Num / 96, true
		}
		l, ok := parseNumeric(ts[0])
		return l.compute(x).V, ok
	}
	get := func(name string) (float64, bool) {
		switch name {
		case "width", "device-width":
			return m.W, true
		case "height", "device-height":
			return m.H, true
		case "aspect-ratio":
			return m.W / m.H, true
		case "resolution", "-webkit-device-pixel-ratio":
			return m.DPR, true
		case "color":
			return 8, true
		}
		return 0, false
	}
	if w[0].Kind == Ident {
		name := strings.ToLower(w[0].Text)
		if len(w) == 1 {
			if v, ok := get(name); ok {
				return v != 0
			}
			return name == "hover" || name == "pointer" || name == "any-hover"
		}
		if w[1].Kind == Colon {
			v := w[2:]
			if len(v) == 0 {
				return false
			}
			switch name {
			case "orientation":
				return v[0].is("portrait") == (m.H >= m.W)
			case "prefers-color-scheme":
				return v[0].is("dark") == m.Dark
			case "prefers-reduced-motion", "prefers-contrast", "prefers-reduced-transparency", "forced-colors", "inverted-colors":
				return v[0].is("no-preference") || v[0].is("none")
			case "hover", "any-hover":
				return v[0].is("hover")
			case "pointer", "any-pointer":
				return v[0].is("fine")
			case "scripting":
				return v[0].is("enabled")
			case "update":
				return v[0].is("fast")
			}
			n, ok := val(v)
			if !ok {
				return false
			}
			cmp := byte('=')
			if r, ok := strings.CutPrefix(name, "min-"); ok {
				name, cmp = r, '>'
			} else if r, ok := strings.CutPrefix(name, "max-"); ok {
				name, cmp = r, '<'
			} else if name == "-webkit-min-device-pixel-ratio" {
				name, cmp = "resolution", '>'
			}
			have, ok := get(name)
			switch cmp {
			case '>':
				return ok && have >= n
			case '<':
				return ok && have <= n
			}
			return ok && have == n
		}
	}
	// Range syntax: (400px <= width < 900px).
	var parts [][]Token
	var ops []string
	start := 0
	for i := 0; i < len(w); i++ {
		if w[i].delim("<") || w[i].delim(">") || w[i].delim("=") {
			parts = append(parts, w[start:i])
			op := w[i].Text
			if i+1 < len(w) && w[i+1].delim("=") {
				i++
				op += "="
			}
			ops = append(ops, op)
			start = i + 1
		}
	}
	parts = append(parts, w[start:])
	if len(ops) == 0 {
		return false
	}
	num := func(ts []Token) (float64, bool) {
		if len(ts) == 1 && ts[0].Kind == Ident {
			return get(strings.ToLower(ts[0].Text))
		}
		return val(ts)
	}
	for i, op := range ops {
		a, ok1 := num(parts[i])
		b, ok2 := num(parts[i+1])
		if !ok1 || !ok2 {
			return false
		}
		if !map[string]bool{"<": a < b, "<=": a <= b, ">": a > b, ">=": a >= b, "=": a == b}[op] {
			return false
		}
	}
	return true
}
