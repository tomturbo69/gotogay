package text

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg" // bitmap glyph formats
	_ "image/png"
	"math"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
)

// Glyphic is a rasterised glyph. Exactly one of Mask and Color is set, or
// neither for a blank glyph. Left and Top position it relative to the
// baseline origin in device pixels.
type Glyphic struct {
	Mask      *image.Alpha
	Color     *image.RGBA // premultiplied
	Left, Top int
}

type glyphKey struct {
	font int
	id   uint32
	size float32
	sub  uint8
}

// SubSteps is the number of horizontal subpixel positions.
const SubSteps = 4

// Raster returns a glyph at the given device pixel size, shifted right by
// sub/SubSteps pixels.
func (l *Library) Raster(f *Font, id uint32, size float64, sub int) *Glyphic {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := glyphKey{f.ID, id, float32(size), uint8(sub)}
	if g := l.glyphs[k]; g != nil {
		return g
	}
	if len(l.glyphs) > maxCached {
		clear(l.glyphs)
	}
	g := f.raster(font.GID(id), size, float64(sub)/SubSteps)
	l.glyphs[k] = g
	return g
}

// affine maps (x, y) to (a*x+c*y+e, b*x+d*y+f).
type affine struct{ a, b, c, d, e, f float64 }

func (m affine) mul(n affine) affine { // apply n first
	return affine{m.a*n.a + m.c*n.b, m.b*n.a + m.d*n.b, m.a*n.c + m.c*n.d, m.b*n.c + m.d*n.d,
		m.a*n.e + m.c*n.f + m.e, m.b*n.e + m.d*n.f + m.f}
}
func (m affine) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}
func (m affine) inverse() affine {
	d := m.a*m.d - m.b*m.c
	if d == 0 {
		return affine{}
	}
	return affine{m.d / d, -m.b / d, -m.c / d, m.a / d, (m.c*m.f - m.d*m.e) / d, (m.b*m.e - m.a*m.f) / d}
}

// contrast darkens antialiased edges slightly: linear coverage makes small
// dark text look thin.
var contrast = func() (t [256]uint8) {
	for i := range t {
		t[i] = uint8(255*math.Pow(float64(i)/255, 0.82) + 0.5)
	}
	return
}()

const maxGlyph = 2048

func (f *Font) raster(id font.GID, size, dx float64) *Glyphic {
	k := size / f.upem
	m := affine{k, 0, 0, -k, dx, 0}
	if f.skew {
		m.c = k * 0.21
	}
	switch g := f.face.GlyphData(id).(type) {
	case font.GlyphOutline:
		return f.outline(g, m, size)
	case font.GlyphSVG:
		return f.outline(g.Outline, m, size)
	case font.GlyphColor:
		return f.color(id, g, m, size)
	case font.GlyphBitmap:
		if out := f.bitmap(id, g, k); out != nil {
			return out
		}
		if g.Outline != nil {
			return f.outline(*g.Outline, m, size)
		}
	}
	return &Glyphic{}
}

func bounds(o font.GlyphOutline, m affine) (r image.Rectangle, ok bool) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, s := range o.Segments {
		for _, p := range s.ArgsSlice() {
			x, y := m.apply(float64(p.X), float64(p.Y))
			x0, y0, x1, y1 = math.Min(x0, x), math.Min(y0, y), math.Max(x1, x), math.Max(y1, y)
		}
	}
	if !(x1 >= x0) || x1-x0 > maxGlyph || y1-y0 > maxGlyph {
		return r, false
	}
	return image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1)), int(math.Ceil(y1))), true
}

// trace adds an outline to z with its origin at r.Min.
func trace(z *vector.Rasterizer, o font.GlyphOutline, m affine, r image.Rectangle) {
	at := func(p ot.SegmentPoint) (float32, float32) {
		x, y := m.apply(float64(p.X), float64(p.Y))
		return float32(x - float64(r.Min.X)), float32(y - float64(r.Min.Y))
	}
	open := false
	for _, s := range o.Segments {
		x, y := at(s.Args[0])
		switch s.Op {
		case ot.SegmentOpMoveTo:
			if open {
				z.ClosePath()
			}
			z.MoveTo(x, y)
			open = true
		case ot.SegmentOpLineTo:
			z.LineTo(x, y)
		case ot.SegmentOpQuadTo:
			x1, y1 := at(s.Args[1])
			z.QuadTo(x, y, x1, y1)
		case ot.SegmentOpCubeTo:
			x1, y1 := at(s.Args[1])
			x2, y2 := at(s.Args[2])
			z.CubeTo(x, y, x1, y1, x2, y2)
		}
	}
	if open {
		z.ClosePath()
	}
}

func (f *Font) outline(o font.GlyphOutline, m affine, size float64) *Glyphic {
	r, ok := bounds(o, m)
	if !ok || r.Empty() {
		return &Glyphic{}
	}
	extra := 0.0
	if f.bold {
		extra = math.Max(0.6, size/24)
		r.Max.X += int(math.Ceil(extra))
	}
	mask := image.NewAlpha(image.Rect(0, 0, r.Dx(), r.Dy()))
	z := vector.NewRasterizer(r.Dx(), r.Dy())
	trace(z, o, m, r)
	z.DrawOp = draw.Src
	z.Draw(mask, mask.Rect, image.Opaque, image.Point{})
	for off := 0.5; off <= extra; off += 0.5 { // smear sideways
		tmp := image.NewAlpha(mask.Rect)
		z.Reset(r.Dx(), r.Dy())
		m2 := m
		m2.e += off
		trace(z, o, m2, r)
		z.DrawOp = draw.Src
		z.Draw(tmp, tmp.Rect, image.Opaque, image.Point{})
		for i, v := range tmp.Pix {
			mask.Pix[i] = max(mask.Pix[i], v)
		}
	}
	for i, v := range mask.Pix {
		mask.Pix[i] = contrast[v]
	}
	return &Glyphic{Mask: mask, Left: r.Min.X, Top: r.Min.Y}
}

func (f *Font) bitmap(id font.GID, g font.GlyphBitmap, k float64) *Glyphic {
	if g.Format != font.PNG && g.Format != font.JPG {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(g.Data))
	ext, ok := f.face.GlyphExtents(id)
	if err != nil || !ok {
		return nil
	}
	r := image.Rect(int(math.Round(float64(ext.XBearing)*k)), int(math.Round(-float64(ext.YBearing)*k)),
		int(math.Round(float64(ext.XBearing+ext.Width)*k)), int(math.Round(-float64(ext.YBearing+ext.Height)*k)))
	if r.Empty() || r.Dx() > maxGlyph || r.Dy() > maxGlyph {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	xdraw.CatmullRom.Scale(dst, dst.Rect, src, src.Bounds(), draw.Src, nil)
	return &Glyphic{Color: dst, Left: r.Min.X, Top: r.Min.Y}
}

// ---- COLR glyphs

type colorPainter struct {
	f     *Font
	dst   *image.RGBA
	r     image.Rectangle
	depth int
}

func (f *Font) color(id font.GID, g font.GlyphColor, m affine, size float64) *Glyphic {
	pad := int(size/4) + 1
	r := image.Rect(-pad, -int(size*1.2)-pad, int(size*1.6)+pad, int(size/2)+pad)
	if r.Dx() > maxGlyph {
		return &Glyphic{}
	}
	p := &colorPainter{f: f, dst: image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy())), r: r}
	p.paint(g.Paint, m)
	return &Glyphic{Color: p.dst, Left: r.Min.X, Top: r.Min.Y}
}

type shader func(x, y float64) color.NRGBA

func (p *colorPainter) palette(i uint16, alpha float64) color.NRGBA {
	if i == 0xffff || len(p.f.face.CPAL) == 0 || int(i) >= len(p.f.face.CPAL[0]) {
		return color.NRGBA{A: uint8(255 * alpha)}
	}
	c := p.f.face.CPAL[0][i]
	return color.NRGBA{c.Red, c.Green, c.Blue, uint8(float64(c.Alpha)*alpha + 0.5)}
}

func fx(v tables.Fixed214) float64 { return float64(v) / (1 << 14) }

// child unwraps transforming paints.
func child(t tables.PaintTable) (tables.PaintTable, affine, bool) {
	around := func(m affine, x, y int16) affine {
		c := affine{1, 0, 0, 1, float64(x), float64(y)}
		return c.mul(m).mul(affine{1, 0, 0, 1, -float64(x), -float64(y)})
	}
	rot := func(a tables.Fixed214) affine {
		s, c := math.Sincos(fx(a) * math.Pi)
		return affine{c, s, -s, c, 0, 0}
	}
	switch t := t.(type) {
	case tables.PaintTransform:
		a := t.Transform
		return t.Paint, affine{float64(a.Xx), float64(a.Yx), float64(a.Xy), float64(a.Yy), float64(a.Dx), float64(a.Dy)}, true
	case tables.PaintTranslate:
		return t.Paint, affine{1, 0, 0, 1, float64(t.Dx), float64(t.Dy)}, true
	case tables.PaintScale:
		return t.Paint, affine{fx(t.ScaleX), 0, 0, fx(t.ScaleY), 0, 0}, true
	case tables.PaintScaleAroundCenter:
		return t.Paint, around(affine{fx(t.ScaleX), 0, 0, fx(t.ScaleY), 0, 0}, t.CenterX, t.CenterY), true
	case tables.PaintScaleUniform:
		return t.Paint, affine{fx(t.Scale), 0, 0, fx(t.Scale), 0, 0}, true
	case tables.PaintScaleUniformAroundCenter:
		return t.Paint, around(affine{fx(t.Scale), 0, 0, fx(t.Scale), 0, 0}, t.CenterX, t.CenterY), true
	case tables.PaintRotate:
		return t.Paint, rot(t.Angle), true
	case tables.PaintRotateAroundCenter:
		return t.Paint, around(rot(t.Angle), t.CenterX, t.CenterY), true
	case tables.PaintSkew:
		return t.Paint, affine{1, math.Tan(fx(t.YSkewAngle) * math.Pi), -math.Tan(fx(t.XSkewAngle) * math.Pi), 1, 0, 0}, true
	}
	return nil, affine{}, false
}

func (p *colorPainter) paint(t tables.PaintTable, m affine) {
	if p.depth++; p.depth > 32 {
		return
	}
	defer func() { p.depth-- }()
	if c, n, ok := child(t); ok {
		p.paint(c, m.mul(n))
		return
	}
	switch t := t.(type) {
	case tables.PaintColrLayersResolved:
		for _, l := range t {
			c := p.palette(l.PaletteIndex, 1)
			p.fill(font.GID(l.GlyphID), m, func(x, y float64) color.NRGBA { return c })
		}
	case tables.PaintColrLayers:
		l, err := p.f.face.COLR.LayerList.Resolve(t)
		if err == nil {
			for _, q := range l {
				p.paint(q, m)
			}
		}
	case tables.PaintColrGlyph:
		if q, ok := p.f.face.COLR.Search(t.GlyphID); ok {
			p.paint(q, m)
		}
	case tables.PaintGlyph:
		if s := p.shader(t.Paint, m); s != nil {
			p.fill(font.GID(t.GlyphID), m, s)
		} else {
			p.paint(t.Paint, m)
		}
	case tables.PaintComposite:
		p.paint(t.BackdropPaint, m)
		p.paint(t.SourcePaint, m)
	}
}

func (p *colorPainter) shader(t tables.PaintTable, m affine) shader {
	for {
		c, n, ok := child(t)
		if !ok {
			break
		}
		t, m = c, m.mul(n)
	}
	inv := m.inverse()
	switch t := t.(type) {
	case tables.PaintSolid:
		c := p.palette(t.PaletteIndex, fx(t.Alpha))
		return func(x, y float64) color.NRGBA { return c }
	case tables.PaintLinearGradient:
		x0, y0 := float64(t.X0), float64(t.Y0)
		dx, dy := float64(t.X1)-x0, float64(t.Y1)-y0
		// Remove the component along p0-p2, the direction of constant colour.
		px, py := float64(t.X2)-x0, float64(t.Y2)-y0
		if l := px*px + py*py; l > 0 {
			nx, ny := py, -px
			k := (dx*nx + dy*ny) / l
			dx, dy = nx*k, ny*k
		}
		l := dx*dx + dy*dy
		line := p.line(t.ColorLine)
		return func(x, y float64) color.NRGBA {
			x, y = inv.apply(x, y)
			return line(((x-x0)*dx + (y-y0)*dy) / l)
		}
	case tables.PaintRadialGradient:
		x0, y0, r0 := float64(t.X0), float64(t.Y0), float64(t.Radius0)
		dx, dy, dr := float64(t.X1)-x0, float64(t.Y1)-y0, float64(t.Radius1)-r0
		a := dx*dx + dy*dy - dr*dr
		line := p.line(t.ColorLine)
		return func(x, y float64) color.NRGBA {
			x, y = inv.apply(x, y)
			x, y = x-x0, y-y0
			b, c := x*dx+y*dy+r0*dr, x*x+y*y-r0*r0
			if math.Abs(a) < 1e-9 {
				return line(c / (2 * b))
			}
			d := b*b - a*c
			if d < 0 {
				return color.NRGBA{}
			}
			s := math.Sqrt(d)
			u := math.Max((b+s)/a, (b-s)/a)
			if r0+u*dr < 0 {
				u = math.Min((b+s)/a, (b-s)/a)
			}
			return line(u)
		}
	case tables.PaintSweepGradient:
		s, e := fx(t.StartAngle)+1, fx(t.EndAngle)+1
		line := p.line(t.ColorLine)
		return func(x, y float64) color.NRGBA {
			x, y = inv.apply(x, y)
			a := math.Atan2(y-float64(t.CenterY), x-float64(t.CenterX)) / math.Pi
			if a < 0 {
				a += 2
			}
			return line((a - s) / (e - s))
		}
	}
	return nil
}

func (p *colorPainter) line(l tables.ColorLine) func(float64) color.NRGBA {
	type stop struct {
		at float64
		c  color.NRGBA
	}
	var st []stop
	for _, s := range l.ColorStops {
		st = append(st, stop{fx(s.StopOffset), p.palette(s.PaletteIndex, fx(s.Alpha))})
	}
	return func(t float64) color.NRGBA {
		if len(st) == 0 || t != t {
			return color.NRGBA{}
		}
		first, last := st[0].at, st[len(st)-1].at
		if w := last - first; w > 0 && l.Extend != tables.ExtendPad {
			u := (t - first) / w
			if l.Extend == tables.ExtendRepeat {
				u -= math.Floor(u)
			} else if u = math.Mod(math.Abs(u), 2); u > 1 {
				u = 2 - u
			}
			t = first + u*w
		}
		if t <= first {
			return st[0].c
		}
		for i := 1; i < len(st); i++ {
			if t < st[i].at {
				a, b := st[i-1], st[i]
				u := (t - a.at) / (b.at - a.at)
				mix := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*u + 0.5) }
				return color.NRGBA{mix(a.c.R, b.c.R), mix(a.c.G, b.c.G), mix(a.c.B, b.c.B), mix(a.c.A, b.c.A)}
			}
		}
		return st[len(st)-1].c
	}
}

func (p *colorPainter) fill(id font.GID, m affine, s shader) {
	o, ok := p.f.face.GlyphDataOutline(id)
	if !ok {
		return
	}
	r, ok := bounds(o, m)
	r = r.Intersect(p.r)
	if !ok || r.Empty() {
		return
	}
	mask := image.NewAlpha(image.Rect(0, 0, p.r.Dx(), p.r.Dy()))
	z := vector.NewRasterizer(p.r.Dx(), p.r.Dy())
	trace(z, o, m, p.r)
	z.DrawOp = draw.Src
	z.Draw(mask, mask.Rect, image.Opaque, image.Point{})
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			a := uint32(mask.AlphaAt(x-p.r.Min.X, y-p.r.Min.Y).A)
			if a == 0 {
				continue
			}
			c := s(float64(x)+0.5, float64(y)+0.5)
			a = a * uint32(c.A) / 255
			i := p.dst.PixOffset(x-p.r.Min.X, y-p.r.Min.Y)
			d := p.dst.Pix[i : i+4]
			for j, v := range [4]uint8{c.R, c.G, c.B, 255} {
				d[j] = uint8((uint32(v)*a + uint32(d[j])*(255-a) + 127) / 255)
			}
		}
	}
}
