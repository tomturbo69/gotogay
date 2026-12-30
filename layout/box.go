// Package layout turns a styled document into positioned boxes.
//
// Build creates a box tree from the DOM, and Layout assigns geometry. Every
// box is positioned relative to the border box of its Owner: the nearest
// enclosing non-inline box, or the containing block when absolutely
// positioned. Inline content lives in the Lines of its block container.
package layout

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/text"
)

type Kind uint8

const (
	Block    Kind = iota // block container
	Inline               // non-replaced inline box
	Text                 // run of text
	Replaced             // content with intrinsic size: images and drawn controls
	Break                // <br>
	Flex
	Grid
	Table
	TableGroup // row group
	TableRow
	TableCell
	TableCaption
)

const (
	top = iota
	right
	bottom
	left
)

// Box is a node of the box tree.
type Box struct {
	Kind     Kind
	Node     *dom.Node // element or text node; nil for anonymous boxes
	Pseudo   string    // set for boxes of generated content
	Style    *css.Style
	Parent   *Box
	Owner    *Box
	Children []*Box
	Text     string // Text boxes: content after white-space processing
	URL      string // Replaced boxes from generated content: image source

	X, Y, W, H              float64            // border box
	DX, DY                  float64            // relative positioning offset
	Margin, Border, Padding [4]float64         // used values
	Sides                   *[4]css.BorderSide // collapsed table borders, else nil
	Lines                   []*Line
	Marker                  *Marker
	Legend                  *Box    // of a fieldset
	ScrollW, ScrollH        float64 // scrollable overflow size
	// First and Last are the first and last baselines from the top of the
	// border box, or NaN.
	First, Last float64

	raw       string  // text before white-space processing
	inlineCtx bool    // children are inline-level
	atomic    bool    // inline-level but formatted as a unit
	center    bool    // content is centred vertically (buttons and inputs)
	cb        *Box    // containing block of an absolutely positioned box
	sx, sy    float64 // static position in Owner coordinates of sowner
	sowner    *Box
	items     []item
	hasItems  bool
	mm        *[2]float64 // cached min- and max-content widths
	last      key         // arguments of the most recent layout
	done      bool        // last is valid
	pure      bool        // no floats were involved
	defH      float64     // content height if definite, else -1
	sizes     map[key]size
	outBottom margins // bottom margins that escape the box
	optWidth  float64 // widest option of a <select>
	tbl       *tableInfo
	vshift    float64 // vertical alignment already applied to a cell's content
}

type key struct{ cbW, cbH, fw, fh float64 }
type size struct{ w, h, first, last float64 }

// Line is a line box; its position is relative to the block container.
type Line struct {
	X, Y, W, H float64
	Baseline   float64 // from the container's top border edge
	Frags      []Frag
}

// Frag is the part of an inline-level box on one line.
type Frag struct {
	Box         *Box
	X, Y, W, H  float64 // relative to the block container
	Base        float64 // baseline y, for text
	Run         *text.Run
	Start, End  int     // byte range of Box.Text
	First, Last bool    // the box starts or ends here (inline boxes)
	Extra       float64 // justification added to each space, already in W
}

// Marker is a list item marker outside the principal box.
type Marker struct {
	Kind  string // disc, circle, square, disclosure-open, disclosure-closed, image, or "" for text
	Run   *text.Run
	URL   string
	Style *css.Style
	W, H  float64
}

// Env supplies the environment that layout depends on.
type Env struct {
	Fonts        *text.Library
	ViewW, ViewH float64
	// Image returns the natural size of an image; ok is false while it is
	// not available, and failed is set when it never will be.
	Image func(url string) (w, h float64, ok, failed bool)
	// ImageURL returns the source chosen for an <img> element.
	ImageURL func(n *dom.Node) string
}

// Tree is a laid-out document.
type Tree struct {
	Root  *Box
	Boxes map[*dom.Node]*Box // principal box of each element
	Env   Env
	W, H  float64 // scrollable size of the page

	abs      []*Box
	stickies []*Box
	fonts    map[*css.Style]*fontInfo
	counters map[string][]int
	quotes   int
}

type fontInfo struct {
	spec       text.Spec
	m          text.Metrics
	space      float64
	asc, desc  float64 // including half-leading
	lineHeight float64
}

func (t *Tree) font(s *css.Style) *fontInfo {
	if f := t.fonts[s]; f != nil {
		return f
	}
	f := &fontInfo{spec: Spec(s)}
	f.m = t.Env.Fonts.Metrics(f.spec)
	f.space = t.Env.Fonts.Shape(" ", f.spec).Width
	f.lineHeight = s.LineHeightPx()
	if f.lineHeight < 0 {
		f.lineHeight = f.m.Ascent + f.m.Descent + f.m.Gap
	}
	half := (f.lineHeight - f.m.Ascent - f.m.Descent) / 2
	f.asc, f.desc = f.m.Ascent+half, f.m.Descent+half
	t.fonts[s] = f
	return f
}

// Spec returns the font selection for a style.
func Spec(s *css.Style) text.Spec {
	return text.Spec{Family: strings.Join(s.FontFamily, ","), Size: s.FontSize, Weight: s.FontWeight, Italic: s.Italic, SmallCaps: s.SmallCaps,
		Letter: s.LetterSpacing.Resolve(s.FontSize), Word: s.WordSpacing.Resolve(s.FontSize)}
}

func (b *Box) positioned() bool { return b.Style.Position != "static" }
func (b *Box) outOfFlow() bool {
	return b.Kind != Text && (b.Style.Position == "absolute" || b.Style.Position == "fixed")
}
func (b *Box) floating() bool {
	return b.Kind != Text && b.Style.Float != "none" && !b.outOfFlow()
}
func (b *Box) inlineLevel() bool {
	return b.Kind == Inline || b.Kind == Text || b.Kind == Break || b.atomic
}

// Atomic reports whether the box takes part in a line as a unit.
func (b *Box) Atomic() bool { return b.atomic }

// Scrolls reports whether the box clips and scrolls its content.
func (b *Box) Scrolls() bool {
	return b.Kind != Inline && b.Kind != Text && b.Style.Overflow[0] != "visible"
}

// ContentW and ContentH return the content box size.
func (b *Box) ContentW() float64 {
	return math.Max(0, b.W-b.Border[left]-b.Border[right]-b.Padding[left]-b.Padding[right])
}
func (b *Box) ContentH() float64 {
	return math.Max(0, b.H-b.Border[top]-b.Border[bottom]-b.Padding[top]-b.Padding[bottom])
}
func (b *Box) contentX() float64 { return b.Border[left] + b.Padding[left] }
func (b *Box) contentY() float64 { return b.Border[top] + b.Padding[top] }

// ---- box tree construction

func styleOf(n *dom.Node) *css.Style { s, _ := n.Style.(*css.Style); return s }

// Build creates the box tree. Styles must have been computed for every
// rendered element.
func Build(doc *dom.Document, env Env) *Tree {
	t := &Tree{Env: env, Boxes: map[*dom.Node]*Box{}, fonts: map[*css.Style]*fontInfo{}, counters: map[string][]int{}}
	root := doc.DocumentElement()
	if root == nil || styleOf(root) == nil || styleOf(root).Display == "none" {
		return t
	}
	t.Root = &Box{Kind: Block, Node: root, Style: styleOf(root), First: math.NaN(), Last: math.NaN()}
	switch t.Root.Style.Display {
	case "flex", "inline-flex":
		t.Root.Kind = Flex
	case "grid", "inline-grid":
		t.Root.Kind = Grid
	}
	t.Boxes[root] = t.Root
	pop := t.count(t.Root.Style)
	t.content(t.Root)
	pop()
	t.link(t.Root, nil, t.Root)
	return t
}

// count applies counter properties; the returned function ends the scope.
func (t *Tree) count(s *css.Style) func() {
	for _, c := range s.CounterReset {
		t.counters[c.Name] = append(t.counters[c.Name], c.N)
	}
	for _, c := range s.CounterInc {
		if len(t.counters[c.Name]) == 0 {
			t.counters[c.Name] = []int{0}
		}
		l := t.counters[c.Name]
		l[len(l)-1] += c.N
	}
	reset := s.CounterReset
	return func() {
		for _, c := range reset {
			if l := t.counters[c.Name]; len(l) > 0 {
				t.counters[c.Name] = l[:len(l)-1]
			}
		}
	}
}

// content fills in the children of an element's box.
func (t *Tree) content(b *Box) {
	n := b.Node
	if n.Tag == "ol" || n.Tag == "ul" || n.Tag == "menu" {
		start := 1
		if v, err := strconv.Atoi(n.Get("start")); err == nil {
			start = v
		} else if n.Has("reversed") {
			start = 0
			for c := n.FirstElement(); c != nil; c = c.NextElement() {
				if c.Tag == "li" {
					start++
				}
			}
		}
		step := 1
		if n.Has("reversed") {
			step = -1
		}
		t.counters["list-item"] = append(t.counters["list-item"], start-step)
		defer func() {
			l := t.counters["list-item"]
			t.counters["list-item"] = l[:len(l)-1]
		}()
	}
	if b.Style.Display == "list-item" {
		t.marker(b)
	}
	t.pseudo(b, "before")
	if !t.control(b) {
		for c := n.FirstChild; c != nil; c = c.Next {
			t.add(b, c)
		}
	}
	t.pseudo(b, "after")
	t.normalize(b)
}

func (t *Tree) add(b *Box, n *dom.Node) {
	if n.Type == dom.TextNode {
		b.Children = append(b.Children, &Box{Kind: Text, Node: n, Style: b.Style, raw: n.Data})
		return
	}
	if n.Type != dom.ElementNode {
		return
	}
	s := styleOf(n)
	if s == nil || s.Display == "none" {
		return
	}
	defer t.count(s)()
	if s.Display == "contents" {
		tmp := &Box{Kind: b.Kind, Node: n, Style: s}
		t.pseudo(tmp, "before")
		for c := n.FirstChild; c != nil; c = c.Next {
			t.add(tmp, c)
		}
		t.pseudo(tmp, "after")
		b.Children = append(b.Children, tmp.Children...)
		return
	}
	blockify(b, s)
	c := t.box(s)
	c.Node = n
	t.Boxes[n] = c
	b.Children = append(b.Children, c)
	switch n.Tag {
	case "br":
		c.Kind = Break
		return
	case "img":
		url := t.Env.ImageURL(n)
		_, _, _, failed := t.Env.Image(url)
		if alt := n.Get("alt"); (failed || url == "") && alt != "" {
			c.Children = []*Box{{Kind: Text, Style: s, raw: alt}}
			t.normalize(c)
			return
		}
		c.URL = url
		fallthrough
	case "video", "canvas", "iframe", "svg", "embed", "object", "audio":
		c.replace(s)
		return
	}
	t.content(c)
}

var flexParent = &css.Style{Display: "flex"}

// blockify turns the children of flex and grid containers into blocks.
func blockify(b *Box, s *css.Style) {
	if b.Kind == Flex || b.Kind == Grid {
		css.Blockify(s, flexParent)
	}
}

func (b *Box) replace(s *css.Style) {
	b.atomic = strings.HasPrefix(s.Display, "inline")
	b.Kind = Replaced
}

// box creates an empty box for a style's display type.
func (t *Tree) box(s *css.Style) *Box {
	b := &Box{Style: s, First: math.NaN(), Last: math.NaN()}
	switch s.Display {
	case "inline":
		b.Kind = Inline
	case "inline-block":
		b.atomic = true
	case "flex":
		b.Kind = Flex
	case "inline-flex":
		b.Kind, b.atomic = Flex, true
	case "grid":
		b.Kind = Grid
	case "inline-grid":
		b.Kind, b.atomic = Grid, true
	case "table":
		b.Kind = Table
	case "inline-table":
		b.Kind, b.atomic = Table, true
	case "table-row-group", "table-header-group", "table-footer-group":
		b.Kind = TableGroup
	case "table-row":
		b.Kind = TableRow
	case "table-cell":
		b.Kind = TableCell
	case "table-caption":
		b.Kind = TableCaption
	}
	return b
}

func (t *Tree) pseudo(b *Box, name string) {
	s := b.Style.Pseudos[name]
	if s == nil || s.ContentNone || s.Display == "none" {
		return
	}
	pop := t.count(s)
	defer pop()
	blockify(b, s)
	c := t.box(s)
	c.Node, c.Pseudo = b.Node, name
	var str strings.Builder
	flush := func() {
		if str.Len() > 0 {
			c.Children = append(c.Children, &Box{Kind: Text, Style: s, raw: str.String()})
			str.Reset()
		}
	}
	for _, it := range s.Content {
		switch it.Kind {
		case "string":
			str.WriteString(it.Text)
		case "attr":
			str.WriteString(b.Node.Get(it.Text))
		case "counter":
			str.WriteString(counterText(t.counter(it.Text), it.Type))
		case "counters":
			for i, v := range t.counters[it.Text] {
				if i > 0 {
					str.WriteString(it.Sep)
				}
				str.WriteString(counterText(v, it.Type))
			}
		case "open-quote", "close-quote":
			q := s.Quotes
			if len(q) < 2 {
				q = []string{"“", "”", "‘", "’"}
			}
			if it.Kind == "close-quote" {
				t.quotes = max(0, t.quotes-1)
			}
			i := min(t.quotes*2, len(q)/2*2-2)
			if it.Kind == "open-quote" {
				str.WriteString(q[i])
				t.quotes++
			} else {
				str.WriteString(q[i+1])
			}
		case "url":
			flush()
			im := &Box{Kind: Replaced, URL: it.Text, Style: css.NewStyle(s, "inline-block"), atomic: true, First: math.NaN(), Last: math.NaN()}
			c.Children = append(c.Children, im)
		}
	}
	flush()
	t.normalize(c)
	b.Children = append(b.Children, c)
}

func (t *Tree) counter(name string) int {
	if l := t.counters[name]; len(l) > 0 {
		return l[len(l)-1]
	}
	return 0
}

func roman(n int) string {
	if n <= 0 || n >= 4000 {
		return strconv.Itoa(n)
	}
	var b strings.Builder
	for _, r := range []struct {
		v int
		s string
	}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
		for n >= r.v {
			b.WriteString(r.s)
			n -= r.v
		}
	}
	return b.String()
}

func alphabetic(n int, first rune, count int) string {
	if n <= 0 {
		return strconv.Itoa(n)
	}
	s := ""
	for n > 0 {
		n--
		s = string(first+rune(n%count)) + s
		n /= count
	}
	return s
}

func counterText(n int, style string) string {
	switch style {
	case "none":
		return ""
	case "disc":
		return "•"
	case "circle":
		return "◦"
	case "square":
		return "▪"
	case "lower-roman":
		return roman(n)
	case "upper-roman":
		return strings.ToUpper(roman(n))
	case "lower-alpha", "lower-latin":
		return alphabetic(n, 'a', 26)
	case "upper-alpha", "upper-latin":
		return alphabetic(n, 'A', 26)
	case "lower-greek":
		return alphabetic(n, 'α', 24)
	case "decimal-leading-zero":
		if n >= 0 && n < 10 {
			return "0" + strconv.Itoa(n)
		}
	}
	return strconv.Itoa(n)
}

func (t *Tree) marker(b *Box) {
	if l := t.counters["list-item"]; len(l) > 0 && b.Node.Tag == "li" {
		if v, err := strconv.Atoi(b.Node.Get("value")); err == nil {
			l[len(l)-1] = v
		} else {
			step := 1
			if b.Node.Parent != nil && b.Node.Parent.Has("reversed") {
				step = -1
			}
			l[len(l)-1] += step
		}
	}
	s := b.Style.Pseudos["marker"]
	if s == nil {
		s = css.NewStyle(b.Style, "inline")
	}
	kind := b.Style.ListType
	if kind == "none" && s.ContentNone {
		return
	}
	m := &Marker{Style: s}
	txt := ""
	if !s.ContentNone {
		for _, it := range s.Content {
			if it.Kind == "string" {
				txt += it.Text
			} else if it.Kind == "counter" {
				txt += counterText(t.counter(it.Text), it.Type)
			}
		}
	} else if strings.HasPrefix(kind, `"`) {
		txt = strings.Trim(kind, `"`)
	} else {
		switch kind {
		case "disc", "circle", "square", "disclosure-open", "disclosure-closed":
			m.Kind = kind
			m.W, m.H = s.FontSize*0.35, s.FontSize*0.35
			if strings.HasPrefix(kind, "disclosure") {
				m.W, m.H = s.FontSize*0.6, s.FontSize*0.6
			}
		default:
			txt = counterText(t.counter("list-item"), kind) + ". "
		}
	}
	if b.Style.ListPos == "inside" {
		if m.Kind != "" {
			txt = map[string]string{"disc": "• ", "circle": "◦ ", "square": "▪ ", "disclosure-open": "▾ ", "disclosure-closed": "▸ "}[m.Kind]
		}
		c := &Box{Kind: Inline, Node: b.Node, Pseudo: "marker", Style: s}
		c.Children = []*Box{{Kind: Text, Style: s, raw: txt}}
		b.Children = append(b.Children, c)
		return
	}
	if txt != "" {
		m.Run = t.Env.Fonts.Shape(txt, Spec(s))
		m.W = m.Run.Width
	}
	b.Marker = m
}

// control creates the content of form controls. It reports whether the
// element's DOM children should be ignored.
func (t *Tree) control(b *Box) bool {
	n := b.Node
	inner := func(txt string, s *css.Style) {
		b.Children = append(b.Children, &Box{Kind: Text, Node: n, Pseudo: "value", Style: s, raw: txt})
	}
	switch n.Tag {
	case "button":
		b.center = b.Kind == Block
		return false
	case "progress", "meter":
		b.replace(b.Style)
		return true
	case "textarea", "input":
	case "select":
		b.center = true
		s := *b.Style
		s.WhiteSpace = "pre"
		label := ""
		if n.Control != nil && n.Control.Selected != nil {
			label = OptionLabel(n.Control.Selected)
		}
		n.Walk(func(c *dom.Node) bool {
			if c.Tag == "option" {
				b.optWidth = math.Max(b.optWidth, t.Env.Fonts.Shape(OptionLabel(c), Spec(&s)).Width)
			}
			return true
		})
		inner(label, &s)
		return true
	default:
		return false
	}
	value := ""
	if n.Control != nil {
		value = n.Control.Value
	}
	typ := strings.ToLower(n.Get("type"))
	if n.Tag == "input" {
		b.center = true
		switch typ {
		case "checkbox", "radio", "range", "color":
			b.replace(b.Style)
			return true
		case "image":
			b.URL = css.ResolveURL(n.Doc.URL, n.Get("src"))
			b.replace(b.Style)
			return true
		case "submit", "reset", "button":
			if !n.Has("value") && value == "" {
				value = map[string]string{"submit": "Submit", "reset": "Reset"}[typ]
			}
			inner(value, b.Style)
			return true
		case "file":
			inner("Choose File   No file chosen", b.Style)
			return true
		case "password":
			value = strings.Repeat("•", utf8.RuneCountInString(value))
		}
	}
	s := *b.Style
	if n.Tag == "input" {
		s.WhiteSpace = "pre"
	}
	if value == "" && n.Get("placeholder") != "" {
		p := &s
		if q := b.Style.Pseudos["placeholder"]; q != nil {
			c := *q
			c.WhiteSpace = s.WhiteSpace
			p = &c
		}
		b.Children = append(b.Children, &Box{Kind: Text, Node: n, Pseudo: "placeholder", Style: p, raw: n.Get("placeholder")})
		return true
	}
	// A trailing newline needs a line for the caret.
	if value == "" || strings.HasSuffix(value, "\n") {
		value += "\u200b"
	}
	inner(value, &s)
	return true
}

// OptionLabel returns the text shown for an <option>.
func OptionLabel(o *dom.Node) string {
	if l := o.Get("label"); l != "" {
		return l
	}
	return strings.Join(strings.Fields(o.Text()), " ")
}

func blank(b *Box) bool {
	if b.Kind != Text {
		return false
	}
	if ws := b.Style.WhiteSpace; ws != "normal" && ws != "nowrap" && !(ws == "pre-line" && !strings.Contains(b.raw, "\n")) {
		return b.raw == ""
	}
	return strings.Trim(b.raw, " \t\n\r\f") == ""
}

func (t *Tree) anonymous(parent *Box, k Kind, display string) *Box {
	return &Box{Kind: k, Style: css.NewStyle(parent.Style, display), First: math.NaN(), Last: math.NaN()}
}

// normalize inserts anonymous boxes so that every container has uniform
// children.
func (t *Tree) normalize(b *Box) {
	kids := b.Children
	// group wraps maximal runs of children matching pred.
	group := func(pred func(*Box) bool, wrap func() *Box) {
		var out []*Box
		var cur *Box
		for i, c := range kids {
			if blank(c) && cur != nil { // white space between wrapped boxes
				j := i + 1
				for j < len(kids) && blank(kids[j]) {
					j++
				}
				if j < len(kids) && pred(kids[j]) {
					continue
				}
			}
			if !pred(c) {
				if cur != nil {
					t.normalize(cur)
				}
				cur = nil
				out = append(out, c)
				continue
			}
			if cur == nil {
				cur = wrap()
				out = append(out, cur)
			}
			cur.Children = append(cur.Children, c)
		}
		if cur != nil {
			t.normalize(cur)
		}
		kids = out
	}
	drop := func() {
		out := kids[:0:0]
		for _, c := range kids {
			if !blank(c) {
				out = append(out, c)
			}
		}
		kids = out
	}
	isRow := func(c *Box) bool { return c.Kind == TableRow }
	isCell := func(c *Box) bool { return c.Kind == TableCell }
	switch b.Kind {
	case Table:
		drop()
		group(func(c *Box) bool {
			return c.Kind != TableGroup && c.Kind != TableRow && c.Kind != TableCaption && c.Style.Display != "table-column" && c.Style.Display != "table-column-group"
		},
			func() *Box { return t.anonymous(b, TableRow, "table-row") })
		group(isRow, func() *Box { return t.anonymous(b, TableGroup, "table-row-group") })
	case TableGroup:
		drop()
		group(func(c *Box) bool { return !isRow(c) }, func() *Box { return t.anonymous(b, TableRow, "table-row") })
	case TableRow:
		drop()
		group(func(c *Box) bool { return !isCell(c) && !c.outOfFlow() }, func() *Box { return t.anonymous(b, TableCell, "table-cell") })
	default:
		internal := func(c *Box) bool {
			return c.Kind == TableGroup || c.Kind == TableRow || c.Kind == TableCell || c.Kind == TableCaption
		}
		for _, c := range kids {
			if internal(c) {
				d := "table"
				if b.Kind == Inline {
					d = "inline-table"
				}
				group(internal, func() *Box { x := t.anonymous(b, Table, d); x.atomic = d != "table"; return x })
				break
			}
		}
	}
	switch b.Kind {
	case Flex, Grid:
		drop()
		group(func(c *Box) bool { return c.inlineLevel() && !c.outOfFlow() }, func() *Box { return t.anonymous(b, Block, "block") })
	case Block, TableCell, TableCaption:
		blocks := false
		for _, c := range kids {
			if !c.inlineLevel() && !c.outOfFlow() && !c.floating() {
				blocks = true
			}
		}
		if !blocks {
			b.inlineCtx = true
			break
		}
		var out []*Box
		var cur *Box
		flush := func() {
			if cur == nil {
				return
			}
			useful := false
			for _, c := range cur.Children {
				useful = useful || !blank(c) && !c.outOfFlow() && !c.floating()
			}
			if useful {
				cur.inlineCtx = true
				out = append(out, cur)
			} else {
				for _, c := range cur.Children {
					if !blank(c) {
						out = append(out, c)
					}
				}
			}
			cur = nil
		}
		for _, c := range kids {
			if c.inlineLevel() || cur != nil && (c.outOfFlow() || c.floating()) {
				if cur == nil {
					cur = t.anonymous(b, Block, "block")
				}
				cur.Children = append(cur.Children, c)
				continue
			}
			flush()
			out = append(out, c)
		}
		flush()
		kids = out
	}
	b.Children = kids
}

// link sets parent, owner and containing-block pointers and processes
// white space.
func (t *Tree) link(b, cb, fixed *Box) {
	if b.positioned() || len(b.Style.Transform) > 0 || cb == nil {
		cb = b
	}
	if len(b.Style.Transform) > 0 {
		fixed = b
	}
	owner := b
	for owner.Kind == Inline {
		owner = owner.Parent
	}
	if b.Style.Position == "sticky" {
		t.stickies = append(t.stickies, b)
	}
	for _, c := range b.Children {
		c.Parent, c.Owner = b, owner
		if c.outOfFlow() {
			c.sowner = owner
			c.cb = cb
			if c.Style.Position == "fixed" {
				c.cb = fixed
			}
			c.Owner = c.cb
			for c.Owner.Kind == Inline {
				c.Owner = c.Owner.Parent
			}
			t.abs = append(t.abs, c)
		}
		t.link(c, cb, fixed)
	}
	if b.inlineCtx {
		t.collapse(b)
	}
}

// collapse performs white-space processing across an inline formatting
// context.
func (t *Tree) collapse(b *Box) {
	space := true // the previous character was a collapsible space
	var walk func(b *Box)
	walk = func(b *Box) {
		for _, c := range b.Children {
			switch {
			case c.Kind == Text:
				ws := c.Style.WhiteSpace
				s := strings.ReplaceAll(c.raw, "\r\n", "\n")
				if ws == "normal" || ws == "nowrap" || ws == "pre-line" {
					var out strings.Builder
					out.Grow(len(s))
					for i := 0; i < len(s); i++ {
						ch := s[i]
						if ch == '\n' && ws == "pre-line" {
							str := strings.TrimRight(out.String(), " ")
							out.Reset()
							out.WriteString(str)
							out.WriteByte('\n')
							space = true
						} else if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f' {
							if !space {
								out.WriteByte(' ')
							}
							space = true
						} else {
							out.WriteByte(ch)
							space = false
						}
					}
					s = out.String()
				} else {
					space = false
				}
				c.Text = transform(s, c.Style.TextTransform)
			case c.outOfFlow() || c.floating():
			case c.Kind == Inline:
				walk(c)
			case c.Kind == Break:
				space = true
			default:
				space = false
			}
		}
	}
	walk(b)
}

func transform(s, how string) string {
	switch how {
	case "uppercase":
		return strings.ToUpper(strings.ReplaceAll(s, "ß", "SS"))
	case "lowercase":
		return strings.ToLower(s)
	case "capitalize":
		prev := ' '
		return strings.Map(func(r rune) rune {
			p := prev
			prev = r
			if !unicode.IsLetter(p) && !unicode.IsDigit(p) && p != '\'' && p != '’' {
				return unicode.ToTitle(r)
			}
			return r
		}, s)
	}
	return s
}
