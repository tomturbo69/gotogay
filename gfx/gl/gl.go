// Package gl renders display lists with OpenGL 3.3. The context is created by
// the platform layer; this package only needs a way to look up functions.
package gl

import (
	"fmt"
	"math/bits"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"

	"gotogay/gfx"
)

// Functions taking float arguments are avoided so that all calls can be made
// with integer registers only.
type funcs struct {
	ActiveTexture, AttachShader, BindBuffer, BindFramebuffer, BindTexture, BindVertexArray, BlendFunc, BufferData, BufferSubData,
	CheckFramebufferStatus, ClearBufferfv, CompileShader, CreateProgram, CreateShader, DeleteBuffers, DeleteFramebuffers,
	DeleteProgram, DeleteShader, DeleteTextures, DeleteVertexArrays, Disable, DrawArraysInstanced, Enable,
	EnableVertexAttribArray, FramebufferTexture2D, GenBuffers, GenFramebuffers, GenTextures, GenVertexArrays, GenerateMipmap,
	GetError, GetIntegerv, GetProgramInfoLog, GetProgramiv, GetShaderInfoLog, GetShaderiv, GetString, GetUniformLocation,
	LinkProgram, PixelStorei, ReadPixels, Scissor, ShaderSource, TexImage2D, TexParameteri, TexSubImage2D, Uniform1i,
	Uniform2fv, UseProgram, VertexAttribDivisor, VertexAttribPointer, Viewport uintptr
}

const (
	glTriangleStrip      = 0x0005
	glOne                = 1
	glOneMinusSrcAlpha   = 0x0303
	glBlend              = 0x0BE2
	glScissorTest        = 0x0C11
	glDepthTest          = 0x0B71
	glCullFace           = 0x0B44
	glDither             = 0x0BD0
	glUnpackRowLength    = 0x0CF2
	glUnpackAlignment    = 0x0CF5
	glPackAlignment      = 0x0D05
	glMaxTextureSize     = 0x0D33
	glTexture2D          = 0x0DE1
	glUnsignedByte       = 0x1401
	glFloat              = 0x1406
	glColor              = 0x1800
	glRed                = 0x1903
	glRGBA               = 0x1908
	glRenderer           = 0x1F01
	glVersion            = 0x1F02
	glNearest            = 0x2600
	glLinear             = 0x2601
	glLinearMipmapLinear = 0x2703
	glMagFilter          = 0x2800
	glMinFilter          = 0x2801
	glWrapS              = 0x2802
	glWrapT              = 0x2803
	glRepeat             = 0x2901
	glRGBA8              = 0x8058
	glClampToEdge        = 0x812F
	glR8                 = 0x8229
	glTexture0           = 0x84C0
	glArrayBuffer        = 0x8892
	glStreamDraw         = 0x88E0
	glFragmentShader     = 0x8B30
	glVertexShader       = 0x8B31
	glCompileStatus      = 0x8B81
	glLinkStatus         = 0x8B82
	glFramebufferDone    = 0x8CD5
	glColorAttachment0   = 0x8CE0
	glFramebuffer        = 0x8D40
	glOutOfMemory        = 0x0505
	glContextLost        = 0x0507
)

// Renderer draws into the current framebuffer of an OpenGL context. All
// methods must be called on the thread the context is current on.
type Renderer struct {
	f       funcs
	Swap    func() error // shows the frame; may be nil
	name    string
	program uint32
	vao     uint32
	vbo     uint32
	vboSize int
	size    int32 // uniform locations
	imgSize int32

	mask, color, ramps uint32 // textures
	colorSize          int
	rampRows           int
	maxTexture         int32
	images             map[uint64]*texture
	layers             []layer
	layerW, layerH     int
	frame              int
	quads              []gfx.Quad
}

type texture struct {
	id   uint32
	used int
}

type layer struct{ fbo, tex uint32 }

//go:uintptrescapes
func call(fn uintptr, args ...uintptr) uintptr {
	r, _, _ := purego.SyscallN(fn, args...)
	return r
}

// New sets up rendering in the current context.
func New(proc func(name string) uintptr) (*Renderer, error) {
	r := &Renderer{images: map[uint64]*texture{}}
	if err := load(&r.f, proc); err != nil {
		return nil, err
	}
	f := &r.f
	r.name = "OpenGL " + str(call(f.GetString, glVersion)) + ", " + str(call(f.GetString, glRenderer))
	call(f.GetIntegerv, glMaxTextureSize, uintptr(unsafe.Pointer(&r.maxTexture)))
	if r.maxTexture < gfx.AtlasSize {
		return nil, fmt.Errorf("textures are limited to %d pixels", r.maxTexture)
	}
	vs, err := r.shader(glVertexShader, vertexSrc)
	if err != nil {
		return nil, err
	}
	fs, err := r.shader(glFragmentShader, fragmentSrc)
	if err != nil {
		return nil, err
	}
	r.program = uint32(call(f.CreateProgram))
	call(f.AttachShader, uintptr(r.program), uintptr(vs))
	call(f.AttachShader, uintptr(r.program), uintptr(fs))
	call(f.LinkProgram, uintptr(r.program))
	call(f.DeleteShader, uintptr(vs))
	call(f.DeleteShader, uintptr(fs))
	var ok int32
	call(f.GetProgramiv, uintptr(r.program), glLinkStatus, uintptr(unsafe.Pointer(&ok)))
	if ok == 0 {
		return nil, fmt.Errorf("linking shaders: %s", r.log(f.GetProgramInfoLog, r.program))
	}
	call(f.UseProgram, uintptr(r.program))
	loc := func(name string) int32 {
		b := append([]byte(name), 0)
		return int32(call(f.GetUniformLocation, uintptr(r.program), uintptr(unsafe.Pointer(&b[0]))))
	}
	r.size, r.imgSize = loc("uSize"), loc("uImageSize")
	for i, n := range []string{"uMask", "uImage", "uRamps"} {
		call(f.Uniform1i, uintptr(loc(n)), uintptr(i))
	}
	call(f.GenVertexArrays, 1, uintptr(unsafe.Pointer(&r.vao)))
	call(f.BindVertexArray, uintptr(r.vao))
	call(f.GenBuffers, 1, uintptr(unsafe.Pointer(&r.vbo)))
	for i := range uintptr(gfx.QuadFloats / 4) {
		call(f.EnableVertexAttribArray, i)
		call(f.VertexAttribDivisor, i, 1)
	}
	call(f.PixelStorei, glUnpackAlignment, 1)
	call(f.PixelStorei, glPackAlignment, 1)
	r.mask = r.texture(glLinear, glLinear, glClampToEdge)
	call(f.TexImage2D, glTexture2D, 0, glR8, gfx.AtlasSize, gfx.AtlasSize, 0, glRed, glUnsignedByte, 0)
	r.color = r.texture(glLinear, glLinear, glRepeat)
	r.ramps = r.texture(glNearest, glNearest, glClampToEdge)
	if e := call(f.GetError); e != 0 {
		return nil, fmt.Errorf("OpenGL error %#x during setup", e)
	}
	return r, nil
}

func (r *Renderer) Name() string { return r.name }

func (r *Renderer) texture(min, mag, wrap uintptr) uint32 {
	var id uint32
	call(r.f.GenTextures, 1, uintptr(unsafe.Pointer(&id)))
	call(r.f.BindTexture, glTexture2D, uintptr(id))
	call(r.f.TexParameteri, glTexture2D, glMinFilter, min)
	call(r.f.TexParameteri, glTexture2D, glMagFilter, mag)
	call(r.f.TexParameteri, glTexture2D, glWrapS, wrap)
	call(r.f.TexParameteri, glTexture2D, glWrapT, wrap)
	return id
}

func (r *Renderer) shader(kind uintptr, src string) (uint32, error) {
	s := uint32(call(r.f.CreateShader, kind))
	b := append([]byte(src), 0)
	n := int32(len(src))
	// The array of string pointers lives in Go memory; keep what it points to
	// on the heap and alive during the call.
	p := new(*byte)
	*p = &b[0]
	call(r.f.ShaderSource, uintptr(s), 1, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&n)))
	call(r.f.CompileShader, uintptr(s))
	var ok int32
	call(r.f.GetShaderiv, uintptr(s), glCompileStatus, uintptr(unsafe.Pointer(&ok)))
	if ok == 0 {
		return 0, fmt.Errorf("compiling shader: %s", r.log(r.f.GetShaderInfoLog, s))
	}
	return s, nil
}

func (r *Renderer) log(fn uintptr, id uint32) string {
	buf := make([]byte, 4096)
	var n int32
	call(fn, uintptr(id), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0])))
	return strings.TrimSpace(string(buf[:max(0, min(int(n), len(buf)))]))
}

func (r *Renderer) bind(unit, tex uint32) {
	call(r.f.ActiveTexture, glTexture0+uintptr(unit))
	call(r.f.BindTexture, glTexture2D, uintptr(tex))
}

// upload sends the changed parts of the atlas.
func (r *Renderer) upload(l *gfx.List, a *gfx.Atlas) {
	f := &r.f
	if d := a.MaskDirty; !d.Empty() {
		r.bind(0, r.mask)
		call(f.PixelStorei, glUnpackRowLength, uintptr(a.Mask.Stride))
		call(f.TexSubImage2D, glTexture2D, 0, uintptr(d.Min.X), uintptr(d.Min.Y), uintptr(d.Dx()), uintptr(d.Dy()), glRed, glUnsignedByte,
			uintptr(unsafe.Pointer(&a.Mask.Pix[d.Min.Y*a.Mask.Stride+d.Min.X])))
		a.MaskDirty.Max = a.MaskDirty.Min
	}
	if d := a.ColorDirty; !d.Empty() {
		p := a.Color.Pix
		r.bind(1, r.color)
		if r.colorSize != p.Rect.Dx() {
			r.colorSize = p.Rect.Dx()
			call(f.TexImage2D, glTexture2D, 0, glRGBA8, uintptr(r.colorSize), uintptr(r.colorSize), 0, glRGBA, glUnsignedByte, 0)
			d = p.Rect
		}
		call(f.PixelStorei, glUnpackRowLength, uintptr(p.Stride/4))
		call(f.TexSubImage2D, glTexture2D, 0, uintptr(d.Min.X), uintptr(d.Min.Y), uintptr(d.Dx()), uintptr(d.Dy()), glRGBA, glUnsignedByte,
			uintptr(unsafe.Pointer(&p.Pix[d.Min.Y*p.Stride+d.Min.X*4])))
		a.ColorDirty.Max = a.ColorDirty.Min
	}
	call(f.PixelStorei, glUnpackRowLength, 0)
	if n := len(l.Ramps); n > 0 {
		r.bind(2, r.ramps)
		if n > r.rampRows {
			r.rampRows = min(int(r.maxTexture), 1<<bits.Len(uint(n+15)))
			call(f.TexImage2D, glTexture2D, 0, glRGBA8, gfx.RampWidth, uintptr(r.rampRows), 0, glRGBA, glUnsignedByte, 0)
		}
		buf := make([]byte, 0, n*gfx.RampWidth*4)
		for _, p := range l.Ramps[:min(n, r.rampRows)] {
			buf = append(buf, p...)
		}
		call(f.TexSubImage2D, glTexture2D, 0, 0, 0, gfx.RampWidth, uintptr(len(buf)/(gfx.RampWidth*4)), glRGBA, glUnsignedByte, uintptr(unsafe.Pointer(&buf[0])))
	}
}

func (r *Renderer) image(im *gfx.Image) uint32 {
	if im.Atlas != nil {
		return r.color
	}
	t := r.images[im.ID]
	if t == nil {
		p := im.Pix
		for level := 1; max(p.Rect.Dx(), p.Rect.Dy()) > int(r.maxTexture); level++ {
			var got int
			if p, got = im.Mip(level); got < level {
				break
			}
		}
		call(r.f.ActiveTexture, glTexture0+1)
		t = &texture{id: r.texture(glLinearMipmapLinear, glLinear, glRepeat)}
		call(r.f.PixelStorei, glUnpackRowLength, uintptr(p.Stride/4))
		call(r.f.TexImage2D, glTexture2D, 0, glRGBA8, uintptr(p.Rect.Dx()), uintptr(p.Rect.Dy()), 0, glRGBA, glUnsignedByte, uintptr(unsafe.Pointer(&p.Pix[0])))
		call(r.f.PixelStorei, glUnpackRowLength, 0)
		call(r.f.GenerateMipmap, glTexture2D)
		r.images[im.ID] = t
	}
	t.used = r.frame
	return t.id
}

// layer returns the framebuffer for a nesting depth.
func (r *Renderer) layer(depth, w, h int) (layer, error) {
	for depth >= len(r.layers) {
		var y layer
		call(r.f.ActiveTexture, glTexture0+1)
		y.tex = r.texture(glNearest, glNearest, glClampToEdge)
		call(r.f.TexImage2D, glTexture2D, 0, glRGBA8, uintptr(w), uintptr(h), 0, glRGBA, glUnsignedByte, 0)
		call(r.f.GenFramebuffers, 1, uintptr(unsafe.Pointer(&y.fbo)))
		call(r.f.BindFramebuffer, glFramebuffer, uintptr(y.fbo))
		call(r.f.FramebufferTexture2D, glFramebuffer, glColorAttachment0, glTexture2D, uintptr(y.tex), 0)
		r.layers = append(r.layers, y)
		if s := call(r.f.CheckFramebufferStatus, glFramebuffer); s != glFramebufferDone {
			return y, fmt.Errorf("framebuffer status %#x", s)
		}
	}
	return r.layers[depth], nil
}

func (r *Renderer) freeLayers() {
	for i := range r.layers {
		call(r.f.DeleteFramebuffers, 1, uintptr(unsafe.Pointer(&r.layers[i].fbo)))
		call(r.f.DeleteTextures, 1, uintptr(unsafe.Pointer(&r.layers[i].tex)))
	}
	r.layers = nil
}

func (r *Renderer) Render(l *gfx.List, a *gfx.Atlas, w, h int) error {
	if w <= 0 || h <= 0 {
		return nil
	}
	if err := r.Draw(l, a, w, h); err != nil {
		return err
	}
	if r.Swap != nil {
		return r.Swap()
	}
	return nil
}

// kindLayer composites a layer texture; it is internal to this backend.
const kindLayer = 6

// Draw renders without showing the result.
func (r *Renderer) Draw(l *gfx.List, a *gfx.Atlas, w, h int) error {
	f := &r.f
	r.frame++
	if w != r.layerW || h != r.layerH {
		r.freeLayers()
		r.layerW, r.layerH = w, h
	}
	call(f.UseProgram, uintptr(r.program))
	call(f.BindVertexArray, uintptr(r.vao))
	r.upload(l, a)

	// Append one quad per layer, then upload all instances.
	quads := append(r.quads[:0], l.Quads...)
	var open []gfx.Rect
	screen := gfx.Rect{W: float64(w), H: float64(h)}
	pop := make([]int, len(l.Cmds))
	for i, c := range l.Cmds {
		switch c.Op {
		case gfx.PushLayer:
			open = append(open, c.Bounds.Intersect(screen))
		case gfx.PopLayer:
			if len(open) == 0 {
				continue
			}
			b := open[len(open)-1]
			open = open[:len(open)-1]
			pop[i] = len(quads)
			quads = append(quads, gfx.Quad{A: 1, D: 1, Kind: kindLayer, X: float32(b.X), Y: float32(b.Y), W: float32(b.W), H: float32(b.H),
				Opacity: float32(c.Opacity), Scissor: [4]float32{0, 0, float32(w), float32(h)}})
		}
	}
	r.quads = quads
	call(f.BindBuffer, glArrayBuffer, uintptr(r.vbo))
	if n := len(quads); n > 0 {
		bytes := n * gfx.QuadFloats * 4
		if bytes > r.vboSize {
			r.vboSize = bytes * 3 / 2
		}
		call(f.BufferData, glArrayBuffer, uintptr(r.vboSize), 0, glStreamDraw) // orphan the previous frame's data
		call(f.BufferSubData, glArrayBuffer, 0, uintptr(bytes), uintptr(unsafe.Pointer(&quads[0])))
	}
	call(f.BindFramebuffer, glFramebuffer, 0)
	call(f.Viewport, 0, 0, uintptr(w), uintptr(h))
	call(f.Disable, glScissorTest)
	call(f.Disable, glDepthTest)
	call(f.Disable, glCullFace)
	call(f.Disable, glDither)
	call(f.Enable, glBlend)
	call(f.BlendFunc, glOne, glOneMinusSrcAlpha)
	size := [2]float32{float32(w), float32(h)}
	call(f.Uniform2fv, uintptr(r.size), 1, uintptr(unsafe.Pointer(&size)))
	bg := l.Clear
	call(f.ClearBufferfv, glColor, 0, uintptr(unsafe.Pointer(&bg)))
	r.bind(0, r.mask)
	r.bind(2, r.ramps)
	draw := func(from, to int) {
		const stride = gfx.QuadFloats * 4
		for i := range gfx.QuadFloats / 4 {
			call(f.VertexAttribPointer, uintptr(i), 4, glFloat, 0, stride, uintptr(from*stride+i*16))
		}
		call(f.DrawArraysInstanced, glTriangleStrip, 0, 4, uintptr(to-from))
	}
	depth := 0
	for i := range l.Cmds {
		c := &l.Cmds[i]
		switch c.Op {
		case gfx.DrawQuads:
			if c.Image != nil {
				r.bind(1, r.image(c.Image))
				d := [2]float32{float32(c.Image.Pix.Rect.Dx()), float32(c.Image.Pix.Rect.Dy())}
				call(f.Uniform2fv, uintptr(r.imgSize), 1, uintptr(unsafe.Pointer(&d)))
			}
			draw(c.Start, c.End)
		case gfx.PushLayer:
			y, err := r.layer(depth, w, h)
			if err != nil {
				return err
			}
			depth++
			call(f.BindFramebuffer, glFramebuffer, uintptr(y.fbo))
			var zero [4]float32
			b := c.Bounds.Intersect(screen)
			call(f.Enable, glScissorTest)
			call(f.Scissor, uintptr(int(b.X)), uintptr(max(0, h-int(b.Y+b.H)-1)), uintptr(int(b.W)+2), uintptr(int(b.H)+2))
			call(f.ClearBufferfv, glColor, 0, uintptr(unsafe.Pointer(&zero)))
			call(f.Disable, glScissorTest)
		case gfx.PopLayer:
			if depth == 0 {
				continue
			}
			depth--
			under := uint32(0)
			if depth > 0 {
				under = r.layers[depth-1].fbo
			}
			call(f.BindFramebuffer, glFramebuffer, uintptr(under))
			r.bind(1, r.layers[depth].tex)
			draw(pop[i], pop[i]+1)
			r.bind(1, r.color)
		}
	}
	// Drop textures of images that have not been drawn for a while.
	if r.frame%64 == 0 {
		for id, t := range r.images {
			if t.used < r.frame-300 {
				call(f.DeleteTextures, 1, uintptr(unsafe.Pointer(&t.id)))
				delete(r.images, id)
			}
		}
	}
	if e := call(f.GetError); e != 0 {
		return fmt.Errorf("OpenGL error %#x", e)
	}
	return nil
}

// Read returns the pixels of the framebuffer, top row first.
func (r *Renderer) Read(w, h int) []byte {
	raw, out := make([]byte, w*h*4), make([]byte, w*h*4)
	call(r.f.ReadPixels, 0, 0, uintptr(w), uintptr(h), glRGBA, glUnsignedByte, uintptr(unsafe.Pointer(&raw[0])))
	for y := range h {
		copy(out[y*w*4:(y+1)*w*4], raw[(h-1-y)*w*4:])
	}
	return out
}

func (r *Renderer) Close() {
	r.freeLayers()
	for _, t := range r.images {
		call(r.f.DeleteTextures, 1, uintptr(unsafe.Pointer(&t.id)))
	}
	r.images = nil
	for _, t := range []*uint32{&r.mask, &r.color, &r.ramps} {
		call(r.f.DeleteTextures, 1, uintptr(unsafe.Pointer(t)))
	}
	call(r.f.DeleteBuffers, 1, uintptr(unsafe.Pointer(&r.vbo)))
	call(r.f.DeleteVertexArrays, 1, uintptr(unsafe.Pointer(&r.vao)))
	call(r.f.DeleteProgram, uintptr(r.program))
}
