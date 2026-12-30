package paint

import (
	"math"
	"strings"

	"gotogay/css"
	"gotogay/gfx"
	"gotogay/layout"
)

type corners = [4][2]float64

// radii returns used corner radii, reduced so that they do not overlap.
func radii(s *css.Style, w, h float64) corners {
	var r corners
	any := false
	for i := range 4 {
		r[i] = [2]float64{math.Max(0, s.Radius[i][0].Resolve(w)), math.Max(0, s.Radius[i][1].Resolve(h))}
		if r[i][0] == 0 || r[i][1] == 0 {
			r[i] = [2]float64{}
		} else {
			any = true
		}
	}
	if !any {
		return r
	}
	k := 1.0
	fit := func(size, sum float64) {
		if sum > size && sum > 0 {
			k = math.Min(k, size/sum)
		}
	}
	fit(w, r[0][0]+r[1][0])
	fit(w, r[3][0]+r[2][0])
	fit(h, r[0][1]+r[3][1])
	fit(h, r[1][1]+r[2][1])
	for i := range r {
		r[i][0] *= k
		r[i][1] *= k
	}
	return r
}

// inset shrinks radii by border widths (negative values enlarge them).
func inset(r corners, d [4]float64) corners {
	for i := range r {
		x, y := d[left], d[top]
		if i == 1 || i == 2 {
			x = d[right]
		}
		if i >= 2 {
			y = d[bottom]
		}
		if r[i][0] > 0 {
			r[i] = [2]float64{math.Max(0, r[i][0]-x), math.Max(0, r[i][1]-y)}
			if r[i][0] == 0 || r[i][1] == 0 {
				r[i] = [2]float64{}
			}
		}
	}
	return r
}

func shrink(r gfx.Rect, d [4]float64) gfx.Rect {
	return gfx.Rect{X: r.X + d[left], Y: r.Y + d[top], W: math.Max(0, r.W-d[left]-d[right]), H: math.Max(0, r.H-d[top]-d[bottom])}
}

// snap moves the edges of r to device pixel boundaries.
func snap(r gfx.Rect, m gfx.Matrix) gfx.Rect {
	if !m.Aligned() {
		return r
	}
	rx := func(v float64) float64 { return (math.Round(v*m[0]+m[4]) - m[4]) / m[0] }
	ry := func(v float64) float64 { return (math.Round(v*m[3]+m[5]) - m[5]) / m[3] }
	x, y := rx(r.X), ry(r.Y)
	x1, y1 := rx(r.X+r.W), ry(r.Y+r.H)
	// Thin lines stay visible.
	if x1 == x && r.W*m[0] >= 0.25 {
		x1 += 1 / m[0]
	}
	if y1 == y && r.H*m[3] >= 0.25 {
		y1 += 1 / m[3]
	}
	return gfx.Rect{X: x, Y: y, W: x1 - x, H: y1 - y}
}

// snapWidth rounds a border width to whole device pixels, at least one.
func (p *painter) snapWidth(w float64) float64 {
	if w <= 0 {
		return 0
	}
	return math.Max(1, math.Floor(w*p.Scale+0.01)) / p.Scale
}

func quad(kind int, r gfx.Rect, rad corners) gfx.Quad {
	q := gfx.Quad{Kind: float32(kind), X: float32(r.X), Y: float32(r.Y), W: float32(r.W), H: float32(r.H), Opacity: 1}
	for i, c := range rad {
		q.RX[i], q.RY[i] = float32(c[0]), float32(c[1])
	}
	return q
}

func aux(r gfx.Rect) [4]float32 {
	return [4]float32{float32(r.X), float32(r.Y), float32(r.X + r.W), float32(r.Y + r.H)}
}

func (p *painter) fill(r gfx.Rect, c [4]float32, m gfx.Matrix, clip *gfx.Clip) {
	p.fillRound(r, corners{}, c, m, clip)
}

func (p *painter) fillRound(r gfx.Rect, rad corners, c [4]float32, m gfx.Matrix, clip *gfx.Clip) {
	if c[3] == 0 || r.Empty() {
		return
	}
	q := quad(gfx.Fill, r, rad)
	q.Color = c
	p.l.Add(q, m, clip, nil)
}

// decorate paints everything that belongs to the box itself.
func (p *painter) decorate(b *layout.Box) {
	if b.Kind == layout.Inline || b.Kind == layout.Text || b.Kind == layout.Break {
		return
	}
	g := p.geom(b)
	r := gfx.Rect{W: b.W, H: b.H}
	if b != p.t.Root {
		p.hit(b, b.Node, g.m, r, g.clip, nil)
	}
	s := b.Style
	if s.Visibility != "visible" {
		return
	}
	sides := s.Border
	if b.Sides != nil {
		sides = *b.Sides
	}
	skip := ""
	if b == p.bgBox {
		skip = "background"
	}
	rad := radii(s, b.W, b.H)
	if lg := b.Legend; lg != nil {
		// The border runs through the middle of the legend, behind it.
		d := math.Max(0, (lg.H-b.Border[top])/2)
		r.Y, r.H = r.Y+d, r.H-d
		x0, x1 := lg.X, lg.X+lg.W
		p.boxDecor(s, r, b.Border, b.Padding, [4]css.BorderSide{}, rad, g.m, g.clip, skip)
		for _, part := range []gfx.Rect{{X: 0, Y: 0, W: x0, H: b.H}, {X: x1, Y: 0, W: b.W - x1, H: b.H}, {X: x0, Y: r.Y + b.Border[top], W: x1 - x0, H: b.H}} {
			c := g.clip.Clip(g.m, part, 0)
			p.borders(s, snap(r, g.m), b.Border, sides, rad, g.m, &c)
		}
	} else {
		p.boxDecor(s, r, b.Border, b.Padding, sides, rad, g.m, g.clip, skip)
	}
	if b.Marker != nil {
		p.marker(b, g)
	}
	if b.Kind == layout.Replaced {
		p.replaced(b, g)
	}
	if b.Node != nil && b.Pseudo == "" && b.Node.Tag == "select" {
		p.selectArrow(b, g)
	}
	if b.Node != nil && b.Node == p.Focus && b.Pseudo == "" && b.Editor() != nil && b.Node.Control != nil {
		c := b.Node.Control
		for _, q := range b.Selection(c.SelStart, c.SelEnd) {
			p.fill(gfx.Rect{X: q[0], Y: q[1], W: q[2], H: q[3]}, premul(css.Color{R: 0x33, G: 0x99, B: 0xff, A: 110}, 1), g.inner, g.innerClip)
		}
	}
}

// boxDecor paints shadows, backgrounds and borders.
func (p *painter) boxDecor(s *css.Style, r gfx.Rect, bd, pad [4]float64, sides [4]css.BorderSide, rad corners, m gfx.Matrix, clip *gfx.Clip, skip string) {
	r = snap(r, m)
	if r.Empty() && len(s.Shadow) == 0 {
		return
	}
	for i := len(s.Shadow) - 1; i >= 0; i-- {
		sh := s.Shadow[i]
		if sh.Inset {
			continue
		}
		sp := sh.Spread.V
		o := gfx.Rect{X: r.X + sh.X.V - sp, Y: r.Y + sh.Y.V - sp, W: r.W + 2*sp, H: r.H + 2*sp}
		if o.Empty() {
			continue
		}
		q := quad(gfx.Shadow, o, inset(rad, [4]float64{-sp, -sp, -sp, -sp}))
		q.Param = float32(sh.Blur.V / 2)
		q.Aux = aux(r)
		for i := range q.RY {
			q.RY[i] = float32(rad[i][0])
		}
		q.Color = premul(s.Resolve(sh.Color), p.alpha)
		p.l.Add(q, m, clip, nil)
	}
	var sw [4]float64
	for i := range sw {
		sw[i] = p.snapWidth(bd[i])
	}
	if skip != "background" {
		if !s.Masked { // better no icon than a solid square
			p.background(s, r, sw, pad, rad, m, clip)
		}
	}
	for i := len(s.Shadow) - 1; i >= 0; i-- {
		sh := s.Shadow[i]
		if !sh.Inset {
			continue
		}
		in, ir := shrink(r, sw), inset(rad, sw)
		sp := sh.Spread.V
		hole := gfx.Rect{X: in.X + sh.X.V + sp, Y: in.Y + sh.Y.V + sp, W: math.Max(0, in.W-2*sp), H: math.Max(0, in.H-2*sp)}
		q := quad(gfx.Inset, hole, inset(ir, [4]float64{sp, sp, sp, sp}))
		q.Param = float32(sh.Blur.V / 2)
		q.Aux = aux(in)
		for i := range q.RY {
			q.RY[i] = float32(ir[i][0])
		}
		q.Color = premul(s.Resolve(sh.Color), p.alpha)
		p.l.Add(q, m, clip, nil)
	}
	p.borders(s, r, bd, sides, rad, m, clip)
}

func pick[T any](l []T, i int, def T) T {
	if len(l) == 0 {
		return def
	}
	return l[i%len(l)]
}

func (p *painter) background(s *css.Style, r gfx.Rect, bd, pad [4]float64, rad corners, m gfx.Matrix, clip *gfx.Clip) {
	area := func(box string) (gfx.Rect, corners) {
		switch box {
		case "padding-box":
			return shrink(r, bd), inset(rad, bd)
		case "content-box":
			d := bd
			for i := range d {
				d[i] += pad[i]
			}
			return shrink(r, d), inset(rad, d)
		}
		return r, rad
	}
	last := pick(s.BgClip, max(0, len(s.BgImage)-1), "border-box")
	if c := s.Resolve(s.BgColor); c.A > 0 && last != "text" {
		a, ar := area(last)
		p.fillRound(a, ar, premul(c, p.alpha), m, clip)
	}
	for i := len(s.BgImage) - 1; i >= 0; i-- {
		if s.BgImage[i].Kind == css.NoImage {
			continue
		}
		cl := pick(s.BgClip, i, "border-box")
		if cl == "text" {
			continue
		}
		a, ar := area(cl)
		p.bgImage(s, i, a, ar, func(o string) gfx.Rect { q, _ := area(o); return q }, m, clip)
	}
}

func (p *painter) bgImages(s *css.Style, area gfx.Rect, rad corners, origin func(string) gfx.Rect, m gfx.Matrix, clip *gfx.Clip) {
	for i := len(s.BgImage) - 1; i >= 0; i-- {
		if s.BgImage[i].Kind != css.NoImage {
			p.bgImage(s, i, area, rad, origin, m, clip)
		}
	}
}

// bgImage paints one background layer into area.
func (p *painter) bgImage(s *css.Style, i int, area gfx.Rect, rad corners, origin func(string) gfx.Rect, m gfx.Matrix, clip *gfx.Clip) {
	if area.Empty() {
		return
	}
	im := s.BgImage[i]
	org := origin(pick(s.BgOrigin, i, "padding-box"))
	if pick(s.BgAttach, i, "scroll") == "fixed" {
		if inv, ok := m.Invert(); ok {
			org = inv.Bounds(gfx.Rect{W: float64(p.W), H: float64(p.H)})
		}
	}
	var pic *gfx.Image
	nw, nh := 0.0, 0.0
	if im.Kind == css.URLImage {
		if pic = p.Image(im.URL); pic == nil {
			return
		}
		nw, nh = float64(pic.Pix.Rect.Dx()), float64(pic.Pix.Rect.Dy())
	}
	sz := pick(s.BgSize, i, css.BgSize{W: css.Length{U: css.Auto}, H: css.Length{U: css.Auto}})
	tw, th := org.W, org.H
	switch {
	case sz.Fit != "":
		if nw > 0 && nh > 0 {
			k := math.Max(org.W/nw, org.H/nh)
			if sz.Fit == "contain" {
				k = math.Min(org.W/nw, org.H/nh)
			}
			tw, th = nw*k, nh*k
		}
	default:
		aw, ah := sz.W.IsAuto(), sz.H.IsAuto()
		if !aw {
			tw = sz.W.Resolve(org.W)
		}
		if !ah {
			th = sz.H.Resolve(org.H)
		}
		if nw > 0 && nh > 0 {
			switch {
			case aw && ah:
				tw, th = nw, nh
			case aw:
				tw = th * nw / nh
			case ah:
				th = tw * nh / nw
			}
		}
	}
	rep := pick(s.BgRepeat, i, [2]string{"repeat", "repeat"})
	if rep[0] == "round" && tw > 0 {
		tw = org.W / math.Max(1, math.Round(org.W/tw))
	}
	if rep[1] == "round" && th > 0 {
		th = org.H / math.Max(1, math.Round(org.H/th))
	}
	if !(tw > 0) || !(th > 0) {
		return
	}
	pos := pick(s.BgPos, i, [2]css.Length{})
	tile := gfx.Rect{X: org.X + pos[0].Resolve(org.W-tw), Y: org.Y + pos[1].Resolve(org.H-th), W: tw, H: th}
	draw := area
	if rep[0] == "no-repeat" {
		x := math.Max(draw.X, tile.X)
		draw.X, draw.W = x, math.Min(draw.X+draw.W, tile.X+tile.W)-x
	}
	if rep[1] == "no-repeat" {
		y := math.Max(draw.Y, tile.Y)
		draw.Y, draw.H = y, math.Min(draw.Y+draw.H, tile.Y+tile.H)-y
	}
	if draw.Empty() {
		return
	}
	draw = snap(draw, m)
	drad := rad
	if draw != area && rad != (corners{}) { // keep the area's corners through a clip
		c := clip.Clip(m, area, math.Max(rad[0][0], rad[2][0]))
		clip, drad = &c, corners{}
	}
	if pic != nil {
		q := quad(gfx.Texture, draw, drad)
		kx, ky := nw/tw, nh/th
		q.Aux = [4]float32{float32((draw.X - tile.X) * kx), float32((draw.Y - tile.Y) * ky),
			float32((draw.X + draw.W - tile.X) * kx), float32((draw.Y + draw.H - tile.Y) * ky)}
		if rep[0] != "no-repeat" || rep[1] != "no-repeat" {
			q.Repeat = 1
		}
		q.Opacity = float32(p.alpha)
		p.l.Add(q, m, clip, pic)
		return
	}
	one := func(r, t gfx.Rect, rad corners, clip *gfx.Clip) {
		q := quad(gfx.Fill, r, rad)
		if p.gradient(&q, im, s, t) {
			p.l.Add(q, m, clip, nil)
		}
	}
	eps := 0.01
	if draw.X >= tile.X-eps && draw.Y >= tile.Y-eps && draw.X+draw.W <= tile.X+tile.W+1 && draw.Y+draw.H <= tile.Y+tile.H+1 {
		one(draw, tile, drad, clip)
		return
	}
	// Tile a gradient with one quad per repetition, limited to what is visible.
	if drad != (corners{}) {
		c := clip.Clip(m, area, math.Max(rad[0][0], rad[2][0]))
		clip = &c
	}
	vis := draw
	if inv, ok := m.Invert(); ok {
		vis = vis.Intersect(inv.Bounds(clip.Scissor))
	}
	if vis.Empty() {
		return
	}
	x0, y0 := math.Floor((vis.X-tile.X)/tw), math.Floor((vis.Y-tile.Y)/th)
	nx, ny := math.Ceil((vis.X+vis.W-tile.X)/tw)-x0, math.Ceil((vis.Y+vis.H-tile.Y)/th)-y0
	if nx*ny > 20000 {
		return
	}
	for y := range int(ny) {
		for x := range int(nx) {
			t := gfx.Rect{X: tile.X + (x0+float64(x))*tw, Y: tile.Y + (y0+float64(y))*th, W: tw, H: th}
			one(snap(t, m).Intersect(draw), t, corners{}, clip)
		}
	}
}

// gradient sets up q to paint im as if sized to t.
func (p *painter) gradient(q *gfx.Quad, im css.Image, s *css.Style, t gfx.Rect) bool {
	if t.Empty() {
		return false
	}
	length := 1.0
	switch im.Kind {
	case css.LinearGradient:
		dx, dy := float64(im.ToX), float64(im.ToY)
		switch {
		case dx != 0 && dy != 0:
			dx, dy = dx*t.H, dy*t.W
		case dx == 0 && dy == 0:
			sn, cs := math.Sincos(im.Angle * math.Pi / 180)
			dx, dy = sn, -cs
		}
		n := math.Hypot(dx, dy)
		dx, dy = dx/n, dy/n
		length = math.Abs(t.W*dx) + math.Abs(t.H*dy)
		q.Param = gfx.Linear
		q.Grad = [4]float32{float32(t.X + t.W/2 - dx*length/2), float32(t.Y + t.H/2 - dy*length/2), float32(dx / length), float32(dy / length)}
	case css.RadialGradient:
		cx, cy := im.Pos[0].Resolve(t.W), im.Pos[1].Resolve(t.H)
		nx, fx := math.Min(math.Abs(cx), math.Abs(t.W-cx)), math.Max(math.Abs(cx), math.Abs(t.W-cx))
		ny, fy := math.Min(math.Abs(cy), math.Abs(t.H-cy)), math.Max(math.Abs(cy), math.Abs(t.H-cy))
		var rx, ry float64
		switch im.Extent {
		case "closest-side":
			rx, ry = nx, ny
			if im.Circle {
				rx = math.Min(nx, ny)
				ry = rx
			}
		case "farthest-side":
			rx, ry = fx, fy
			if im.Circle {
				rx = math.Max(fx, fy)
				ry = rx
			}
		case "closest-corner", "farthest-corner":
			x, y := fx, fy
			if im.Extent == "closest-corner" {
				x, y = nx, ny
			}
			if im.Circle {
				rx = math.Hypot(x, y)
				ry = rx
			} else {
				rx, ry = x*math.Sqrt2, y*math.Sqrt2
			}
		default:
			rx, ry = im.Size[0].Resolve(t.W), im.Size[1].Resolve(t.H)
		}
		rx, ry = math.Max(rx, 0.01), math.Max(ry, 0.01)
		length = rx
		q.Param = gfx.Radial
		q.Grad = [4]float32{float32(t.X + cx), float32(t.Y + cy), float32(1 / rx), float32(1 / ry)}
	case css.ConicGradient:
		q.Param = gfx.Conic
		q.Grad = [4]float32{float32(t.X + im.Pos[0].Resolve(t.W)), float32(t.Y + im.Pos[1].Resolve(t.H)), float32(im.Angle / 360), 1}
	default:
		return false
	}
	// Place the stops.
	n := len(im.Stops)
	st := make([]gfx.RampStop, n)
	for i, c := range im.Stops {
		at := math.NaN()
		switch {
		case c.HasPos:
			at = c.Pos.Resolve(length) / length
		case i == 0:
			at = 0
		case i == n-1:
			at = 1
		}
		if i > 0 && at == at {
			for j := i - 1; j >= 0; j-- {
				if st[j].At == st[j].At {
					at = math.Max(at, st[j].At)
					break
				}
			}
		}
		st[i] = gfx.RampStop{At: at, Color: premul(s.Resolve(c.Color), 1)}
	}
	for i := 1; i < n; i++ {
		if st[i].At != st[i].At {
			j := i
			for st[j].At != st[j].At {
				j++
			}
			for k := i; k < j; k++ {
				st[k].At = st[i-1].At + (st[j].At-st[i-1].At)*float64(k-i+1)/float64(j-i+1)
			}
		}
	}
	// Map the used range of stops onto the ramp.
	a, z := st[0].At, st[n-1].At
	if im.Repeating && z > a || a < 0 || z > 1 {
		w := z - a
		if w <= 0 {
			w = 1
		}
		for i := range st {
			st[i].At = (st[i].At - a) / w
		}
		switch im.Kind {
		case css.LinearGradient:
			// Moving the start by a*length along the unit direction d, where
			// Grad[2:] is d/length.
			q.Grad[0] += float32(a * length * length * float64(q.Grad[2]))
			q.Grad[1] += float32(a * length * length * float64(q.Grad[3]))
			q.Grad[2] /= float32(w)
			q.Grad[3] /= float32(w)
		case css.RadialGradient:
			if a > 0 { // a ring of the first colour precedes the ramp
				for i := range st {
					st[i].At = a/z + st[i].At*w/z
				}
				w = z
			}
			q.Grad[2] /= float32(w)
			q.Grad[3] /= float32(w)
		case css.ConicGradient:
			q.Grad[3] = float32(1 / w)
		}
	}
	if im.Repeating {
		q.Repeat = 1
	}
	q.Opacity = float32(p.alpha)
	q.Ramp = float32(p.l.AddRamp(st))
	return true
}

// ---- borders

func shade(c css.Color, k float64) css.Color {
	f := func(v uint8) uint8 { return uint8(math.Max(0, math.Min(255, float64(v)*k))) }
	return css.Color{R: f(c.R), G: f(c.G), B: f(c.B), A: c.A}
}

func (p *painter) borders(s *css.Style, r gfx.Rect, bd [4]float64, sides [4]css.BorderSide, rad corners, m gfx.Matrix, clip *gfx.Clip) {
	var w [4]float64
	any := false
	for i := range w {
		if sides[i].Style != "" && sides[i].W() > 0 {
			w[i] = p.snapWidth(bd[i])
		}
		any = any || w[i] > 0
	}
	if !any {
		return
	}
	ring := func(out, in [4]float64, side int, c css.Color) { // between two insets
		if c.A == 0 {
			return
		}
		o := shrink(r, out)
		q := quad(gfx.Border, o, inset(rad, out))
		q.Aux = aux(shrink(r, in))
		q.Side = float32(side)
		q.Color = premul(c, p.alpha)
		p.l.Add(q, m, clip, nil)
	}
	part := func(k float64) (d [4]float64) {
		for i := range d {
			d[i] = w[i] * k
		}
		return
	}
	draw := func(b css.BorderSide, i, side int) {
		c := s.Resolve(b.Color)
		zero := [4]float64{}
		switch b.Style {
		case "dashed", "dotted":
			p.dashes(r, w, rad, i, side == 0, b.Style == "dotted", premul(c, p.alpha), m, clip)
		case "double":
			if w[i]*p.Scale < 3 {
				ring(zero, w, side, c)
				return
			}
			ring(zero, part(1.0/3), side, c)
			ring(part(2.0/3), w, side, c)
		case "groove", "ridge":
			dark, light := shade(c, 0.6), c
			if (b.Style == "groove") != (i == top || i == left) {
				dark, light = light, dark
			}
			ring(zero, part(0.5), i+1, dark)
			ring(part(0.5), w, i+1, light)
		case "inset", "outset":
			if (b.Style == "inset") == (i == top || i == left) {
				c = shade(c, 0.6)
			}
			ring(zero, w, i+1, c)
		default:
			ring(zero, w, side, c)
		}
	}
	same := true
	for i := 1; i < 4; i++ {
		same = same && sides[i].Style == sides[0].Style && sides[i].Color == sides[0].Color && w[i] > 0
	}
	if same && w[0] > 0 && !strings.Contains("groove ridge inset outset", sides[0].Style) {
		draw(sides[0], 0, 0)
		return
	}
	for i := range sides {
		if w[i] > 0 {
			draw(sides[i], i, i+1)
		}
	}
}

// dashes paints a dashed or dotted border along its centre line: all sides
// when uniform, else just one.
func (p *painter) dashes(r gfx.Rect, w [4]float64, rad corners, side int, uniform, dotted bool, c [4]float32, m gfx.Matrix, clip *gfx.Clip) {
	t := w[side]
	on, off := 2*t, 2*t
	if t*p.Scale < 3 {
		on, off = 3*t, 3*t
	}
	if dotted {
		on, off = t, t
	}
	dash := func(x, y, dx, dy, l float64) { // centred at (x, y) with direction d
		q := quad(gfx.Fill, gfx.Rect{X: -l / 2, Y: -t / 2, W: l, H: t}, corners{})
		if dotted && t*p.Scale >= 2.5 {
			q.RX = [4]float32{float32(t / 2), float32(t / 2), float32(t / 2), float32(t / 2)}
			q.RY = q.RX
		}
		q.Color = c
		p.l.Add(q, m.Mul(gfx.Matrix{dx, dy, -dy, dx, x, y}), clip, nil)
	}
	type seg struct {
		length float64
		at     func(d float64) (x, y, dx, dy float64)
	}
	line := func(x0, y0, x1, y1 float64) seg {
		l := math.Hypot(x1-x0, y1-y0)
		if l == 0 {
			return seg{}
		}
		dx, dy := (x1-x0)/l, (y1-y0)/l
		return seg{l, func(d float64) (float64, float64, float64, float64) { return x0 + dx*d, y0 + dy*d, dx, dy }}
	}
	x0, y0, x1, y1 := r.X+t/2, r.Y+t/2, r.X+r.W-t/2, r.Y+r.H-t/2
	var path []seg
	if uniform {
		var a [4]float64 // circular approximation of the radii at the centre line
		for i := range a {
			a[i] = math.Max(0, (rad[i][0]+rad[i][1])/2-t/2)
		}
		arc := func(cx, cy, q, from float64) seg {
			if q == 0 {
				return seg{}
			}
			return seg{q * math.Pi / 2, func(d float64) (float64, float64, float64, float64) {
				sn, cs := math.Sincos(from + d/q)
				return cx + q*cs, cy + q*sn, -sn, cs
			}}
		}
		path = []seg{line(x0+a[0], y0, x1-a[1], y0), arc(x1-a[1], y0+a[1], a[1], -math.Pi/2), line(x1, y0+a[1], x1, y1-a[2]), arc(x1-a[2], y1-a[2], a[2], 0),
			line(x1-a[2], y1, x0+a[3], y1), arc(x0+a[3], y1-a[3], a[3], math.Pi/2), line(x0, y1-a[3], x0, y0+a[0]), arc(x0+a[0], y0+a[0], a[0], math.Pi)}
	} else {
		path = []seg{[]seg{line(r.X, y0, r.X+r.W, y0), line(x1, r.Y, x1, r.Y+r.H), line(r.X, y1, r.X+r.W, y1), line(x0, r.Y, x0, r.Y+r.H)}[side]}
	}
	total := 0.0
	for _, s := range path {
		total += s.length
	}
	if total <= 0 {
		return
	}
	n := math.Max(1, math.Round(total/(on+off)))
	if !uniform { // begin and end with a dash
		n = math.Max(1, math.Round((total+off)/(on+off)))
		if n > 1 {
			off = (total - n*on) / (n - 1)
		}
	} else {
		off = total/n - on
	}
	if n > 5000 {
		return
	}
	d := on / 2
	for range int(n) {
		at := d
		for _, s := range path {
			if at <= s.length && s.length > 0 {
				x, y, dx, dy := s.at(at)
				dash(x, y, dx, dy, on)
				break
			}
			at -= s.length
		}
		d += on + off
	}
}

func (p *painter) outline(b *layout.Box) {
	if b.Style.Outline.W() > 0 && b.Style.Visibility == "visible" && b.Kind != layout.Text {
		g := p.geom(b)
		p.outlineRect(b.Style, gfx.Rect{W: b.W, H: b.H}, radii(b.Style, b.W, b.H), g.m, g.clip)
	}
}

func (p *painter) outlineRect(s *css.Style, r gfx.Rect, rad corners, m gfx.Matrix, clip *gfx.Clip) {
	w := p.snapWidth(s.Outline.W())
	d := w + s.OutlineOffset.V
	out := gfx.Rect{X: r.X - d, Y: r.Y - d, W: r.W + 2*d, H: r.H + 2*d}
	side := s.Outline
	if side.Style == "auto" {
		side.Style = "solid"
	}
	p.borders(s, snap(out, m), [4]float64{w, w, w, w}, [4]css.BorderSide{side, side, side, side}, inset(rad, [4]float64{-d, -d, -d, -d}), m, clip)
}
