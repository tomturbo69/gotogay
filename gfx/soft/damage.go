package soft

import (
	"bytes"
	"image"
	"slices"

	"gotogay/gfx"
)

// frame remembers a display list to find out what the next one changes.
type frame struct {
	atlas  *gfx.Atlas // nil if unknown
	resets int
	clear  [4]float32
	items  []item
	quads  []gfx.Quad
	ramps  [][]byte
}

// item is a quad or a layer operation, in painting order.
type item struct {
	op      gfx.Op
	quad    int
	image   *gfx.Image
	opacity float64
	bounds  gfx.Rect
}

func items(l *gfx.List) []item {
	out := make([]item, 0, len(l.Quads)+8)
	for _, c := range l.Cmds {
		if c.Op != gfx.DrawQuads {
			out = append(out, item{op: c.Op, opacity: c.Opacity, bounds: c.Bounds})
			continue
		}
		for i := c.Start; i < c.End; i++ {
			it := item{quad: i}
			if int(l.Quads[i].Kind) == gfx.Texture {
				it.image = c.Image
			}
			out = append(out, it)
		}
	}
	return out
}

func (f *frame) set(l *gfx.List, a *gfx.Atlas) {
	f.atlas, f.resets, f.clear = a, a.Resets, l.Clear
	f.items = items(l)
	f.quads = append(f.quads[:0], l.Quads...)
	f.ramps = slices.Clone(l.Ramps)
}

// damage returns the area in which l may differ from f.
func (f *frame) damage(l *gfx.List, a *gfx.Atlas, now, before []shape, all image.Rectangle) image.Rectangle {
	if f.atlas != a || f.resets != a.Resets || f.clear != l.Clear || !slices.EqualFunc(f.ramps, l.Ramps, bytes.Equal) {
		return all
	}
	x, y := f.items, items(l)
	var area image.Rectangle
	add := func(s *shape) {
		if !s.skip {
			area = area.Union(image.Rect(s.x0, s.y0, max(s.x0, s.x1), max(s.y0, s.y1)))
		}
	}
	same := func(i, j int) bool {
		p, q := &x[i], &y[j]
		return p.op == q.op && p.image == q.image && p.opacity == q.opacity && p.bounds == q.bounds && (p.op != gfx.DrawQuads || f.quads[p.quad] == l.Quads[q.quad])
	}
	// Usually the same quads are drawn with other values.
	aligned := len(x) == len(y)
	for i := 0; aligned && i < len(x); i++ {
		aligned = x[i].op == y[i].op
	}
	if aligned {
		var open []gfx.Rect
		for i := range x {
			switch x[i].op {
			case gfx.PushLayer:
				if x[i].bounds != y[i].bounds {
					return all
				}
				open = append(open, x[i].bounds)
			case gfx.PopLayer:
				if n := len(open); n > 0 {
					if b := open[n-1]; x[i].opacity != y[i].opacity {
						area = area.Union(image.Rect(floor(b.X), floor(b.Y), ceil(b.X+b.W), ceil(b.Y+b.H)))
					}
					open = open[:n-1]
				}
			default:
				if !same(i, i) {
					add(&before[x[i].quad])
					add(&now[y[i].quad])
				}
			}
		}
		return area.Intersect(all)
	}
	// Otherwise find the part that was replaced.
	i := 0
	for i < len(x) && i < len(y) && same(i, i) {
		i++
	}
	n, m := len(x), len(y)
	for n > i && m > i && same(n-1, m-1) {
		n--
		m--
	}
	for _, it := range x[i:n] {
		if it.op != gfx.DrawQuads {
			return all
		}
		add(&before[it.quad])
	}
	for _, it := range y[i:m] {
		if it.op != gfx.DrawQuads {
			return all
		}
		add(&now[it.quad])
	}
	return area.Intersect(all)
}
