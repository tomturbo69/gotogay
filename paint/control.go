package paint

import (
	"math"
	"strconv"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/gfx"
	"gotogay/layout"
)

func (p *painter) replaced(b *layout.Box, g *geom) {
	r := gfx.Rect{X: b.Border[left] + b.Padding[left], Y: b.Border[top] + b.Padding[top], W: b.ContentW(), H: b.ContentH()}
	if b.URL != "" {
		if im := p.Image(b.URL); im != nil {
			p.picture(im, r, b.Style, g)
		}
		return
	}
	if b.Node == nil {
		return
	}
	switch b.Node.Tag {
	case "input":
		p.input(b, r, g)
	case "progress", "meter":
		p.progress(b, r, g)
	}
}

// picture draws an image according to object-fit.
func (p *painter) picture(im *gfx.Image, r gfx.Rect, s *css.Style, g *geom) {
	nw, nh := float64(im.Pix.Rect.Dx()), float64(im.Pix.Rect.Dy())
	if r.Empty() || nw == 0 || nh == 0 {
		return
	}
	w, h := r.W, r.H
	switch s.ObjectFit {
	case "contain", "scale-down":
		k := math.Min(r.W/nw, r.H/nh)
		if s.ObjectFit == "scale-down" {
			k = math.Min(k, 1)
		}
		w, h = nw*k, nh*k
	case "cover":
		k := math.Max(r.W/nw, r.H/nh)
		w, h = nw*k, nh*k
	case "none":
		w, h = nw, nh
	}
	o := gfx.Rect{X: r.X + s.ObjectPos[0].Resolve(r.W-w), Y: r.Y + s.ObjectPos[1].Resolve(r.H-h), W: w, H: h}
	d := snap(o.Intersect(r), g.m)
	rad := corners{}
	if d == snap(r, g.m) {
		rad = inset(radii(s, r.W+2*r.X, r.H+2*r.Y), [4]float64{r.Y, r.X, r.Y, r.X})
	}
	q := quad(gfx.Texture, d, rad)
	kx, ky := nw/w, nh/h
	q.Aux = [4]float32{float32((d.X - o.X) * kx), float32((d.Y - o.Y) * ky), float32((d.X + d.W - o.X) * kx), float32((d.Y + d.H - o.Y) * ky)}
	q.Opacity = float32(p.alpha)
	p.l.Add(q, g.m, g.clip, im)
}

var gray = css.Color{R: 0x76, G: 0x76, B: 0x76, A: 255}

func round(v float64) corners { return corners{{v, v}, {v, v}, {v, v}, {v, v}} }

func (p *painter) frame(r gfx.Rect, rad corners, w float64, c [4]float32, g *geom) {
	q := quad(gfx.Border, r, rad)
	q.Aux = aux(gfx.Rect{X: r.X + w, Y: r.Y + w, W: r.W - 2*w, H: r.H - 2*w})
	q.Color = c
	p.l.Add(q, g.m, g.clip, nil)
}

func num(s string, def float64) float64 {
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	return def
}

// Range returns the limits, step and current value of a range input.
func Range(n *dom.Node) (lo, hi, step, v float64) {
	lo, hi = num(n.Get("min"), 0), num(n.Get("max"), 100)
	hi = math.Max(lo, hi)
	step = num(n.Get("step"), 1)
	if n.Get("step") == "any" || step <= 0 {
		step = 0
	}
	v = lo + (hi-lo)/2
	if n.Control != nil {
		v = num(n.Control.Value, v)
	}
	return lo, hi, step, math.Max(lo, math.Min(hi, v))
}

func (p *painter) input(b *layout.Box, r gfx.Rect, g *geom) {
	n, s := b.Node, b.Style
	off := css.Disabled(n)
	accent := s.Resolve(s.AccentColor)
	if off {
		accent = css.Color{R: 0xc5, G: 0xc5, B: 0xc5, A: 255}
	} else if n.Hover {
		accent = shade(accent, 0.85)
	}
	on := n.Control != nil && n.Control.Checked
	white := [4]float32{1, 1, 1, 1}
	edge := premul(gray, 1)
	if n.Hover && !off {
		edge = premul(css.Color{R: 0x4f, G: 0x4f, B: 0x4f, A: 255}, 1)
	}
	px := 1 / p.Scale
	line := math.Max(1, math.Round(p.Scale)) * px
	switch {
	case s.Appearance == "none" && b.Style.AuthorSet("appearance"):
	case isType(b, "checkbox"):
		r = snap(r, g.m)
		rad := round(math.Min(r.W, r.H) * 0.18)
		if !on {
			p.fillRound(r, rad, white, g.m, g.clip)
			p.frame(r, rad, line, edge, g)
			return
		}
		p.fillRound(r, rad, premul(accent, 1), g.m, g.clip)
		at := func(x, y float64) [2]float64 { return [2]float64{r.X + r.W*x, r.Y + r.H*y} }
		p.stroke(white, r.W*0.14, g.m, g.clip, at(0.22, 0.52), at(0.42, 0.72), at(0.79, 0.30))
	case isType(b, "radio"):
		r = snap(r, g.m)
		rad := round(math.Min(r.W, r.H) / 2)
		p.fillRound(r, rad, white, g.m, g.clip)
		if !on {
			p.frame(r, rad, line, edge, g)
			return
		}
		p.frame(r, rad, line, premul(accent, 1), g)
		d := r.W * 0.24
		in := gfx.Rect{X: r.X + d, Y: r.Y + d, W: r.W - 2*d, H: r.H - 2*d}
		p.fillRound(in, round(in.W/2), premul(accent, 1), g.m, g.clip)
	case isType(b, "range"):
		lo, hi, _, v := Range(n)
		t := 0.0
		if hi > lo {
			t = (v - lo) / (hi - lo)
		}
		const knob = 16.0
		cy := r.Y + r.H/2
		x := r.X + (r.W-knob)*t
		tr := gfx.Rect{X: r.X, Y: cy - 2.5, W: r.W, H: 5}
		p.fillRound(tr, round(2.5), premul(css.Color{R: 0xe3, G: 0xe3, B: 0xe3, A: 255}, 1), g.m, g.clip)
		p.frame(tr, round(2.5), line, premul(css.Color{R: 0xb2, G: 0xb2, B: 0xb2, A: 255}, 1), g)
		tr.W = x - r.X + knob/2
		p.fillRound(tr, round(2.5), premul(accent, 1), g.m, g.clip)
		p.fillRound(gfx.Rect{X: x, Y: cy - knob/2, W: knob, H: knob}, round(knob/2), premul(accent, 1), g.m, g.clip)
	case isType(b, "color"):
		c := css.Black
		if n.Control != nil {
			if v, ok := css.ParseColor(n.Control.Value); ok {
				c = v
			}
		}
		p.fill(snap(r, g.m), premul(c, 1), g.m, g.clip)
		p.frame(snap(r, g.m), corners{}, line, premul(gray, 1), g)
	}
}

func (p *painter) progress(b *layout.Box, r gfx.Rect, g *geom) {
	n := b.Node
	hi := num(n.Get("max"), 1)
	lo := 0.0
	c := b.Style.Resolve(b.Style.AccentColor)
	if n.Tag == "meter" {
		lo = num(n.Get("min"), 0)
		c = css.Color{R: 0x10, G: 0x7c, B: 0x10, A: 255}
	} else if !n.Has("value") {
		return
	}
	t := 0.0
	if hi > lo {
		t = math.Max(0, math.Min(1, (num(n.Get("value"), 0)-lo)/(hi-lo)))
	}
	r.W *= t
	p.fill(r, premul(c, p.alpha), g.m, g.innerClip)
}

func (p *painter) selectArrow(b *layout.Box, g *geom) {
	if b.Style.Appearance == "none" && b.Style.AuthorSet("appearance") {
		return
	}
	x := b.W - b.Border[right] - 10
	p.chevron(x, b.H/2+0.5, 3.8, true, 1.5, premul(b.Style.Color, p.alpha), g.m, g.clip)
}

// ---- scroll bars

const barSize = 10.0

// thumb computes a scroll bar thumb within a track along one axis.
func thumb(pos, length, view, content, scroll float64) (float64, float64) {
	size := math.Max(24, length*view/content)
	size = math.Min(size, length)
	if content > view {
		pos += (length - size) * scroll / (content - view)
	}
	return pos, size
}

func (p *painter) bars(b *layout.Box) {
	if b == p.t.Root || !b.Scrolls() || b.Node == nil || b.Kind == layout.Replaced {
		return
	}
	g := p.geom(b)
	rx, ry := b.ScrollRange()
	o := b.Style.Overflow
	r := gfx.Rect{X: b.Border[left], Y: b.Border[top], W: b.W - b.Border[left] - b.Border[right], H: b.H - b.Border[top] - b.Border[bottom]}
	if b.Node.Tag == "input" || b.Node.Tag == "select" {
		return
	}
	p.barPair(b, r, rx > 0.5 && o[0] != "hidden" && o[0] != "clip", ry > 0.5 && o[1] != "hidden" && o[1] != "clip",
		b.ScrollW, b.ScrollH, b.Node.ScrollX, b.Node.ScrollY, g.m, g.clip)
}

func (p *painter) pageBars() {
	w, h := float64(p.W)/p.Scale, float64(p.H)/p.Scale
	o := p.t.Root.Style.Overflow
	if p.bgBox != p.t.Root && o[0] == "visible" {
		o = p.bgBox.Style.Overflow
	}
	clip := &gfx.Clip{Scissor: gfx.Rect{W: float64(p.W), H: float64(p.H)}}
	p.barPair(nil, gfx.Rect{W: w, H: h}, p.t.W > w+0.5 && o[0] != "hidden" && o[0] != "clip", p.t.H > h+0.5 && o[1] != "hidden" && o[1] != "clip",
		p.t.W, p.t.H, p.ScrollX, p.ScrollY, gfx.Matrix{p.Scale, 0, 0, p.Scale, 0, 0}, clip)
}

func (p *painter) barPair(b *layout.Box, r gfx.Rect, horizontal, vertical bool, cw, ch, sx, sy float64, m gfx.Matrix, clip *gfx.Clip) {
	const pad = 2
	draw := func(track, th gfx.Rect, v bool) {
		p.fillRound(gfx.Rect{X: th.X, Y: th.Y, W: th.W, H: th.H}, round((barSize-2*pad)/2), premul(css.Color{R: 0x60, G: 0x60, B: 0x60, A: 0x90}, 1), m, clip)
		p.f.Bars = append(p.f.Bars, Bar{Box: b, Vertical: v, Track: m.Bounds(track), Thumb: m.Bounds(th)})
	}
	if vertical {
		l := r.H - 2*pad
		if horizontal {
			l -= barSize
		}
		y, h := thumb(r.Y+pad, l, r.H, ch, sy)
		draw(gfx.Rect{X: r.X + r.W - barSize, Y: r.Y, W: barSize, H: r.H}, gfx.Rect{X: r.X + r.W - barSize + pad, Y: y, W: barSize - 2*pad, H: h}, true)
	}
	if horizontal {
		l := r.W - 2*pad
		if vertical {
			l -= barSize
		}
		x, w := thumb(r.X+pad, l, r.W, cw, sx)
		draw(gfx.Rect{X: r.X, Y: r.Y + r.H - barSize, W: r.W, H: barSize}, gfx.Rect{X: x, Y: r.Y + r.H - barSize + pad, W: w, H: barSize - 2*pad}, false)
	}
}
