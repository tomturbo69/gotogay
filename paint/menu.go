package paint

import (
	"math"

	"gotogay/css"
	"gotogay/gfx"
	"gotogay/text"
)

// MenuItem is a row of a popup drawn by the engine.
type MenuItem struct {
	Label                     string
	Header, Disabled, Checked bool
}

// Menu is a popup list. Sizes are in CSS pixels.
type Menu struct {
	Items  []MenuItem
	R      gfx.Rect
	RowH   float64
	Scroll float64
	Hover  int
}

var menuSpec = text.Spec{Family: "sans-serif", Size: 13.3333, Weight: 400}

// MenuWidth returns the width that the longest item needs.
func (p *Painter) MenuWidth(items []MenuItem) float64 {
	w := 0.0
	for _, i := range items {
		w = math.Max(w, p.Fonts.Shape(i.Label, menuSpec).Width)
	}
	return math.Ceil(w) + 24
}

// PaintMenu draws a popup on top of a finished frame.
func (p *Painter) PaintMenu(f *Frame, mn *Menu, o Options) {
	q := &painter{Painter: p, Options: o, f: f, l: &f.List, alpha: 1}
	m := gfx.Matrix{o.Scale, 0, 0, o.Scale, 0, 0}
	clip := &gfx.Clip{Scissor: gfx.Rect{W: float64(o.W), H: float64(o.H)}}
	r := snap(mn.R, m)
	s := quad(gfx.Shadow, gfx.Rect{X: r.X, Y: r.Y + 2, W: r.W, H: r.H}, corners{})
	s.Param, s.Color, s.Aux = 5, [4]float32{0, 0, 0, 0.35}, aux(r)
	q.l.Add(s, m, clip, nil)
	q.fill(r, [4]float32{1, 1, 1, 1}, m, clip)
	inner := clip.Clip(m, gfx.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, 0)
	mt := p.Fonts.Metrics(menuSpec)
	for i, it := range mn.Items {
		row := gfx.Rect{X: r.X, Y: r.Y + 1 + float64(i)*mn.RowH - mn.Scroll, W: r.W, H: mn.RowH}
		if row.Y+row.H < r.Y || row.Y > r.Y+r.H {
			continue
		}
		c := css.Black
		switch {
		case i == mn.Hover && !it.Disabled && !it.Header:
			q.fill(row, premul(css.Color{R: 0x1a, G: 0x73, B: 0xe8, A: 255}, 1), m, &inner)
			c = css.Color{R: 255, G: 255, B: 255, A: 255}
		case it.Checked:
			q.fill(row, premul(css.Color{R: 0xe3, G: 0xe3, B: 0xe3, A: 255}, 1), m, &inner)
		}
		if it.Disabled {
			c = css.Color{R: 0x90, G: 0x90, B: 0x90, A: 255}
		}
		spec := menuSpec
		if it.Header {
			spec.Weight = 700
		}
		q.glyphs(p.Fonts.Shape(it.Label, spec), row.X+10, row.Y+(mn.RowH+mt.Ascent-mt.Descent)/2, ink{color: premul(c, 1)}, m, &inner)
	}
	q.borders(css.NewStyle(nil, "block"), r, [4]float64{1, 1, 1, 1}, func() (b [4]css.BorderSide) {
		for i := range b {
			b[i] = css.BorderSide{Width: css.L(1), Style: "solid", Color: gray}
		}
		return
	}(), corners{}, m, clip)
}
