// Package paint converts a laid-out document into a display list, following
// the CSS painting order, and records what was painted for hit testing.
package paint

import (
	"math"
	"sort"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/gfx"
	"gotogay/layout"
	"gotogay/text"
)

const (
	top = iota
	right
	bottom
	left
)

// Painter holds the resources for painting.
type Painter struct {
	Atlas *gfx.Atlas
	Fonts *text.Library
	Image func(url string) *gfx.Image // nil while not loaded
}

// Options describe one frame.
type Options struct {
	Scale            float64 // device pixels per CSS pixel
	W, H             int     // surface size in device pixels
	ScrollX, ScrollY float64
	Focus            *dom.Node
	Caret            bool // caret blink state
}

// Frame is the result of painting.
type Frame struct {
	List gfx.List
	Hits []Hit
	Bars []Bar
}

// Hit is an area that receives pointer events. Later entries are on top.
type Hit struct {
	Box  *layout.Box
	Node *dom.Node
	M    gfx.Matrix // CSS pixels in the space of R to device pixels
	R    gfx.Rect
	Clip *gfx.Clip
	Text *layout.Frag
}

// Bar is a painted scroll bar, in device pixels. Box is nil for the page.
type Bar struct {
	Box          *layout.Box
	Vertical     bool
	Track, Thumb gfx.Rect
}

// geom is the coordinate system of a box.
type geom struct {
	m         gfx.Matrix // border box origin to device
	clip      *gfx.Clip
	inner     gfx.Matrix // for content, with scrolling applied
	innerClip *gfx.Clip
}

type painter struct {
	*Painter
	Options
	t     *layout.Tree
	f     *Frame
	l     *gfx.List
	geoms map[*layout.Box]*geom
	bgBox *layout.Box // box whose background covers the canvas
	alpha float64     // opacity of enclosing inline boxes
}

// Paint renders the tree into f.
func (p *Painter) Paint(f *Frame, t *layout.Tree, o Options) {
	for range 3 {
		f.List.Reset()
		f.Hits, f.Bars = f.Hits[:0], f.Bars[:0]
		q := &painter{Painter: p, Options: o, t: t, f: f, l: &f.List, geoms: map[*layout.Box]*geom{}, alpha: 1}
		q.page()
		if !p.Atlas.Full {
			return
		}
		p.Atlas.Reset()
	}
}

func premul(c css.Color, alpha float64) [4]float32 {
	a := float32(c.A) / 255 * float32(alpha)
	return [4]float32{float32(c.R) / 255 * a, float32(c.G) / 255 * a, float32(c.B) / 255 * a, a}
}

func (p *painter) page() {
	screen := gfx.Clip{Scissor: gfx.Rect{W: float64(p.W), H: float64(p.H)}}
	p.l.Clear = [4]float32{1, 1, 1, 1}
	root := p.t.Root
	if root == nil {
		return
	}
	// The root's or body's background covers the whole canvas.
	hasBg := func(b *layout.Box) bool {
		return b.Style.BgColor.A > 0 || b.Style.BgColor.Current || len(b.Style.BgImage) > 0 && b.Style.BgImage[0].Kind != css.NoImage
	}
	p.bgBox = root
	if !hasBg(root) {
		for _, c := range root.Children {
			if c.Node != nil && c.Node.Tag == "body" {
				p.bgBox = c
			}
		}
	}
	base := gfx.Matrix{p.Scale, 0, 0, p.Scale, 0, 0}
	p.roots(&screen)
	if s := p.bgBox.Style; hasBg(p.bgBox) {
		view := gfx.Rect{X: 0, Y: 0, W: float64(p.W) / p.Scale, H: float64(p.H) / p.Scale}
		if c := s.Resolve(s.BgColor); c.A > 0 {
			p.fill(view, premul(c, 1), base, &screen)
		}
		// Images are positioned relative to the root element.
		bg := base.Translate(-p.ScrollX, -p.ScrollY)
		if len(s.BgAttach) > 0 && s.BgAttach[0] == "fixed" {
			bg = base
		}
		inv, _ := bg.Invert()
		area := inv.Bounds(gfx.Rect{W: float64(p.W), H: float64(p.H)})
		org := gfx.Rect{X: root.X, Y: root.Y, W: root.W, H: math.Max(root.H, p.t.H-root.Y)}
		if len(s.BgAttach) > 0 && s.BgAttach[0] == "fixed" {
			org = view
		}
		p.bgImages(s, area, [4][2]float64{}, func(string) gfx.Rect { return org }, bg, &screen)
	}
	p.f.Hits = append(p.f.Hits, Hit{Box: root, Node: root.Node, M: base, R: gfx.Rect{W: float64(p.W) / p.Scale, H: float64(p.H) / p.Scale}, Clip: &screen})
	p.context(root)
	p.pageBars()
}

// roots sets up the coordinate systems of the root element and, under the nil
// key, of fixed boxes.
func (p *painter) roots(clip *gfx.Clip) {
	root := p.t.Root
	base := gfx.Matrix{p.Scale, 0, 0, p.Scale, 0, 0}
	fixed := base.Translate(root.X, root.Y)
	m := base.Translate(root.X-p.ScrollX, root.Y-p.ScrollY)
	g := &geom{m: m, clip: clip, innerClip: clip}
	g.transform(root)
	g.inner = g.m
	p.geoms[root] = g
	p.geoms[nil] = &geom{m: fixed, clip: clip, inner: fixed, innerClip: clip}
}

func (g *geom) transform(b *layout.Box) {
	s := b.Style
	if len(s.Transform) == 0 {
		return
	}
	ox, oy := s.Origin[0].Resolve(b.W), s.Origin[1].Resolve(b.H)
	m := gfx.Identity.Translate(ox, oy)
	for _, op := range s.Transform {
		a := op.Args
		switch op.Fn {
		case "translate":
			m = m.Translate(op.Len[0].Resolve(b.W), op.Len[1].Resolve(b.H))
		case "scale":
			m = m.Mul(gfx.Matrix{a[0], 0, 0, a[1], 0, 0})
		case "rotate":
			sn, cs := math.Sincos(a[0] * math.Pi / 180)
			if math.Abs(sn) < 1e-12 {
				sn = 0
			}
			if math.Abs(cs) < 1e-12 {
				cs = 0
			}
			m = m.Mul(gfx.Matrix{cs, sn, -sn, cs, 0, 0})
		case "skew":
			m = m.Mul(gfx.Matrix{1, math.Tan(a[1] * math.Pi / 180), math.Tan(a[0] * math.Pi / 180), 1, 0, 0})
		case "matrix":
			m = m.Mul(gfx.Matrix{a[0], a[1], a[2], a[3], a[4], a[5]})
		}
	}
	g.m = g.m.Mul(m.Translate(-ox, -oy))
}

func (p *painter) geom(b *layout.Box) *geom {
	if g := p.geoms[b]; g != nil {
		return g
	}
	var o *geom
	if b.Style.Position == "fixed" && b.Owner == p.t.Root {
		o = p.geoms[nil]
	} else {
		o = p.geom(b.Owner)
	}
	g := &geom{m: o.inner.Translate(b.X+b.DX, b.Y+b.DY), clip: o.innerClip}
	g.transform(b)
	for _, c := range []css.Clip{b.Style.Clip, b.Style.ClipPath} {
		if c.Kind == "" || c.Kind == "rect" && b.Style.Position != "absolute" && b.Style.Position != "fixed" {
			continue
		}
		x0, y0, x1, y1 := c.V[3].Resolve(b.W), c.V[0].Resolve(b.H), b.W-c.V[1].Resolve(b.W), b.H-c.V[2].Resolve(b.H)
		if c.Kind == "rect" {
			x1, y1 = b.W, b.H
			if !c.V[1].IsAuto() {
				x1 = c.V[1].V
			}
			if !c.V[2].IsAuto() {
				y1 = c.V[2].V
			}
		}
		r := gfx.Rect{X: x0, Y: y0, W: math.Max(0, x1-x0), H: math.Max(0, y1-y0)}
		k := g.clip.Clip(g.m, r, 0)
		g.clip = &k
	}
	g.inner, g.innerClip = g.m, g.clip
	if b.Scrolls() || b.Kind == layout.Replaced {
		x, y, w, h := b.Border[left], b.Border[top], b.W-b.Border[left]-b.Border[right], b.H-b.Border[top]-b.Border[bottom]
		r := radii(b.Style, b.W, b.H)
		in := math.Inf(1) // the smallest inner radius approximates all four
		for i, c := range r {
			bx := []float64{b.Border[left], b.Border[right], b.Border[right], b.Border[left]}[i]
			in = math.Min(in, math.Max(0, c[0]-bx))
		}
		c := g.clip.Clip(g.m, gfx.Rect{X: x, Y: y, W: w, H: h}, in)
		g.innerClip = &c
		if b.Node != nil && b.Scrolls() {
			g.inner = g.m.Translate(-b.Node.ScrollX, -b.Node.ScrollY)
		}
	}
	p.geoms[b] = g
	return g
}

// ---- painting order

func isPositioned(b *layout.Box) bool { return b.Style.Position != "static" }

func isItem(b *layout.Box) bool {
	return b.Parent != nil && (b.Parent.Kind == layout.Flex || b.Parent.Kind == layout.Grid)
}

// isContext reports whether b forms a stacking context.
func isContext(b *layout.Box) bool {
	s := b.Style
	if b.Kind == layout.Text || b.Kind == layout.Inline {
		return false
	}
	return s.Opacity < 1 || len(s.Transform) > 0 || s.Position == "fixed" || s.Position == "sticky" ||
		!s.ZAuto && (isPositioned(b) || isItem(b))
}

func layered(b *layout.Box) bool {
	if b.Kind == layout.Text || b.Kind == layout.Break {
		return false
	}
	return isContext(b) || isPositioned(b) && b.Kind != layout.Inline
}

func isFloat(b *layout.Box) bool {
	return b.Kind != layout.Text && b.Style.Float != "none" && !layered(b)
}

// context paints b and everything inside it.
func (p *painter) context(b *layout.Box) {
	s := b.Style
	if s.Opacity <= 0 {
		return
	}
	group := s.Opacity < 1
	if group {
		p.l.Push(p.geom(b).clip.Scissor)
	}
	var layers []*layout.Box
	var collect func(b *layout.Box)
	collect = func(b *layout.Box) {
		for _, c := range b.Children {
			if layered(c) {
				layers = append(layers, c)
				if isContext(c) {
					continue
				}
			}
			collect(c)
		}
	}
	collect(b)
	z := func(b *layout.Box) int {
		if b.Style.ZAuto {
			return 0
		}
		return b.Style.ZIndex
	}
	sort.SliceStable(layers, func(i, j int) bool { return z(layers[i]) < z(layers[j]) })
	p.decorate(b)
	i := 0
	for ; i < len(layers) && z(layers[i]) < 0; i++ {
		p.layer(layers[i])
	}
	p.flow(b)
	for ; i < len(layers); i++ {
		p.layer(layers[i])
	}
	p.overlay(b)
	if group {
		p.l.Pop(s.Opacity)
	}
}

func (p *painter) layer(b *layout.Box) {
	if isContext(b) {
		p.context(b)
	} else {
		p.unit(b)
	}
}

// unit paints b with its in-flow content, leaving layered descendants to the
// enclosing context.
func (p *painter) unit(b *layout.Box) {
	p.decorate(b)
	p.flow(b)
	p.overlay(b)
}

func (p *painter) flow(b *layout.Box) {
	p.blocks(b)
	p.floats(b)
	p.inlines(b)
}

func separate(c *layout.Box) bool {
	return layered(c) || isFloat(c) || isItem(c) || c.Kind == layout.Text
}

func (p *painter) blocks(b *layout.Box) {
	for _, c := range b.Children {
		if separate(c) || c.Kind == layout.Inline && len(c.Children) == 0 {
			continue
		}
		if c.Kind != layout.Inline {
			if c.Atomic() {
				continue
			}
			p.decorate(c)
		}
		p.blocks(c)
	}
}

func (p *painter) floats(b *layout.Box) {
	for _, c := range b.Children {
		switch {
		case isFloat(c) && !isItem(c):
			p.unit(c)
		case separate(c) || c.Atomic():
		default:
			p.floats(c)
		}
	}
}

func (p *painter) inlines(b *layout.Box) {
	if len(b.Lines) > 0 && b.Style.Opacity > 0 {
		g := p.geom(b)
		for _, l := range b.Lines {
			p.line(b, l, g)
		}
	}
	for _, c := range b.Children {
		switch {
		case isItem(c) && !layered(c):
			p.unit(c)
		case separate(c) || c.Atomic():
		default:
			p.inlines(c)
		}
	}
}

// overlay paints outlines and scroll bars of b's in-flow content.
func (p *painter) overlay(b *layout.Box) {
	p.outline(b)
	p.bars(b)
	var walk func(b *layout.Box)
	walk = func(b *layout.Box) {
		for _, c := range b.Children {
			if separate(c) || c.Atomic() {
				continue
			}
			if c.Kind != layout.Inline {
				p.outline(c)
				p.bars(c)
			}
			walk(c)
		}
	}
	walk(b)
}

// ---- lines

func (p *painter) visible(g *geom, r gfx.Rect) bool {
	b := g.inner.Bounds(r)
	pad := 40 * p.Scale // shadows and overhanging glyphs
	b = gfx.Rect{X: b.X - pad, Y: b.Y - pad, W: b.W + 2*pad, H: b.H + 2*pad}
	return !b.Intersect(g.innerClip.Scissor).Empty()
}

func (p *painter) line(b *layout.Box, l *layout.Line, g *geom) {
	if !p.visible(g, gfx.Rect{X: l.X - 100, Y: l.Y, W: l.W + 200, H: l.H}) && !hasTallFrag(l) {
		return
	}
	for i := range l.Frags {
		f := &l.Frags[i]
		c := f.Box
		p.alpha = 1
		for q := c; q != nil && q != b; q = q.Parent {
			if q.Kind == layout.Inline {
				p.alpha *= q.Style.Opacity
			}
		}
		switch {
		case p.alpha == 0:
		case c.Kind == layout.Text:
			p.text(b, f, g)
		case c.Kind == layout.Inline:
			p.inlineBox(f, g)
		case c.Kind == layout.Break:
		case layered(c):
		default:
			a := p.alpha
			if a < 1 {
				p.l.Push(g.innerClip.Scissor)
			}
			p.alpha = 1
			p.unit(c)
			if a < 1 {
				p.l.Pop(a)
			}
		}
	}
	p.alpha = 1
}

func hasTallFrag(l *layout.Line) bool {
	for _, f := range l.Frags {
		if f.Box.Kind != layout.Text && f.Box.Kind != layout.Inline {
			return true
		}
	}
	return false
}

func (p *painter) hit(b *layout.Box, n *dom.Node, m gfx.Matrix, r gfx.Rect, c *gfx.Clip, f *layout.Frag) {
	if n == nil || b.Style.PointerEvents == "none" || b.Style.Visibility != "visible" || c.Scissor.Empty() {
		return
	}
	p.f.Hits = append(p.f.Hits, Hit{Box: b, Node: n, M: m, R: r, Clip: c, Text: f})
}

func (p *painter) inlineBox(f *layout.Frag, g *geom) {
	b := f.Box
	r := gfx.Rect{X: f.X, Y: f.Y, W: f.W, H: f.H}
	p.hit(b, b.Node, g.inner, r, g.innerClip, nil)
	s := b.Style
	if s.Visibility != "visible" {
		return
	}
	bd := b.Border
	sides := s.Border
	rad := radii(s, f.W, f.H)
	if !f.First {
		bd[left] = 0
		rad[0], rad[3] = [2]float64{}, [2]float64{}
	}
	if !f.Last {
		bd[right] = 0
		rad[1], rad[2] = [2]float64{}, [2]float64{}
	}
	p.boxDecor(s, r, bd, b.Padding, sides, rad, g.inner, g.innerClip, "")
	if o := s.Outline; o.W() > 0 {
		p.outlineRect(s, r, rad, g.inner, g.innerClip)
	}
}

// HitTest returns the topmost area at a device position, or nil.
func (f *Frame) HitTest(x, y float64) *Hit {
	for i := len(f.Hits) - 1; i >= 0; i-- {
		h := &f.Hits[i]
		if !h.Clip.Contains(x, y) {
			continue
		}
		inv, ok := h.M.Invert()
		if !ok {
			continue
		}
		if lx, ly := inv.Apply(x, y); h.R.Contains(lx, ly) {
			return h
		}
	}
	return nil
}

// Rects returns the border boxes of an element relative to the viewport, with
// scrolling and transforms applied: one rectangle per line for inline
// elements.
func Rects(t *layout.Tree, n *dom.Node, scrollX, scrollY float64) []gfx.Rect {
	b := t.Boxes[n]
	if b == nil {
		return nil
	}
	p := &painter{Options: Options{Scale: 1, ScrollX: scrollX, ScrollY: scrollY}, t: t, geoms: map[*layout.Box]*geom{}}
	p.roots(&gfx.Clip{})
	if b.Kind != layout.Inline && b.Kind != layout.Break {
		return []gfx.Rect{p.geom(b).m.Bounds(gfx.Rect{W: b.W, H: b.H})}
	}
	c := b.Parent
	for c.Kind == layout.Inline {
		c = c.Parent
	}
	m := p.geom(c).inner
	var out []gfx.Rect
	for _, l := range c.Lines {
		for _, f := range l.Frags {
			if f.Box == b {
				out = append(out, m.Bounds(gfx.Rect{X: f.X, Y: f.Y, W: f.W, H: f.H}))
			}
		}
	}
	if out == nil {
		x, y := m.Apply(b.X, b.Y)
		out = []gfx.Rect{{X: x, Y: y}}
	}
	return out
}

// Local converts a viewport position to the coordinates of a box's border
// box.
func Local(t *layout.Tree, b *layout.Box, x, y, scrollX, scrollY float64) (float64, float64) {
	p := &painter{Options: Options{Scale: 1, ScrollX: scrollX, ScrollY: scrollY}, t: t, geoms: map[*layout.Box]*geom{}}
	p.roots(&gfx.Clip{})
	inv, ok := p.geom(b).m.Invert()
	if !ok {
		return 0, 0
	}
	return inv.Apply(x, y)
}
