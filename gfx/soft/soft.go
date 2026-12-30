// Package soft renders display lists on the CPU.
package soft

import (
	"image"
	"math"
	"runtime"
	"sync"

	"gotogay/gfx"
)

// Renderer draws into Image using all processors.
type Renderer struct {
	Image *image.RGBA
	// Present, if set, shows the changed part of the finished frame.
	Present func(m *image.RGBA, changed image.Rectangle) error

	last   frame
	shapes []shape
}

// Invalidate makes the next frame a complete one.
func (r *Renderer) Invalidate() { r.last.atlas = nil }

func (r *Renderer) Name() string { return "CPU" }
func (r *Renderer) Close()       {}

// surface is a horizontal band of a frame or layer.
type surface struct {
	pix            []byte
	stride         int
	x0, y0, x1, y1 int // device rectangle covered by pix
}

func (r *Renderer) Render(l *gfx.List, a *gfx.Atlas, w, h int) error {
	if r.Image == nil || r.Image.Rect.Dx() != w || r.Image.Rect.Dy() != h {
		r.Image = image.NewRGBA(image.Rect(0, 0, w, h))
		r.Invalidate()
	}
	shapes := make([]shape, len(l.Quads))
	for i := range l.Quads {
		shapes[i].prepare(&l.Quads[i])
	}
	area := r.last.damage(l, a, shapes, r.shapes, r.Image.Rect)
	r.last.set(l, a)
	r.shapes = shapes
	if area.Empty() {
		return nil
	}
	var bg [4]byte
	for j, v := range l.Clear {
		bg[j] = byte(v*255 + 0.5)
	}
	// Bands are small so that uneven content spreads over the workers.
	const band = 32
	n := (area.Dy() + band - 1) / band
	next := make(chan int, n)
	for i := range n {
		next <- i
	}
	close(next)
	var wg sync.WaitGroup
	for range min(n, max(1, runtime.GOMAXPROCS(0)-1), 16) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := &painter{l: l, atlas: a, shapes: shapes}
			for i := range next {
				y0 := area.Min.Y + i*band
				y1 := min(area.Max.Y, y0+band)
				s := &surface{r.Image.Pix[y0*r.Image.Stride+area.Min.X*4:], r.Image.Stride, area.Min.X, y0, area.Max.X, y1}
				for y := range y1 - y0 {
					row := s.pix[y*s.stride:][:area.Dx()*4]
					for j := 0; j < len(row); j += 4 {
						copy(row[j:j+4], bg[:])
					}
				}
				p.run(s)
			}
		}()
	}
	wg.Wait()
	if r.Present != nil {
		return r.Present(r.Image, area)
	}
	return nil
}

type painter struct {
	l      *gfx.List
	atlas  *gfx.Atlas
	shapes []shape
}

func (p *painter) run(base *surface) {
	stack := []*surface{base}
	for i := range p.l.Cmds {
		c := &p.l.Cmds[i]
		dst := stack[len(stack)-1]
		switch c.Op {
		case gfx.DrawQuads:
			for i := c.Start; i < c.End; i++ {
				p.draw(dst, &p.l.Quads[i], &p.shapes[i], c.Image)
			}
		case gfx.PushLayer:
			b := c.Bounds
			x0, y0 := max(dst.x0, floor(b.X)), max(dst.y0, floor(b.Y))
			x1, y1 := max(x0, min(dst.x1, ceil(b.X+b.W))), max(y0, min(dst.y1, ceil(b.Y+b.H)))
			stack = append(stack, &surface{make([]byte, (x1-x0)*(y1-y0)*4), (x1 - x0) * 4, x0, y0, x1, y1})
		case gfx.PopLayer:
			if len(stack) < 2 {
				continue
			}
			stack = stack[:len(stack)-1]
			under := stack[len(stack)-1]
			k := uint32(c.Opacity*256 + 0.5)
			for y := dst.y0; y < dst.y1; y++ {
				s := dst.pix[(y-dst.y0)*dst.stride:][:dst.stride]
				d := under.pix[(y-under.y0)*under.stride+(dst.x0-under.x0)*4:][:dst.stride]
				for i := 0; i < len(s); i += 4 {
					if s[i+3] == 0 {
						continue
					}
					ia := 256 - (uint32(s[i+3])*k+127)/255
					for j := i; j < i+4; j++ {
						d[j] = uint8(min(255, (uint32(s[j])*k+uint32(d[j])*ia+128)>>8))
					}
				}
			}
		}
	}
}

func floor(v float64) int { return int(math.Floor(math.Max(-1e6, math.Min(1e6, v)))) }
func ceil(v float64) int  { return int(math.Ceil(math.Max(-1e6, math.Min(1e6, v)))) }

// shape holds per-quad values that do not depend on the pixel.
type shape struct {
	skip           bool
	ia, ib, ic, id float32 // device to local
	ie, if_        float32
	px             float32 // local units per device pixel
	cpx            float32 // clip-space units per device pixel
	x0, y0, x1, y1 int     // device bounds, clipped where possible
	aligned        bool
	clip           bool // the clip needs evaluation per pixel
	round          bool
	maxL, maxR     float32 // largest radii on the left and right
	maxT, maxB     float32
	inner          [4]float32 // Border: radii of the inner edge
	innerY         [4]float32
	hole           bool // Aux bounds an area without paint
	hx0, hx1       float32
	hy0, hy1       float32
}

func (s *shape) prepare(q *gfx.Quad) {
	m := gfx.Matrix{float64(q.A), float64(q.B), float64(q.C), float64(q.D), float64(q.E), float64(q.F)}
	inv, ok := m.Invert()
	if !ok {
		s.skip = true
		return
	}
	s.ia, s.ib, s.ic, s.id, s.ie, s.if_ = float32(inv[0]), float32(inv[1]), float32(inv[2]), float32(inv[3]), float32(inv[4]), float32(inv[5])
	s.px = float32(inv.Scale())
	s.aligned = m.Aligned()
	r := gfx.Rect{X: float64(q.X), Y: float64(q.Y), W: float64(q.W), H: float64(q.H)}
	switch int(q.Kind) {
	case gfx.Shadow:
		e := 3 * float64(q.Param)
		r.X, r.Y, r.W, r.H = r.X-e, r.Y-e, r.W+2*e, r.H+2*e
	case gfx.Inset:
		r = gfx.Rect{X: float64(q.Aux[0]), Y: float64(q.Aux[1]), W: float64(q.Aux[2] - q.Aux[0]), H: float64(q.Aux[3] - q.Aux[1])}
	}
	b := m.Bounds(r)
	s.x0, s.y0 = floor(b.X), floor(b.Y)
	s.x1, s.y1 = ceil(b.X+b.W), ceil(b.Y+b.H)
	s.x0, s.y0 = max(s.x0, int(q.Scissor[0])), max(s.y0, int(q.Scissor[1]))
	s.x1, s.y1 = min(s.x1, int(q.Scissor[2])), min(s.y1, int(q.Scissor[3]))
	if q.ClipOn > 0 {
		c := gfx.Matrix{float64(q.CA), float64(q.CB), float64(q.CC), float64(q.CD), float64(q.CE), float64(q.CF)}
		s.cpx = float32(c.Scale())
		s.clip = true
	}
	for i := range 4 {
		s.round = s.round || q.RX[i] > 0 && q.RY[i] > 0
	}
	s.maxL, s.maxR = max(q.RX[0], q.RX[3]), max(q.RX[1], q.RX[2])
	s.maxT, s.maxB = max(q.RY[0], q.RY[1]), max(q.RY[2], q.RY[3])
	switch int(q.Kind) {
	case gfx.Border:
		l, t, r, b := q.Aux[0]-q.X, q.Aux[1]-q.Y, q.X+q.W-q.Aux[2], q.Y+q.H-q.Aux[3]
		s.inner = [4]float32{max(0, q.RX[0]-l), max(0, q.RX[1]-r), max(0, q.RX[2]-r), max(0, q.RX[3]-l)}
		s.innerY = [4]float32{max(0, q.RY[0]-t), max(0, q.RY[1]-t), max(0, q.RY[2]-b), max(0, q.RY[3]-b)}
		s.setHole(q.Aux, s.inner, s.innerY)
	case gfx.Shadow:
		s.setHole(q.Aux, q.RY, q.RY)
	}
}

// setHole records the rectangle inside of which nothing is painted.
func (s *shape) setHole(r, rx, ry [4]float32) {
	s.hx0, s.hx1 = r[0]+s.px, r[2]-s.px
	s.hy0, s.hy1 = r[1]+max(ry[0], ry[1])+s.px, r[3]-max(ry[2], ry[3])-s.px
	s.hole = s.hx1 > s.hx0 && s.hy1 > s.hy0
}

func clamp01(v float32) float32 { return max(0, min(1, v)) }

func hypot(x, y float32) float32 { return float32(math.Sqrt(float64(x*x + y*y))) }

func corner(x, y, cx, cy float32) int {
	switch {
	case y < cy && x < cx:
		return 0
	case y < cy:
		return 1
	case x >= cx:
		return 2
	}
	return 3
}

// coverage returns how much of a pixel at (x, y) lies inside a rounded
// rectangle, with px local units per pixel.
func coverage(x, y, x0, y0, x1, y1 float32, rx, ry *[4]float32, px float32) float32 {
	if !(x1 > x0) || !(y1 > y0) {
		return 0
	}
	c := corner(x, y, (x0+x1)/2, (y0+y1)/2)
	a, b := rx[c], ry[c]
	qx, qy := max(x0-x, x-x1), max(y0-y, y-y1)
	ux, uy := qx+a, qy+b
	if a > 0 && b > 0 && ux > 0 && uy > 0 {
		var d float32
		if a == b {
			d = hypot(ux, uy) - a
		} else {
			k := hypot(ux/a, uy/b)
			d = (k - 1) * k / max(1e-6, hypot(ux/(a*a), uy/(b*b)))
		}
		return clamp01(0.5 - d/px)
	}
	cx := clamp01((x-x0)/px+0.5) + clamp01((x1-x)/px+0.5) - 1
	cy := clamp01((y-y0)/px+0.5) + clamp01((y1-y)/px+0.5) - 1
	return max(0, cx) * max(0, cy)
}

func erf(x float32) float32 {
	s := float32(1)
	if x < 0 {
		s, x = -1, -x
	}
	v := 1 + (0.278393+(0.230389+0.078108*(x*x))*x)*x
	v *= v
	return s - s/(v*v)
}

// blurred returns the coverage of a Gaussian-blurred rounded rectangle.
func blurred(x, y, x0, y0, x1, y1 float32, r *[4]float32, sigma, px float32) float32 {
	if sigma < 0.1*px {
		return coverage(x, y, x0, y0, x1, y1, r, r, px)
	}
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	cx, cy := (x0+x1)/2, (y0+y1)/2
	hw, hh := (x1-x0)/2, (y1-y0)/2
	rad := r[corner(x, y, cx, cy)]
	x, y = x-cx, y-cy
	lo, hi := max(-3*sigma, y-hh), min(3*sigma, y+hh)
	if lo >= hi {
		return 0
	}
	step := (hi - lo) / 4
	k := float32(0.70710678) / sigma
	sum := float32(0)
	for i := range 4 {
		t := lo + step*(float32(i)+0.5)
		d := min(hh-rad-float32(math.Abs(float64(y-t))), 0)
		c := hw - rad + float32(math.Sqrt(float64(max(0, rad*rad-d*d))))
		g := float32(math.Exp(float64(-t*t/(2*sigma*sigma)))) / (2.5066283 * sigma)
		sum += (erf((x+c)*k) - erf((x-c)*k)) / 2 * g * step
	}
	return clamp01(sum)
}

func blend(d []byte, r, g, b, a float32) {
	_ = d[3]
	k := 1 - a
	d[0] = byte(min(255, r*255+float32(d[0])*k+0.5))
	d[1] = byte(min(255, g*255+float32(d[1])*k+0.5))
	d[2] = byte(min(255, b*255+float32(d[2])*k+0.5))
	d[3] = byte(min(255, a*255+float32(d[3])*k+0.5))
}

func (p *painter) draw(dst *surface, q *gfx.Quad, s *shape, im *gfx.Image) {
	if s.skip {
		return
	}
	x0, y0, x1, y1 := max(s.x0, dst.x0), max(s.y0, dst.y0), min(s.x1, dst.x1), min(s.y1, dst.y1)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	kind := int(q.Kind)
	switch {
	case kind == gfx.Mask && s.aligned && !s.clip && q.Param == gfx.Solid && p.blit(dst, q, s, x0, y0, x1, y1):
		return
	case kind == gfx.Texture:
		p.texture(dst, q, s, im, x0, y0, x1, y1)
		return
	}
	col := q.Color
	var ramp []byte
	if (kind == gfx.Fill || kind == gfx.Mask) && q.Param != gfx.Solid {
		ramp = p.l.Ramps[int(q.Ramp)]
	}
	for y := y0; y < y1; y++ {
		row := dst.pix[(y-dst.y0)*dst.stride:]
		dy := float32(y) + 0.5
		// [fa, fb) is fully covered (or, with a hole, not covered at all).
		fa, fb := x1, x1
		ly := s.id*dy + s.if_
		if s.aligned && !s.clip {
			switch kind {
			case gfx.Fill:
				if ly >= q.Y+s.px/2 && ly <= q.Y+q.H-s.px/2 {
					l, r := q.X, q.X+q.W
					if s.round && (ly < q.Y+s.maxT || ly > q.Y+q.H-s.maxB) {
						l, r = l+s.maxL, r-s.maxR
					}
					fa = max(x0, ceil(float64((l+s.px/2-s.ie)/s.ia-0.5)))
					fb = min(x1, floor(float64((r-s.px/2-s.ie)/s.ia-0.5))+1)
				}
			case gfx.Border, gfx.Shadow:
				if s.hole && ly > s.hy0 && ly < s.hy1 {
					fa = max(x0, ceil(float64((s.hx0-s.ie)/s.ia-0.5)))
					fb = min(x1, floor(float64((s.hx1-s.ie)/s.ia-0.5))+1)
				}
			}
			if fa >= fb {
				fa, fb = x1, x1
			}
		}
		for x := x0; x < x1; x++ {
			full := false
			if x == fa {
				if kind != gfx.Fill {
					x = fb - 1
					continue
				}
				if ramp == nil {
					span(row[(fa-dst.x0)*4:(fb-dst.x0)*4], col)
					x = fb - 1
					continue
				}
			}
			full = x >= fa && x < fb
			dx := float32(x) + 0.5
			lx, ly := s.ia*dx+s.ic*dy+s.ie, s.ib*dx+s.id*dy+s.if_
			cov := float32(1)
			if !full {
				switch kind {
				case gfx.Fill:
					cov = coverage(lx, ly, q.X, q.Y, q.X+q.W, q.Y+q.H, &q.RX, &q.RY, s.px)
				case gfx.Border:
					cov = coverage(lx, ly, q.X, q.Y, q.X+q.W, q.Y+q.H, &q.RX, &q.RY, s.px)
					if cov > 0 {
						cov *= 1 - coverage(lx, ly, q.Aux[0], q.Aux[1], q.Aux[2], q.Aux[3], &s.inner, &s.innerY, s.px)
					}
					if cov > 0 && q.Side > 0 && side(q, lx, ly) != int(q.Side) {
						continue
					}
				case gfx.Shadow:
					cov = 1 - coverage(lx, ly, q.Aux[0], q.Aux[1], q.Aux[2], q.Aux[3], &q.RY, &q.RY, s.px)
					if cov > 0 {
						cov *= blurred(lx, ly, q.X, q.Y, q.X+q.W, q.Y+q.H, &q.RX, q.Param, s.px)
					}
				case gfx.Inset:
					cov = coverage(lx, ly, q.Aux[0], q.Aux[1], q.Aux[2], q.Aux[3], &q.RY, &q.RY, s.px)
					if cov > 0 {
						cov *= 1 - blurred(lx, ly, q.X, q.Y, q.X+q.W, q.Y+q.H, &q.RX, q.Param, s.px)
					}
				case gfx.Mask:
					cov = p.mask(q, lx, ly)
				}
				if cov > 0 && s.clip {
					cov *= clipCoverage(q, s, dx, dy)
				}
			}
			if cov <= 0.002 {
				continue
			}
			d := row[(x-dst.x0)*4:]
			if ramp != nil {
				i := rampIndex(q, lx, ly) * 4
				k := cov * q.Opacity / 255
				blend(d, float32(ramp[i])*k, float32(ramp[i+1])*k, float32(ramp[i+2])*k, float32(ramp[i+3])*k)
				continue
			}
			blend(d, col[0]*cov, col[1]*cov, col[2]*cov, col[3]*cov)
		}
	}
}

func clipCoverage(q *gfx.Quad, s *shape, dx, dy float32) float32 {
	x, y := q.CA*dx+q.CC*dy+q.CE, q.CB*dx+q.CD*dy+q.CF
	r := [4]float32{q.CR, q.CR, q.CR, q.CR}
	return coverage(x, y, q.ClipRect[0], q.ClipRect[1], q.ClipRect[0]+q.ClipRect[2], q.ClipRect[1]+q.ClipRect[3], &r, &r, s.cpx)
}

// span fills fully covered pixels with one colour.
func span(d []byte, c [4]float32) {
	if len(d) == 0 {
		return
	}
	src := [4]byte{byte(c[0]*255 + 0.5), byte(c[1]*255 + 0.5), byte(c[2]*255 + 0.5), byte(c[3]*255 + 0.5)}
	if src[3] == 255 {
		copy(d, src[:])
		for n := 4; n < len(d); n *= 2 {
			copy(d[n:], d[:n])
		}
		return
	}
	k := 255 - uint32(src[3])
	for i := 0; i+3 < len(d); i += 4 {
		d[i] = uint8(uint32(src[0]) + (uint32(d[i])*k+127)/255)
		d[i+1] = uint8(uint32(src[1]) + (uint32(d[i+1])*k+127)/255)
		d[i+2] = uint8(uint32(src[2]) + (uint32(d[i+2])*k+127)/255)
		d[i+3] = uint8(uint32(src[3]) + (uint32(d[i+3])*k+127)/255)
	}
}

// side returns which border side (1 to 4: top, right, bottom, left) a point
// belongs to.
func side(q *gfx.Quad, x, y float32) int {
	best, at := float32(math.Inf(1)), 0
	for i, v := range [4][2]float32{{y - q.Y, q.Aux[1] - q.Y}, {q.X + q.W - x, q.X + q.W - q.Aux[2]}, {q.Y + q.H - y, q.Y + q.H - q.Aux[3]}, {x - q.X, q.Aux[0] - q.X}} {
		if v[1] > 0 && v[0]/v[1] < best {
			best, at = v[0]/v[1], i+1
		}
	}
	return at
}

func rampIndex(q *gfx.Quad, x, y float32) int {
	var t float32
	switch int(q.Param) {
	case gfx.Linear:
		t = (x-q.Grad[0])*q.Grad[2] + (y-q.Grad[1])*q.Grad[3]
	case gfx.Radial:
		t = hypot((x-q.Grad[0])*q.Grad[2], (y-q.Grad[1])*q.Grad[3])
	default:
		t = float32(math.Atan2(float64(x-q.Grad[0]), float64(q.Grad[1]-y))/(2*math.Pi)) - q.Grad[2]
		t = (t - float32(math.Floor(float64(t)))) * q.Grad[3]
	}
	if q.Repeat > 0 {
		t -= float32(math.Floor(float64(t)))
	}
	return max(0, min(gfx.RampWidth-1, int(t*gfx.RampWidth)))
}

// mask samples the glyph atlas bilinearly.
func (p *painter) mask(q *gfx.Quad, x, y float32) float32 {
	u := q.Aux[0] + (x-q.X)/q.W*(q.Aux[2]-q.Aux[0]) - 0.5
	v := q.Aux[1] + (y-q.Y)/q.H*(q.Aux[3]-q.Aux[1]) - 0.5
	fx, fy := math.Floor(float64(u)), math.Floor(float64(v))
	ix, iy := int(fx), int(fy)
	a, b := u-float32(fx), v-float32(fy)
	at := func(x, y int) float32 {
		if x < int(q.Aux[0]) || y < int(q.Aux[1]) || x >= int(q.Aux[2]) || y >= int(q.Aux[3]) {
			return 0
		}
		return float32(p.atlas.Mask.Pix[y*p.atlas.Mask.Stride+x])
	}
	return ((at(ix, iy)*(1-a)+at(ix+1, iy)*a)*(1-b) + (at(ix, iy+1)*(1-a)+at(ix+1, iy+1)*a)*b) / 255
}

// blit draws an unscaled, pixel-aligned glyph.
func (p *painter) blit(dst *surface, q *gfx.Quad, s *shape, x0, y0, x1, y1 int) bool {
	ox, oy := q.A*q.X+q.E, q.D*q.Y+q.F
	rx, ry := float32(math.Round(float64(ox))), float32(math.Round(float64(oy)))
	w, h := q.Aux[2]-q.Aux[0], q.Aux[3]-q.Aux[1]
	if abs(ox-rx) > 0.01 || abs(oy-ry) > 0.01 || abs(q.W*q.A-w) > 0.01 || abs(q.H*q.D-h) > 0.01 {
		return false
	}
	x1, y1 = min(x1, int(rx+w)), min(y1, int(ry+h))
	m := p.atlas.Mask
	c := [4]uint32{uint32(q.Color[0]*255 + 0.5), uint32(q.Color[1]*255 + 0.5), uint32(q.Color[2]*255 + 0.5), uint32(q.Color[3]*255 + 0.5)}
	for y := y0; y < y1; y++ {
		src := (int(q.Aux[1])+y-int(ry))*m.Stride + int(q.Aux[0]) - int(rx)
		for x := x0; x < x1; x++ {
			a := uint32(m.Pix[src+x])
			if a == 0 {
				continue
			}
			d := dst.pix[(y-dst.y0)*dst.stride+(x-dst.x0)*4:]
			k := 255 - (c[3]*a+127)/255
			d[0] = uint8((c[0]*a + uint32(d[0])*k + 127) / 255)
			d[1] = uint8((c[1]*a + uint32(d[1])*k + 127) / 255)
			d[2] = uint8((c[2]*a + uint32(d[2])*k + 127) / 255)
			d[3] = uint8((c[3]*a + uint32(d[3])*k + 127) / 255)
		}
	}
	return true
}

func abs(v float32) float32 { return float32(math.Abs(float64(v))) }

func (p *painter) texture(dst *surface, q *gfx.Quad, s *shape, im *gfx.Image, x0, y0, x1, y1 int) {
	if im == nil || q.W <= 0 || q.H <= 0 {
		return
	}
	su, sv := (q.Aux[2]-q.Aux[0])/q.W, (q.Aux[3]-q.Aux[1])/q.H // texels per local unit
	level := 0
	if k := float64(max(abs(su), abs(sv)) * s.px); k > 1.5 {
		level = int(math.Round(math.Log2(k)))
	}
	pix, level := im.Mip(level)
	k := 1 / float32(int(1)<<level)
	tw, th := pix.Rect.Dx(), pix.Rect.Dy()
	repeat := q.Repeat > 0
	// Texel bounds that sampling is clamped to.
	loX, loY := int(min(q.Aux[0], q.Aux[2])*k), int(min(q.Aux[1], q.Aux[3])*k)
	hiX, hiY := int(math.Ceil(float64(max(q.Aux[0], q.Aux[2])*k)))-1, int(math.Ceil(float64(max(q.Aux[1], q.Aux[3])*k)))-1
	wrap := func(v, n, lo, hi int) int {
		if repeat {
			if v %= n; v < 0 {
				v += n
			}
			return v
		}
		return max(0, min(n-1, max(lo, min(hi, v))))
	}
	for y := y0; y < y1; y++ {
		row := dst.pix[(y-dst.y0)*dst.stride:]
		dy := float32(y) + 0.5
		for x := x0; x < x1; x++ {
			dx := float32(x) + 0.5
			lx, ly := s.ia*dx+s.ic*dy+s.ie, s.ib*dx+s.id*dy+s.if_
			cov := coverage(lx, ly, q.X, q.Y, q.X+q.W, q.Y+q.H, &q.RX, &q.RY, s.px)
			if cov > 0 && s.clip {
				cov *= clipCoverage(q, s, dx, dy)
			}
			if cov <= 0.002 {
				continue
			}
			u, v := (q.Aux[0]+(lx-q.X)*su)*k-0.5, (q.Aux[1]+(ly-q.Y)*sv)*k-0.5
			fx, fy := math.Floor(float64(u)), math.Floor(float64(v))
			ix, iy := int(fx), int(fy)
			a, b := u-float32(fx), v-float32(fy)
			ax, bx := wrap(ix, tw, loX, hiX)*4, wrap(ix+1, tw, loX, hiX)*4
			r0, r1 := pix.Pix[wrap(iy, th, loY, hiY)*pix.Stride:], pix.Pix[wrap(iy+1, th, loY, hiY)*pix.Stride:]
			var c [4]float32
			g := cov * q.Opacity / 255
			for j := range c {
				t := float32(r0[ax+j])*(1-a) + float32(r0[bx+j])*a
				w := float32(r1[ax+j])*(1-a) + float32(r1[bx+j])*a
				c[j] = (t*(1-b) + w*b) * g
			}
			blend(row[(x-dst.x0)*4:], c[0], c[1], c[2], c[3])
		}
	}
}
