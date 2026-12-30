// Package gfx defines the drawing primitives shared by all rendering
// backends. A frame is a List: a stream of Quads, each of which describes a
// shape analytically, plus layers for group opacity. Backends evaluate the
// same formulas, on the GPU in gfx/gl and on the CPU in gfx/soft.
package gfx

import (
	"image"
	"math"
	"sync"
	"sync/atomic"
)

// Matrix maps (x, y) to (a*x+c*y+e, b*x+d*y+f).
type Matrix [6]float64

var Identity = Matrix{1, 0, 0, 1, 0, 0}

// Mul returns the transform that applies n first, then m.
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1], m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4], m[1]*n[4] + m[3]*n[5] + m[5]}
}

func (m Matrix) Translate(x, y float64) Matrix { return m.Mul(Matrix{1, 0, 0, 1, x, y}) }

func (m Matrix) Apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// Invert returns the inverse; ok is false for singular matrices.
func (m Matrix) Invert() (Matrix, bool) {
	d := m[0]*m[3] - m[1]*m[2]
	if math.Abs(d) < 1e-12 || d != d {
		return Matrix{}, false
	}
	return Matrix{m[3] / d, -m[1] / d, -m[2] / d, m[0] / d, (m[2]*m[5] - m[3]*m[4]) / d, (m[1]*m[4] - m[0]*m[5]) / d}, true
}

// Aligned reports whether the transform is a translation with positive scale.
func (m Matrix) Aligned() bool { return m[1] == 0 && m[2] == 0 && m[0] > 0 && m[3] > 0 }

// Scale returns the mean scale factor.
func (m Matrix) Scale() float64 { return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2])) }

type Rect struct{ X, Y, W, H float64 }

func (r Rect) Empty() bool { return !(r.W > 0 && r.H > 0) }

func (r Rect) Intersect(o Rect) Rect {
	x, y := math.Max(r.X, o.X), math.Max(r.Y, o.Y)
	w, h := math.Min(r.X+r.W, o.X+o.W)-x, math.Min(r.Y+r.H, o.Y+o.H)-y
	return Rect{x, y, math.Max(0, w), math.Max(0, h)}
}

func (r Rect) Contains(x, y float64) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// Bounds returns the axis-aligned bounds of the transformed rectangle.
func (m Matrix) Bounds(r Rect) Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i := range 4 {
		x, y := m.Apply(r.X+r.W*float64(i&1), r.Y+r.H*float64(i>>1))
		x0, y0, x1, y1 = math.Min(x0, x), math.Min(y0, y), math.Max(x1, x), math.Max(y1, y)
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Quad kinds.
const (
	Fill    = iota // rounded rectangle; Param selects the paint
	Border         // area between the shape and Aux, the inner edge
	Shadow         // blurred shape, except inside Aux
	Inset          // inside of Aux, except the blurred shape
	Mask           // glyph from the mask atlas; Aux is the texel rectangle; Param selects the paint
	Texture        // image; Aux is the texel rectangle
)

// Paints for Fill and Mask.
const (
	Solid = iota
	Linear
	Radial
	Conic
)

// Quad is one shape. It consists of float32 only so that it can be uploaded
// as thirteen vec4 instance attributes.
type Quad struct {
	A, B, C, D         float32
	E, F, Kind, Param  float32    // Param: paint, or blur sigma
	X, Y, W, H         float32    // shape in local coordinates
	RX                 [4]float32 // corner radii: tl, tr, br, bl
	RY                 [4]float32 // vertical radii; for shadows the radii of Aux
	Aux                [4]float32 // x0, y0, x1, y1
	Color              [4]float32 // premultiplied
	Grad               [4]float32
	Ramp, Repeat       float32 // ramp row; repetition flag
	Opacity            float32
	Side               float32 // border side + 1, or 0 for all
	ClipRect           [4]float32
	CA, CB, CC, CD     float32    // device to clip space
	CE, CF, CR, ClipOn float32    // CR: corner radius
	Scissor            [4]float32 // device rectangle x0, y0, x1, y1
}

// QuadFloats is the number of float32 values in a Quad.
const QuadFloats = 52

// Clip restricts drawing to a device rectangle and optionally to a rounded or
// transformed rectangle.
type Clip struct {
	Scissor Rect
	Shape   bool // M, R and Radius apply
	M       Matrix
	R       Rect // in the space of M
	Radius  float64
}

// Clip returns c further restricted to r, a rectangle in the space of m. Of
// several nested rounded or rotated clips only the innermost keeps its exact
// shape; the others contribute their bounds.
func (c Clip) Clip(m Matrix, r Rect, radius float64) Clip {
	b := m.Bounds(r)
	if m.Aligned() {
		x, y := math.Round(b.X), math.Round(b.Y)
		b = Rect{x, y, math.Round(b.X+b.W) - x, math.Round(b.Y+b.H) - y}
	}
	c.Scissor = c.Scissor.Intersect(b)
	if radius > 0 || !m.Aligned() {
		c.Shape, c.M, c.R, c.Radius = true, m, r, radius
	}
	return c
}

// Contains reports whether a device point is visible.
func (c *Clip) Contains(x, y float64) bool {
	if !c.Scissor.Contains(x, y) {
		return false
	}
	if !c.Shape {
		return true
	}
	inv, ok := c.M.Invert()
	if !ok {
		return false
	}
	x, y = inv.Apply(x, y)
	if !c.R.Contains(x, y) {
		return false
	}
	dx := math.Max(c.R.X+c.Radius-x, x-(c.R.X+c.R.W-c.Radius))
	dy := math.Max(c.R.Y+c.Radius-y, y-(c.R.Y+c.R.H-c.Radius))
	return dx <= 0 || dy <= 0 || dx*dx+dy*dy <= c.Radius*c.Radius
}

// Cmd is a step of a List.
type Cmd struct {
	Op      Op
	Start   int // DrawQuads: range of Quads
	End     int
	Image   *Image  // texture used by Texture quads in the range
	Opacity float64 // PopLayer
	Bounds  Rect    // PushLayer: device bounds
}

type Op uint8

const (
	DrawQuads Op = iota
	PushLayer
	PopLayer
)

// RampWidth is the number of colours in a gradient ramp.
const RampWidth = 512

// List is a frame in device pixels.
type List struct {
	Quads []Quad
	Cmds  []Cmd
	Ramps [][]byte // premultiplied RGBA, RampWidth entries each
	ramps map[string]int
	Clear [4]float32
}

// Reset empties the list, keeping its memory.
func (l *List) Reset() {
	clear(l.Cmds)
	l.Quads, l.Cmds, l.Ramps = l.Quads[:0], l.Cmds[:0], l.Ramps[:0]
	clear(l.ramps)
}

// Add appends a quad drawn through m and clipped by c.
func (l *List) Add(q Quad, m Matrix, c *Clip, im *Image) {
	q.A, q.B, q.C, q.D, q.E, q.F = float32(m[0]), float32(m[1]), float32(m[2]), float32(m[3]), float32(m[4]), float32(m[5])
	if c.Scissor.Empty() {
		return
	}
	q.Scissor = [4]float32{float32(c.Scissor.X), float32(c.Scissor.Y), float32(c.Scissor.X + c.Scissor.W), float32(c.Scissor.Y + c.Scissor.H)}
	if c.Shape {
		inv, ok := c.M.Invert()
		if !ok {
			return
		}
		q.CA, q.CB, q.CC, q.CD, q.CE, q.CF = float32(inv[0]), float32(inv[1]), float32(inv[2]), float32(inv[3]), float32(inv[4]), float32(inv[5])
		q.ClipRect = [4]float32{float32(c.R.X), float32(c.R.Y), float32(c.R.W), float32(c.R.H)}
		q.CR, q.ClipOn = float32(c.Radius), 1
	}
	l.Quads = append(l.Quads, q)
	n := len(l.Cmds)
	if n > 0 && l.Cmds[n-1].Op == DrawQuads && (im == nil || l.Cmds[n-1].Image == nil || l.Cmds[n-1].Image == im) {
		l.Cmds[n-1].End++
		if im != nil {
			l.Cmds[n-1].Image = im
		}
		return
	}
	l.Cmds = append(l.Cmds, Cmd{Op: DrawQuads, Start: len(l.Quads) - 1, End: len(l.Quads), Image: im})
}

// Push starts a layer that is composited with an opacity by Pop.
func (l *List) Push(bounds Rect) { l.Cmds = append(l.Cmds, Cmd{Op: PushLayer, Bounds: bounds}) }
func (l *List) Pop(opacity float64) {
	l.Cmds = append(l.Cmds, Cmd{Op: PopLayer, Opacity: opacity})
}

// RampStop is a colour at a position from 0 to 1.
type RampStop struct {
	At    float64
	Color [4]float32 // premultiplied
}

// AddRamp returns the row of a gradient ramp, creating it if necessary.
func (l *List) AddRamp(stops []RampStop) int {
	row := make([]byte, 0, RampWidth*4)
	i := 0
	for x := range RampWidth {
		t := (float64(x) + 0.5) / RampWidth
		for i < len(stops) && stops[i].At <= t {
			i++
		}
		var c [4]float32
		switch {
		case i == 0:
			c = stops[0].Color
		case i == len(stops):
			c = stops[i-1].Color
		default:
			a, b := stops[i-1], stops[i]
			k := float32((t - a.At) / (b.At - a.At))
			for j := range c {
				c[j] = a.Color[j] + (b.Color[j]-a.Color[j])*k
			}
		}
		for _, v := range c {
			row = append(row, byte(v*255+0.5))
		}
	}
	key := string(row)
	if r, ok := l.ramps[key]; ok {
		return r
	}
	if l.ramps == nil {
		l.ramps = map[string]int{}
	}
	l.ramps[key] = len(l.Ramps)
	l.Ramps = append(l.Ramps, row)
	return len(l.Ramps) - 1
}

// Image is an immutable picture; Pix is premultiplied.
type Image struct {
	ID   uint64
	Pix  *image.RGBA
	once sync.Once
	mips []*image.RGBA
	// Atlas images change and are uploaded incrementally.
	Atlas *Atlas
}

var imageID atomic.Uint64

func NewImage(p *image.RGBA) *Image { return &Image{ID: imageID.Add(1), Pix: p} }

// Mip returns the image reduced by 2^level, or the smallest available.
func (im *Image) Mip(level int) (*image.RGBA, int) {
	if level <= 0 || im.Atlas != nil {
		return im.Pix, 0
	}
	im.once.Do(func() {
		im.mips = []*image.RGBA{im.Pix}
		for p := im.Pix; p.Rect.Dx() > 1 && p.Rect.Dy() > 1 && len(im.mips) < 12; {
			p = halve(p)
			im.mips = append(im.mips, p)
		}
	})
	level = min(level, len(im.mips)-1)
	return im.mips[level], level
}

func halve(p *image.RGBA) *image.RGBA {
	w, h := p.Rect.Dx()/2, p.Rect.Dy()/2
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		a, b := p.Pix[2*y*p.Stride:], p.Pix[(2*y+1)*p.Stride:]
		d := out.Pix[y*out.Stride:]
		for i := range w * 4 {
			j := i/4*8 + i%4
			d[i] = byte((int(a[j]) + int(a[j+4]) + int(b[j]) + int(b[j+4]) + 2) / 4)
		}
	}
	return out
}

// Renderer draws frames.
type Renderer interface {
	// Render draws l into a surface of w by h pixels.
	Render(l *List, a *Atlas, w, h int) error
	Name() string
	Close()
}
