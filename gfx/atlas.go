package gfx

import (
	"image"
	"math"

	"gotogay/text"
)

// AtlasSize is the width and height of the atlas textures.
const AtlasSize = 2048

// Atlas packs glyph bitmaps into two textures: coverage masks and colour
// glyphs. When it fills up it is cleared and the frame must be rebuilt.
type Atlas struct {
	Resets int // number of times that glyphs may have moved
	Mask   *image.Alpha
	Color  *Image

	MaskDirty, ColorDirty image.Rectangle // changed since the last upload
	glyphs                map[atlasKey]Sprite
	mask, color           shelf
	Full                  bool // a glyph did not fit; call Reset and repaint
}

type atlasKey struct {
	font int
	id   uint32
	size float32
	sub  uint8
	blur float32
}

// Sprite locates a glyph bitmap.
type Sprite struct {
	Rect      image.Rectangle // in the atlas; empty for blank glyphs
	Left, Top int
	Color     bool
}

// shelf packs glyphs in rows. Every glyph has an empty border of a pixel, also
// at the edges of the atlas, because its antialiased edge samples there.
type shelf struct{ x, y, h int }

func (s *shelf) alloc(w, h int) (image.Point, bool) {
	if s.x+w+2 > AtlasSize {
		s.x, s.y, s.h = 0, s.y+s.h+1, 0
	}
	if s.y+h+2 > AtlasSize || w+2 > AtlasSize {
		return image.Point{}, false
	}
	p := image.Pt(s.x+1, s.y+1)
	s.x += w + 1
	s.h = max(s.h, h)
	return p, true
}

func NewAtlas() *Atlas {
	a := &Atlas{Mask: image.NewAlpha(image.Rect(0, 0, AtlasSize, AtlasSize)), glyphs: map[atlasKey]Sprite{}}
	a.Color = NewImage(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	a.Color.Atlas = a
	return a
}

// Reset discards all glyphs.
func (a *Atlas) Reset() {
	clear(a.glyphs)
	clear(a.Mask.Pix)
	clear(a.Color.Pix.Pix)
	a.mask, a.color, a.Full = shelf{}, shelf{}, false
	a.Resets++
	a.MaskDirty, a.ColorDirty = a.Mask.Rect, a.Color.Pix.Rect
}

// Glyph returns the sprite of a glyph, rasterising it if necessary. A blur
// (standard deviation in pixels) turns it into a shadow.
func (a *Atlas) Glyph(lib *text.Library, f *text.Font, id uint32, size float64, sub int, blur float64) Sprite {
	k := atlasKey{f.ID, id, float32(size), uint8(sub), float32(blur)}
	if s, ok := a.glyphs[k]; ok {
		return s
	}
	g := lib.Raster(f, id, size, sub)
	if blur > 0 {
		g = blurGlyph(g, blur)
	}
	s := Sprite{Left: g.Left, Top: g.Top}
	switch {
	case g.Mask != nil:
		w, h := g.Mask.Rect.Dx(), g.Mask.Rect.Dy()
		p, ok := a.mask.alloc(w, h)
		if !ok {
			a.Full = true
			return Sprite{}
		}
		s.Rect = image.Rect(p.X, p.Y, p.X+w, p.Y+h)
		for y := range h {
			copy(a.Mask.Pix[(p.Y+y)*a.Mask.Stride+p.X:], g.Mask.Pix[y*g.Mask.Stride:][:w])
		}
		a.MaskDirty = a.MaskDirty.Union(s.Rect)
	case g.Color != nil:
		if a.Color.Pix.Rect.Dx() == 1 { // allocate on first use
			a.Color.Pix = image.NewRGBA(image.Rect(0, 0, AtlasSize, AtlasSize))
			a.ColorDirty = a.Color.Pix.Rect
		}
		w, h := g.Color.Rect.Dx(), g.Color.Rect.Dy()
		p, ok := a.color.alloc(w, h)
		if !ok {
			a.Full = true
			return Sprite{}
		}
		s.Rect, s.Color = image.Rect(p.X, p.Y, p.X+w, p.Y+h), true
		for y := range h {
			copy(a.Color.Pix.Pix[(p.Y+y)*a.Color.Pix.Stride+p.X*4:], g.Color.Pix[y*g.Color.Stride:][:w*4])
		}
		a.ColorDirty = a.ColorDirty.Union(s.Rect)
	}
	a.glyphs[k] = s
	return s
}

func blurGlyph(g *text.Glyphic, sigma float64) *text.Glyphic {
	var w, h int
	var at func(x, y int) float32
	switch {
	case g.Mask != nil:
		w, h = g.Mask.Rect.Dx(), g.Mask.Rect.Dy()
		at = func(x, y int) float32 { return float32(g.Mask.Pix[y*g.Mask.Stride+x]) }
	case g.Color != nil:
		w, h = g.Color.Rect.Dx(), g.Color.Rect.Dy()
		at = func(x, y int) float32 { return float32(g.Color.Pix[y*g.Color.Stride+x*4+3]) }
	default:
		return g
	}
	pad := int(math.Ceil(sigma * 3))
	kernel := make([]float32, 2*pad+1)
	sum := float32(0)
	for i := range kernel {
		d := float64(i - pad)
		kernel[i] = float32(math.Exp(-d * d / (2 * sigma * sigma)))
		sum += kernel[i]
	}
	W, H := w+2*pad, h+2*pad
	tmp := make([]float32, W*h)
	for y := range h {
		for x := range w {
			if v := at(x, y) / sum; v != 0 {
				for i, k := range kernel {
					tmp[y*W+x+i] += v * k
				}
			}
		}
	}
	acc := make([]float32, W*H)
	for y := range h {
		for i, k := range kernel {
			dst := acc[(y+i)*W:][:W]
			for x, v := range tmp[y*W:][:W] {
				dst[x] += v * k / sum
			}
		}
	}
	out := image.NewAlpha(image.Rect(0, 0, W, H))
	for i, v := range acc {
		out.Pix[i] = uint8(min(255, v+0.5))
	}
	return &text.Glyphic{Mask: out, Left: g.Left - pad, Top: g.Top - pad}
}
