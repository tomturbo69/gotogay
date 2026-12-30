package paint

import (
	"math"
	"strings"

	"gotogay/css"
	"gotogay/gfx"
	"gotogay/layout"
	"gotogay/text"
)

// ink is what text is painted with: a colour or, for background-clip: text,
// a gradient.
type ink struct {
	color [4]float32
	grad  *gfx.Quad // paint parameters in the space of the matrix
	blur  float64   // in CSS pixels
}

func (p *painter) text(b *layout.Box, f *layout.Frag, g *geom) {
	t := f.Box
	s := t.Style
	n := t.Node
	if n != nil && n.Tag == "" { // text node: report its element
		n = n.Parent
	}
	if n == nil && t.Parent != nil {
		n = t.Parent.Node
	}
	p.hit(t, n, g.inner, gfx.Rect{X: f.X, Y: f.Y, W: f.W, H: f.H}, g.innerClip, f)
	if s.Visibility != "visible" {
		return
	}
	k := ink{color: premul(s.Color, p.alpha)}
	for q := t.Parent; q != nil; q = q.Parent {
		if i := indexText(q.Style); i >= 0 {
			r := gfx.Rect{W: q.W, H: q.H}
			m := p.geom(b).inner
			if q.Kind == layout.Inline {
				r = gfx.Rect{X: f.X, Y: f.Y, W: f.W, H: f.H}
				for _, l := range b.Lines {
					for _, o := range l.Frags {
						if o.Box == q {
							r = gfx.Rect{X: o.X, Y: o.Y, W: o.W, H: o.H}
						}
					}
				}
			} else if q != b {
				if inv, ok := m.Invert(); ok {
					r = inv.Bounds(p.geom(q).m.Bounds(r))
				}
			}
			var gq gfx.Quad
			if p.gradient(&gq, q.Style.BgImage[i], q.Style, r) && s.Color.A < 255 {
				k.grad = &gq
			}
			break
		}
		if q == b && q.Kind != layout.Inline && q.Node != nil {
			break
		}
	}
	for i := len(s.TextShadow) - 1; i >= 0; i-- {
		sh := s.TextShadow[i]
		c := ink{color: premul(s.Resolve(sh.Color), p.alpha), blur: sh.Blur.V / 2}
		if c.color[3] > 0 {
			p.run(f, f.X+sh.X.V, f.Base+sh.Y.V, c, g)
		}
	}
	p.decorations(b, f, g, false)
	if f.Run != nil && (k.color[3] > 0 || k.grad != nil) {
		p.run(f, f.X, f.Base, k, g)
	}
	p.decorations(b, f, g, true)
	if t.Node != nil && t.Node == p.Focus && p.Caret && t == b.Editor() && t.Node.Control != nil && b.Node == t.Node {
		p.caret(b, f, g)
	}
}

func (p *painter) caret(b *layout.Box, f *layout.Frag, g *geom) {
	if &b.Lines[0].Frags[0] != f { // draw once
		return
	}
	c := b.Node.Control
	x, y, h := b.Caret(c.SelEnd)
	col := b.Style.Resolve(b.Style.CaretColor)
	x = math.Min(x, math.Max(0, b.ScrollW+b.Border[left]-1))
	p.fill(snap(gfx.Rect{X: x, Y: y, W: math.Max(1, 1/p.Scale), H: h}, g.inner), premul(col, 1), g.inner, g.innerClip)
}

func indexText(s *css.Style) int {
	for i, c := range s.BgClip {
		if c == "text" && i < len(s.BgImage) && s.BgImage[i].Kind != css.NoImage && s.BgImage[i].Kind != css.URLImage {
			return i
		}
	}
	return -1
}

func (p *painter) run(f *layout.Frag, x, y float64, k ink, g *geom) {
	if f.Run == nil {
		return
	}
	p.glyphs(f.Run, x, y, k, g.inner, g.innerClip)
}

const maxGlyphSize = 256

// glyphs draws shaped text with its baseline origin at (x, y).
func (p *painter) glyphs(r *text.Run, x, y float64, k ink, m gfx.Matrix, clip *gfx.Clip) {
	scale := m.Scale()
	if scale == 0 || len(r.Glyphs) == 0 {
		return
	}
	aligned := m.Aligned() && math.Abs(m[0]-m[3]) < 1e-6
	for i := range r.Glyphs {
		gl := &r.Glyphs[i]
		size := gl.Size * scale
		shrink := 1.0
		if size > maxGlyphSize {
			shrink = size / maxGlyphSize
			size = maxGlyphSize
		}
		if size < 0.5 {
			continue
		}
		blur := math.Min(30, math.Round(k.blur*scale/shrink*2)/2)
		if aligned && shrink == 1 {
			dx, dy := m.Apply(x+gl.X, y+gl.Y)
			fx := math.Floor(dx)
			sub := int((dx - fx) * text.SubSteps)
			sp := p.Atlas.Glyph(p.Fonts, gl.Font, gl.ID, size, sub, blur)
			if sp.Rect.Empty() {
				continue
			}
			// Quads are given in device space so that texels map to pixels.
			o := gfx.Rect{X: fx + float64(sp.Left), Y: math.Round(dy) + float64(sp.Top), W: float64(sp.Rect.Dx()), H: float64(sp.Rect.Dy())}
			p.sprite(sp, o, k, gfx.Identity, clip, &m)
			continue
		}
		sp := p.Atlas.Glyph(p.Fonts, gl.Font, gl.ID, size, 0, blur)
		if sp.Rect.Empty() {
			continue
		}
		u := shrink / scale
		o := gfx.Rect{X: x + gl.X + float64(sp.Left)*u, Y: y + gl.Y + float64(sp.Top)*u, W: float64(sp.Rect.Dx()) * u, H: float64(sp.Rect.Dy()) * u}
		p.sprite(sp, o, k, m, clip, nil)
	}
}

// sprite draws an atlas entry. gm, if set, maps gradient space to device
// space when the quad itself is in device space.
func (p *painter) sprite(sp gfx.Sprite, o gfx.Rect, k ink, m gfx.Matrix, clip *gfx.Clip, gm *gfx.Matrix) {
	kind := gfx.Mask
	if sp.Color {
		kind = gfx.Texture
	}
	q := quad(kind, o, corners{})
	q.Aux = [4]float32{float32(sp.Rect.Min.X), float32(sp.Rect.Min.Y), float32(sp.Rect.Max.X), float32(sp.Rect.Max.Y)}
	q.Color = k.color
	if sp.Color {
		q.Opacity = k.color[3]
		p.l.Add(q, m, clip, p.Atlas.Color)
		return
	}
	if k.grad != nil {
		q.Param, q.Grad, q.Ramp, q.Repeat, q.Opacity = k.grad.Param, k.grad.Grad, k.grad.Ramp, k.grad.Repeat, k.grad.Opacity
		if gm != nil {
			x, y := gm.Apply(float64(q.Grad[0]), float64(q.Grad[1]))
			q.Grad[0], q.Grad[1] = float32(x), float32(y)
			if q.Param != gfx.Conic {
				q.Grad[2] /= float32(gm[0])
				q.Grad[3] /= float32(gm[3])
			}
		}
	}
	p.l.Add(q, m, clip, nil)
}

// decorations draws underlines and overlines, or line-throughs above the
// text.
func (p *painter) decorations(b *layout.Box, f *layout.Frag, g *geom, through bool) {
	for q := f.Box.Parent; q != nil; q = q.Parent {
		d := q.Style.TextDecoration
		if (d.Under || d.Over) && !through || d.Through && through {
			m := p.Fonts.Metrics(layout.Spec(q.Style))
			t := m.UnderlineSize
			if d.Thickness.Definite() {
				t = d.Thickness.Resolve(q.Style.FontSize)
			}
			t = math.Max(1, math.Round(t*p.Scale)) / p.Scale
			c := premul(q.Style.Resolve(d.Color), p.alpha)
			if through {
				p.rule(f.X, f.Base-m.XHeight/2-t/2, f.W, t, d.Style, c, g)
			} else {
				if d.Under {
					p.rule(f.X, f.Base+math.Max(m.UnderlinePos, 1), f.W, t, d.Style, c, g)
				}
				if d.Over {
					p.rule(f.X, f.Base-m.Ascent, f.W, t, d.Style, c, g)
				}
			}
		}
		// Decorations do not enter atomic inlines, floats or positioned boxes.
		if q.Atomic() || q.Style.Float != "none" || q.Style.Position == "absolute" || q.Style.Position == "fixed" {
			return
		}
	}
}

func (p *painter) rule(x, y, w, t float64, style string, c [4]float32, g *geom) {
	if w <= 0 {
		return
	}
	m, clip := g.inner, g.innerClip
	switch style {
	case "double":
		p.fill(snap(gfx.Rect{X: x, Y: y, W: w, H: t}, m), c, m, clip)
		p.fill(snap(gfx.Rect{X: x, Y: y + 2*t, W: w, H: t}, m), c, m, clip)
	case "dotted", "dashed":
		on := t
		if style == "dashed" {
			on = 3 * t
		}
		// Align to a global grid so that neighbouring fragments join up.
		for a := math.Floor(x/(2*on)) * 2 * on; a < x+w; a += 2 * on {
			l, r := math.Max(a, x), math.Min(a+on, x+w)
			if r > l {
				p.fill(gfx.Rect{X: l, Y: snap(gfx.Rect{X: l, Y: y, W: 1, H: t}, m).Y, W: r - l, H: t}, c, m, clip)
			}
		}
	case "wavy":
		amp, period := 1.5*t, 6*t
		step := period / 8
		for a := math.Floor(x/step) * step; a < x+w; a += step {
			y0, y1 := math.Sin(a/period*2*math.Pi)*amp, math.Sin((a+step)/period*2*math.Pi)*amp
			dx, dy := step, y1-y0
			n := math.Hypot(dx, dy)
			q := quad(gfx.Fill, gfx.Rect{X: 0, Y: -t / 2, W: n + 0.2, H: t}, corners{})
			q.Color = c
			p.l.Add(q, m.Mul(gfx.Matrix{dx / n, dy / n, -dy / n, dx / n, a, y + amp + y0}), clip, nil)
		}
	default:
		p.fill(snap(gfx.Rect{X: x, Y: y, W: w, H: t}, m), c, m, clip)
	}
}

func (p *painter) marker(b *layout.Box, g *geom) {
	mk := b.Marker
	s := mk.Style
	base := b.First
	if base != base {
		base = p.Fonts.Metrics(layout.Spec(s)).Ascent
	}
	c := premul(s.Color, p.alpha)
	if mk.Run != nil {
		p.glyphs(mk.Run, -mk.W, base, ink{color: c}, g.m, g.clip)
		return
	}
	x := -s.FontSize*0.5 - mk.W
	y := base - s.FontSize*0.33 - mk.H/2
	r := gfx.Rect{X: x, Y: y, W: mk.W, H: mk.H}
	round := corners{{mk.W / 2, mk.W / 2}, {mk.W / 2, mk.W / 2}, {mk.W / 2, mk.W / 2}, {mk.W / 2, mk.W / 2}}
	switch mk.Kind {
	case "disc":
		p.fillRound(r, round, c, g.m, g.clip)
	case "square":
		p.fill(snap(r, g.m), c, g.m, g.clip)
	case "circle":
		q := quad(gfx.Border, r, round)
		w := math.Max(1, s.FontSize/16)
		q.Aux = aux(gfx.Rect{X: r.X + w, Y: r.Y + w, W: r.W - 2*w, H: r.H - 2*w})
		q.Color = c
		p.l.Add(q, g.m, g.clip, nil)
	default:
		p.chevron(x+mk.W/2, y+mk.H/2, mk.W*0.5, mk.Kind == "disclosure-open", math.Max(1.2, s.FontSize/10), c, g.m, g.clip)
	}
}

// chevron draws a "v" (down) or ">" shape of the given half-width.
func (p *painter) chevron(x, y, r float64, down bool, w float64, c [4]float32, m gfx.Matrix, clip *gfx.Clip) {
	if down {
		p.stroke(c, w, m, clip, [2]float64{x - r, y - r/2}, [2]float64{x, y + r/2}, [2]float64{x + r, y - r/2})
	} else {
		p.stroke(c, w, m, clip, [2]float64{x - r/2, y - r}, [2]float64{x + r/2, y}, [2]float64{x - r/2, y + r})
	}
}

// stroke draws a polyline with round caps.
func (p *painter) stroke(c [4]float32, w float64, m gfx.Matrix, clip *gfx.Clip, pts ...[2]float64) {
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		dx, dy := b[0]-a[0], b[1]-a[1]
		n := math.Hypot(dx, dy)
		if n == 0 {
			continue
		}
		h := w / 2
		q := quad(gfx.Fill, gfx.Rect{X: -h, Y: -h, W: n + w, H: w}, corners{{h, h}, {h, h}, {h, h}, {h, h}})
		q.Color = c
		p.l.Add(q, m.Mul(gfx.Matrix{dx / n, dy / n, -dy / n, dx / n, a[0], a[1]}), clip, nil)
	}
}

func isType(b *layout.Box, t string) bool { return strings.EqualFold(b.Node.Get("type"), t) }
