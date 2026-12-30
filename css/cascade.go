package css

import (
	"sort"
	"strings"

	"gotogay/dom"
)

// Engine matches rules against elements and computes styles.
type Engine struct {
	media  Media
	sheets []*Sheet
	ua     *Sheet

	index     ruleIndex
	keyframes map[string][]Keyframe
	rootSize  float64
	inline    map[string][]Decl

	// Base resolves URLs in style attributes.
	Base string
	// UsesHover is set when a rule depends on the pointer position.
	UsesHover bool
}

type entry struct {
	rule  *Rule
	sel   *Selector
	layer int
}

type ruleIndex struct {
	id, class, tag map[string][]entry
	other          []entry
}

func NewEngine() *Engine {
	e := &Engine{ua: ParseSheet(uaSheet, ""), inline: map[string][]Decl{}, rootSize: 16}
	for _, r := range e.ua.Rules {
		r.ua = true
	}
	return e
}

// Update sets the author sheets (in cascade order) and media, rebuilding the
// rule index.
func (e *Engine) Update(sheets []*Sheet, m Media) {
	e.sheets, e.media = sheets, m
	e.keyframes = map[string][]Keyframe{}
	e.index = ruleIndex{id: map[string][]entry{}, class: map[string][]entry{}, tag: map[string][]entry{}}
	e.UsesHover = false
	layers := map[string]int{}
	for _, s := range sheets {
		for _, l := range s.layers {
			if _, ok := layers[l]; !ok {
				layers[l] = len(layers) + 1
			}
		}
	}
	order := 0
	for _, s := range append([]*Sheet{e.ua}, sheets...) {
		for _, r := range s.Rules {
			order++
			r.order = order
			ok := true
			for _, q := range r.media {
				ok = ok && q.match(m)
			}
			if !ok {
				continue
			}
			layer := len(layers) + 1 // unlayered rules win
			if r.layer != "" {
				layer = layers[r.layer]
			}
			for i := range r.Sels {
				e.add(entry{r, &r.Sels[i], layer})
			}
		}
		for k, v := range s.Keyframes {
			e.keyframes[k] = v
		}
	}
}

func (e *Engine) Media() Media { return e.media }

func (e *Engine) add(en entry) {
	if !en.rule.ua && !e.UsesHover {
		e.UsesHover = usesHover(en.sel)
	}
	switch c := &en.sel.Parts[0]; {
	case c.id != "":
		e.index.id[c.id] = append(e.index.id[c.id], en)
	case len(c.classes) > 0:
		e.index.class[c.classes[0]] = append(e.index.class[c.classes[0]], en)
	case c.tag != "":
		e.index.tag[c.tag] = append(e.index.tag[c.tag], en)
	default:
		e.index.other = append(e.index.other, en)
	}
}

func usesHover(s *Selector) bool {
	for i := range s.Parts {
		for _, p := range s.Parts[i].pseudos {
			if p.name == "hover" || p.name == "active" {
				return true
			}
			for k := range p.list {
				if usesHover(&p.list[k]) {
					return true
				}
			}
		}
	}
	return false
}

// Cascade levels, lowest priority first.
const (
	levelUA = iota
	levelHint
	levelAuthor
	levelInline
	levelAuthorImportant
	levelInlineImportant
	levelUAImportant
)

type matched struct {
	decls     []Decl
	level     int
	layer     int
	spec      Specificity
	order     int
	important bool // use only the important declarations, else only the others
}

func (e *Engine) collect(n *dom.Node) map[string][]matched {
	var out map[string][]matched
	try := func(list []entry) {
		for _, en := range list {
			if !en.sel.match(n, nil) {
				continue
			}
			r := en.rule
			m := matched{decls: r.Decls, level: levelAuthor, layer: en.layer, spec: en.sel.Spec, order: r.order}
			if r.ua {
				m.level = levelUA
			}
			if out == nil {
				out = map[string][]matched{}
			}
			ps := en.sel.Pseudo
			out[ps] = append(out[ps], m)
			for i := range r.Decls {
				if r.Decls[i].Important {
					m.important = true
					m.layer = -m.layer // earlier layers win when important
					m.level = levelAuthorImportant
					if r.ua {
						m.level = levelUAImportant
					}
					out[ps] = append(out[ps], m)
					break
				}
			}
		}
	}
	if id := n.ID(); id != "" {
		try(e.index.id[id])
	}
	for _, c := range n.Classes() {
		try(e.index.class[c])
	}
	try(e.index.tag[n.Tag])
	try(e.index.other)
	return out
}

// Compute returns the style of an element, including its pseudo-elements.
func (e *Engine) Compute(n *dom.Node, parent *Style) *Style {
	isRoot := n.Parent != nil && n.Parent.Type == dom.DocumentNode
	if isRoot {
		e.rootSize = 16
	}
	all := e.collect(n)
	own := all[""]
	if h := presentationHints(n); h != nil {
		own = append(own, matched{decls: h, level: levelHint})
	}
	if src := n.Get("style"); src != "" {
		d := e.inlineDecls(src)
		own = append(own, matched{decls: d, level: levelInline}, matched{decls: d, level: levelInlineImportant, important: true})
	}
	track := n.Control != nil || n.Tag == "button"
	s := e.cascade(own, parent, n, track)
	if isRoot {
		e.rootSize = s.FontSize
	}
	for name, m := range all {
		if name == "" {
			continue
		}
		if s.Pseudos == nil {
			s.Pseudos = map[string]*Style{}
		}
		p := e.cascade(m, s, nil, false)
		blockify(p, s)
		s.Pseudos[name] = p
	}
	return s
}

func (e *Engine) inlineDecls(src string) []Decl {
	d, ok := e.inline[src]
	if !ok {
		if len(e.inline) > 4096 {
			clear(e.inline)
		}
		d = ParseDecls(src, e.Base)
		e.inline[src] = d
	}
	return d
}

func (e *Engine) context(em float64, s *Style) *context {
	lh := s.LineHeightPx()
	if lh < 0 {
		lh = em * 1.2
	}
	return &context{em: em, rem: e.rootSize, lh: lh, vw: e.media.W, vh: e.media.H}
}

func (e *Engine) cascade(ms []matched, parent *Style, n *dom.Node, track bool) *Style {
	sort.SliceStable(ms, func(i, j int) bool {
		a, b := &ms[i], &ms[j]
		if a.level != b.level {
			return a.level < b.level
		}
		if a.layer != b.layer {
			return a.layer < b.layer
		}
		if a.spec != b.spec {
			return a.spec.less(b.spec)
		}
		return a.order < b.order
	})
	s := NewStyle(parent, "inline")
	var list []*Decl
	author := len(ms)
	first := 0 // index in list of the first author declaration
	vars := false
	for i := range ms {
		if ms[i].level >= levelAuthor && ms[i].level != levelUAImportant && author == len(ms) {
			author, first = i, len(list)
		}
		for k := range ms[i].decls {
			d := &ms[i].decls[k]
			if d.Important != ms[i].important {
				continue
			}
			vars = vars || strings.HasPrefix(d.Name, "--")
			list = append(list, d)
		}
	}
	if author == len(ms) {
		first = len(list)
	}
	if vars {
		s.vars = e.customProps(list, parent)
	}
	// Parse declarations whose var() references can now be substituted.
	expanded := false
	for _, d := range list {
		expanded = expanded || d.raw != nil && d.prop == nil && !strings.HasPrefix(d.Name, "--")
	}
	if expanded {
		var out []*Decl
		nf := -1
		for i, d := range list {
			if i == first {
				nf = len(out)
			}
			if d.raw == nil || strings.HasPrefix(d.Name, "--") {
				out = append(out, d)
				continue
			}
			var ds []Decl
			if v, ok := substitute(d.raw, s.vars, 0); ok {
				ds = parseValue(d.Name, trim(v))
			}
			if ds == nil { // invalid at computed-value time
				for _, l := range Longhands(d.Name) {
					ds = append(ds, Decl{Name: l, prop: properties[l], wide: "unset"})
				}
			}
			for k := range ds {
				out = append(out, &ds[k])
			}
		}
		if nf < 0 {
			nf = len(out)
		}
		list, first = out, nf
	}
	if parent == nil {
		parent = initial
	}
	em := parent.FontSize
	x := e.context(em, parent)
	for _, d := range list {
		if d.prop != nil && d.prop.name == "font-size" {
			// Percentages and em are relative to the parent.
			e.apply(s, d, parent, x)
		}
	}
	x = e.context(s.FontSize, s)
	for i, d := range list {
		if d.prop == nil || d.prop.name == "font-size" {
			continue
		}
		e.apply(s, d, parent, x)
		if track && i >= first {
			if s.set == nil {
				s.set = map[string]bool{}
			}
			s.set[d.prop.name] = true
		}
	}
	fixup(s)
	return s
}

func (e *Engine) apply(s *Style, d *Decl, parent *Style, x *context) {
	switch d.wide {
	case "":
		x.weight = parent.FontWeight
		d.prop.apply(s, d.val, x)
	case "inherit":
		d.prop.copy(s, parent)
	case "initial":
		d.prop.copy(s, initial)
	default: // unset, revert
		if d.prop.inherited {
			d.prop.copy(s, parent)
		} else {
			d.prop.copy(s, initial)
		}
	}
}

func fixup(s *Style) {
	if s.TextAlign == "-webkit-center" && (s.Display == "table" || s.Display == "inline-table") {
		s.TextAlign = "start" // <center> positions tables, not their text
	}
	if s.Overflow[0] != s.Overflow[1] {
		// "visible" cannot be combined with a scrollable axis.
		for i := range s.Overflow {
			if o := s.Overflow[1-i]; s.Overflow[i] == "visible" && o != "visible" && o != "clip" {
				s.Overflow[i] = "auto"
			}
		}
	}
	for i := range s.Overflow {
		if s.Overflow[i] == "overlay" {
			s.Overflow[i] = "auto"
		}
	}
	switch s.Float {
	case "inline-start":
		s.Float = "left"
	case "inline-end":
		s.Float = "right"
	}
	if s.Position == "absolute" || s.Position == "fixed" {
		s.Float = "none"
	}
	if s.Float != "none" || s.Position == "absolute" || s.Position == "fixed" {
		s.Display = blockLevel(s.Display)
	}
	if s.Display == "-webkit-box" && s.LineClamp > 0 {
		s.Display = "block"
	} else if s.Display == "-webkit-box" {
		s.Display = "flex"
	} else if s.Display == "-webkit-inline-box" {
		s.Display = "inline-flex"
	}
	if s.WordBreak == "break-word" {
		s.WordBreak, s.OverflowWrap = "normal", "anywhere"
	}
}

func blockLevel(d string) string {
	switch d {
	case "inline", "inline-block", "table-row", "table-cell", "table-row-group", "table-header-group",
		"table-footer-group", "table-caption", "table-column", "table-column-group":
		return "block"
	case "inline-flex":
		return "flex"
	case "inline-grid":
		return "grid"
	case "inline-table":
		return "table"
	}
	return d
}

// blockify applies the display adjustment for flex and grid items.
func blockify(s, parent *Style) {
	switch parent.Display {
	case "flex", "inline-flex", "grid", "inline-grid":
		s.Display = blockLevel(s.Display)
	}
}

// Blockify adjusts s for its place as a child of parent.
func Blockify(s, parent *Style) {
	if parent != nil {
		blockify(s, parent)
	}
}

// ---- custom properties

func (e *Engine) customProps(list []*Decl, parent *Style) map[string][]Token {
	vars := map[string][]Token{}
	if parent != nil {
		for k, v := range parent.vars {
			vars[k] = v
		}
	}
	own := map[string]bool{}
	for _, d := range list {
		if !strings.HasPrefix(d.Name, "--") {
			continue
		}
		if len(d.raw) == 1 && (d.raw[0].is("inherit") || d.raw[0].is("unset")) {
			delete(vars, d.Name)
			if parent != nil && parent.vars[d.Name] != nil {
				vars[d.Name] = parent.vars[d.Name]
			}
			continue
		}
		if len(d.raw) == 1 && d.raw[0].is("initial") {
			delete(vars, d.Name)
			continue
		}
		v := d.raw
		if v == nil {
			v = []Token{}
		}
		vars[d.Name] = v
		own[d.Name] = true
	}
	res := map[string][]Token{}
	for k := range own {
		if hasVar(vars[k]) {
			if v, ok := substitute(vars[k], vars, 0); ok {
				res[k] = v
			} else {
				res[k] = nil
			}
		}
	}
	for k, v := range res {
		if v == nil {
			delete(vars, k)
		} else {
			vars[k] = v
		}
	}
	return vars
}

// substitute replaces var() references. The depth limit breaks cycles.
func substitute(ts []Token, vars map[string][]Token, depth int) ([]Token, bool) {
	if depth > 24 {
		return nil, false
	}
	out := make([]Token, 0, len(ts))
	for _, t := range ts {
		if t.Kind == Func && (t.Text == "var" || t.Text == "env") {
			var name string
			var fallback []Token
			hasFallback := false
			for i, a := range t.Args {
				if a.Kind == Comma {
					fallback, hasFallback = trim(t.Args[i+1:]), true
					break
				}
				if a.Kind == Ident {
					name = a.Text
				}
			}
			v, ok := vars[name]
			if ok {
				v, ok = substitute(v, vars, depth+1)
			}
			if !ok {
				if !hasFallback {
					return nil, false
				}
				if v, ok = substitute(fallback, vars, depth+1); !ok {
					return nil, false
				}
			}
			out = append(out, v...)
			if len(out) > 100000 { // exponential expansion
				return nil, false
			}
			continue
		}
		if t.Args != nil {
			a, ok := substitute(t.Args, vars, depth)
			if !ok {
				return nil, false
			}
			t.Args = a
		}
		out = append(out, t)
	}
	return out, true
}

// ---- presentational attributes

func presentationHints(n *dom.Node) []Decl {
	var out []Decl
	add := func(name string, val []Token) { out = append(out, parseValue(name, val)...) }
	dim := func(attr, prop string) {
		v := strings.TrimSpace(n.Get(attr))
		if v == "" {
			return
		}
		ts := Tokenize(v)
		if len(ts) == 0 {
			return
		}
		switch t := ts[0]; t.Kind {
		case Num, Dim:
			add(prop, []Token{{Kind: Dim, Num: t.Num, Text: t.Text, Unit: "px"}})
		case Pct:
			add(prop, ts[:1])
		}
	}
	for _, a := range n.Attrs {
		switch a.Name {
		case "width", "height":
			switch n.Tag {
			case "img", "table", "td", "th", "col", "canvas", "video", "iframe", "svg", "embed", "object", "hr":
				if !(n.Tag == "canvas") {
					dim(a.Name, a.Name)
				}
			case "input":
				if n.Get("type") == "image" {
					dim(a.Name, a.Name)
				}
			}
		case "bgcolor":
			add("background-color", legacyColor(a.Value))
		case "background":
			if n.Tag == "body" || n.Tag == "table" || n.Tag == "td" {
				add("background-image", []Token{{Kind: URL, Text: a.Value}})
			}
		case "color":
			if n.Tag == "font" {
				add("color", legacyColor(a.Value))
			}
		case "text":
			if n.Tag == "body" {
				add("color", legacyColor(a.Value))
			}
		case "face":
			if n.Tag == "font" {
				add("font-family", Tokenize(a.Value))
			}
		case "size":
			if n.Tag == "font" {
				k := map[string]string{"1": "x-small", "2": "small", "3": "medium", "4": "large", "5": "x-large", "6": "xx-large", "7": "xxx-large", "+1": "larger", "-1": "smaller"}[a.Value]
				if k != "" {
					add("font-size", ident(k))
				}
			}
		case "align":
			v := strings.ToLower(a.Value)
			switch n.Tag {
			case "img", "table":
				if v == "left" || v == "right" {
					add("float", ident(v))
				} else if v == "center" {
					add("margin-left", ident("auto"))
					add("margin-right", ident("auto"))
				}
			case "td", "th", "tr", "p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "tbody", "thead":
				if v == "center" && n.Tag == "div" {
					v = "-webkit-center"
				}
				add("text-align", ident(v))
			}
		case "valign":
			add("vertical-align", ident(strings.ToLower(a.Value)))
		case "nowrap":
			add("white-space", ident("nowrap"))
		case "border":
			if n.Tag == "table" && a.Value != "0" || n.Tag == "img" {
				v := a.Value
				if v == "" {
					v = "1"
				}
				add("border", Tokenize(v+"px solid gray"))
			}
		case "cellspacing":
			dim(a.Name, "border-spacing")
		case "dir":
			if v := strings.ToLower(a.Value); v == "rtl" || v == "ltr" {
				add("direction", ident(v))
			}
		case "type":
			if n.Tag == "ol" || n.Tag == "li" {
				k := map[string]string{"1": "decimal", "a": "lower-alpha", "A": "upper-alpha", "i": "lower-roman", "I": "upper-roman"}[a.Value]
				if k != "" {
					add("list-style-type", ident(k))
				}
			}
		}
	}
	// Cells take padding and borders from their table's attributes.
	if n.Tag == "td" || n.Tag == "th" {
		if t := n.Closest("table"); t != nil {
			if p, ok := t.Attr("cellpadding"); ok {
				add("padding", Tokenize(p+"px"))
			}
			if b, ok := t.Attr("border"); ok && b != "0" {
				add("border", Tokenize("1px solid gray"))
			}
		}
	}
	return out
}

func legacyColor(s string) []Token {
	s = strings.TrimSpace(s)
	if _, ok := ParseColor(s); !ok {
		if _, ok := ParseColor("#" + s); ok {
			s = "#" + s
		}
	}
	return Tokenize(s)
}

// ---- animation support

// Keyframes returns the named @keyframes rule.
func (e *Engine) Keyframes(name string) []Keyframe { return e.keyframes[name] }

// Sample returns base with an animation's keyframes applied at progress p.
// Easing is applied between each pair of keyframes. The second result reports
// whether any affected property changes geometry.
func (e *Engine) Sample(base, parent *Style, frames []Keyframe, p float64, ease Easing) (*Style, bool) {
	out := *base
	if parent == nil {
		parent = initial
	}
	type point struct {
		off float64
		st  *Style
	}
	styles := make([]*Style, len(frames))
	names := map[string]bool{}
	has := make([]map[string]bool, len(frames))
	x := e.context(base.FontSize, base)
	for i, f := range frames {
		st := *base
		has[i] = map[string]bool{}
		for k := range f.Decls {
			ds := f.Decls[k : k+1]
			if ds[0].raw != nil && ds[0].prop == nil {
				v, ok := substitute(ds[0].raw, base.vars, 0)
				if !ok {
					continue
				}
				ds = parseValue(ds[0].Name, trim(v))
			}
			for j := range ds {
				if ds[j].prop != nil {
					e.apply(&st, &ds[j], parent, x)
					names[ds[j].prop.name], has[i][ds[j].prop.name] = true, true
				}
			}
		}
		styles[i] = &st
	}
	geometry := false
	for name := range names {
		pr := properties[name]
		geometry = geometry || !pr.paintOnly
		from, to := point{0, base}, point{1, base}
		for i, f := range frames {
			if !has[i][name] {
				continue
			}
			if f.Offset <= p {
				from = point{f.Offset, styles[i]}
			} else {
				to = point{f.Offset, styles[i]}
				break
			}
		}
		if p >= 1 && from.off >= 1 {
			pr.copy(&out, from.st)
			continue
		}
		t := 0.0
		if to.off > from.off {
			t = ease.At((p - from.off) / (to.off - from.off))
		}
		Interpolate(&out, from.st, to.st, name, t)
	}
	return &out, geometry
}

// Interpolate sets one property of dst to a point between a and b.
func Interpolate(dst, a, b *Style, name string, t float64) {
	p := properties[name]
	switch {
	case p.interp != nil:
		p.interp(dst, a, b, t)
	case name == "visibility" && t > 0 && t < 1 || t >= 0.5 && name != "visibility" || t >= 1:
		src := b
		if name == "visibility" && b.Visibility != "visible" && t < 1 {
			src = a
		}
		p.copy(dst, src)
	default:
		p.copy(dst, a)
	}
}

// PaintOnly reports whether the property never affects layout.
func PaintOnly(name string) bool { p := properties[name]; return p != nil && p.paintOnly }

// TransitionFor returns the transition that applies to a longhand.
func (s *Style) TransitionFor(name string) (Transition, bool) {
	for i := len(s.Transitions) - 1; i >= 0; i-- {
		t := s.Transitions[i]
		if t.Duration+t.Delay <= 0 {
			continue
		}
		if t.Prop == "all" || t.Prop == name {
			return t, true
		}
		for _, l := range Longhands(t.Prop) {
			if l == name {
				return t, true
			}
		}
	}
	return Transition{}, false
}

// Changed lists the interpolable longhands that differ between two styles.
func Changed(a, b *Style) []string {
	var out []string
	for _, n := range Properties {
		if p := properties[n]; (p.interp != nil || n == "visibility") && !p.equal(a, b) {
			out = append(out, n)
		}
	}
	return out
}

// SameLayout reports whether two styles differ only in paint properties.
func SameLayout(a, b *Style) bool {
	for _, n := range Properties {
		if p := properties[n]; !p.paintOnly && !p.equal(a, b) {
			return false
		}
	}
	return true
}

// ---- access from scripts

// Value returns the computed value of a property as CSS text.
func (s *Style) Value(name string) string {
	if strings.HasPrefix(name, "--") {
		return Serialize(s.vars[name])
	}
	if p := properties[name]; p != nil {
		if c := p.str(s); c != "currentcolor" {
			return c
		}
		return s.Color.String()
	}
	switch name {
	case "flex-flow":
		return s.FlexDir + " " + s.FlexWrap
	}
	var parts []string
	for _, l := range Longhands(name) {
		parts = append(parts, s.Value(l))
	}
	if len(parts) == 4 && parts[1] == parts[3] {
		parts = parts[:3]
		if parts[0] == parts[2] {
			parts = parts[:2]
			if parts[0] == parts[1] {
				parts = parts[:1]
			}
		}
	}
	return strings.Join(parts, " ")
}

// InlineDecl is one source-level declaration of a style attribute.
type InlineDecl struct {
	Name, Value string
	Important   bool
}

// SplitInline breaks a style attribute into declarations, keeping only valid
// ones.
func SplitInline(src string) []InlineDecl {
	var out []InlineDecl
	for _, d := range split(Tokenize(src), Semi) {
		ds := parseDeclaration(d)
		if len(ds) == 0 {
			continue
		}
		i := 1
		for d[i].Kind != Colon {
			i++
		}
		name := d[0].Text
		if !strings.HasPrefix(name, "--") {
			name = strings.ToLower(name)
		}
		val := trim(d[i+1:])
		if ds[0].Important {
			for k := len(val) - 1; k >= 0; k-- {
				if val[k].delim("!") {
					val = trim(val[:k])
					break
				}
			}
		}
		for k := range out {
			if out[k].Name == name {
				out = append(out[:k], out[k+1:]...)
				break
			}
		}
		out = append(out, InlineDecl{name, Serialize(val), ds[0].Important})
	}
	return out
}

// InlineValue returns the value a style attribute gives to a property,
// looking through shorthands.
func InlineValue(src, name string) string {
	val := ""
	for _, d := range SplitInline(src) {
		if d.Name == name {
			val = d.Value
			continue
		}
		if sh := shorthands[d.Name]; sh != nil {
			if longs, ok := sh(words(Tokenize(d.Value))); ok {
				for _, l := range longs {
					if l.name == name {
						val = spaced(l.val)
					}
				}
			}
		}
	}
	return val
}

// KnownProperty reports whether name is a supported longhand or shorthand.
func KnownProperty(name string) bool { return properties[name] != nil || shorthands[name] != nil }
