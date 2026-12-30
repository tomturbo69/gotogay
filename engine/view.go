package engine

import (
	"context"
	"errors"
	"fmt"
	"html"
	"image"
	"math"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"time"

	"gotogay/dom"
	"gotogay/gfx"
	"gotogay/gfx/gl"
	"gotogay/gfx/soft"
	"gotogay/js"
	"gotogay/paint"
	"gotogay/platform"
	"gotogay/text"
	"gotogay/webapi"
)

// Options configure a View.
type Options struct {
	Title string
	W, H  int // CSS pixels
	// Renderer is "gpu", "cpu" or "" to prefer the GPU.
	Renderer string
	// Headless renders into memory without a window.
	Headless bool
	Scale    float64 // device pixel ratio when headless
	// EngineMenus draws popup menus itself even if the platform has native
	// ones.
	EngineMenus bool
	// AllowFiles lets scripts of local pages read other local files.
	AllowFiles bool
}

// View shows one page at a time, in a window or in memory, and keeps the
// session history. All methods except Loop's Post must be called from the
// goroutine that created it.
type View struct {
	Loop  *Loop
	OnLog func(level, msg string)

	loop     *Loop
	opt      Options
	win      platform.Window
	renderer gfx.Renderer
	painter  paint.Painter
	fonts    *text.Library
	net      *Network
	storage  map[string]*webapi.Storage

	w, h        float64 // device pixels
	scale, zoom float64
	dark        bool
	inside      bool // the pointer is over the window

	page      *Page
	entries   []entry
	at        int
	nextDoc   int
	loads     int // identifies the most recent navigation
	stopLoad  context.CancelFunc
	navStart  time.Time
	lastFrame time.Time
	expose    bool
	busy      bool
	quit      bool
	caret     bool
	ready     chan struct{} // signals posted tasks when headless
}

type entry struct {
	url   string
	state any
	doc   int // entries of the same document share it
	x, y  float64
}

type navigation struct {
	replace bool
	entry   int // history index + 1 when traversing
}

// NewView opens a view.
func NewView(o Options) (*View, error) {
	fonts, err := text.New()
	if err != nil {
		return nil, err
	}
	v := &View{opt: o, loop: &Loop{}, fonts: fonts, net: NewNetwork(), storage: map[string]*webapi.Storage{}, zoom: 1, OnLog: func(string, string) {}}
	v.Loop = v.loop
	v.painter = paint.Painter{Atlas: gfx.NewAtlas(), Fonts: fonts}
	if o.Headless {
		v.scale = max(o.Scale, 0.1)
		v.w, v.h = math.Round(float64(o.W)*v.scale), math.Round(float64(o.H)*v.scale)
		v.renderer = &soft.Renderer{}
		ready := make(chan struct{}, 1)
		v.loop.wake = func() {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
		v.ready = ready
		return v, nil
	}
	runtime.LockOSThread()
	v.win, err = platform.Open(platform.Options{Title: o.Title, W: o.W, H: o.H, Modal: v.step})
	if err != nil {
		return nil, err
	}
	v.loop.wake = v.win.Wake
	v.dark = v.win.Dark()
	if o.Renderer != "cpu" {
		if err := v.useGPU(); err != nil {
			if o.Renderer == "gpu" {
				v.win.Close()
				return nil, fmt.Errorf("GPU rendering is not available: %w", err)
			}
			v.OnLog("warn", "Using the CPU renderer: "+err.Error())
		}
	}
	if v.renderer == nil {
		v.renderer = &soft.Renderer{Present: v.win.Present}
	}
	v.resized()
	return v, nil
}

func (v *View) useGPU() error {
	g, err := v.win.GL()
	if err != nil {
		return err
	}
	r, err := gl.New(g.Proc)
	if err != nil {
		return err
	}
	r.Swap = g.Swap
	v.renderer = r
	return nil
}

// Renderer names the active rendering backend.
func (v *View) Renderer() string { return v.renderer.Name() }

func (v *View) resized() {
	if v.win != nil {
		w, h := v.win.Size()
		v.w, v.h, v.scale = float64(w), float64(h), v.win.Scale()*v.zoom
	}
	v.expose = true
	if p := v.page; p != nil && v.w > 0 && v.h > 0 {
		p.sheetsDirty, p.styleDirty, p.layoutDirty = true, true, true // media queries
		p.popup = nil
		p.api.Fire(nil, p.api.NewEvent("UIEvent", "resize", nil))
	}
}

// ---- navigation

// Open loads a URL as if entered by the user.
func (v *View) Open(u string) { v.load(webapi.Request{URL: u}, navigation{}) }

func (v *View) load(r webapi.Request, nav navigation) {
	if v.stopLoad != nil {
		v.stopLoad()
	}
	ctx, stop := context.WithCancel(context.Background())
	v.stopLoad = stop
	v.loads++
	id := v.loads
	v.navStart = time.Now()
	u, err := url.Parse(r.URL)
	if err == nil && u.Scheme == "about" {
		v.show(r, &webapi.Response{URL: r.URL, Status: 200, Header: [][2]string{{"content-type", "text/html"}}}, nil, nav)
		return
	}
	go func() {
		res, err := v.net.Do(ctx, r, nil)
		v.loop.Post(func() {
			if id == v.loads {
				stop()
				v.show(r, res, err, nav)
			}
		})
	}()
}

// show replaces the page with a loaded resource.
func (v *View) show(r webapi.Request, res *webapi.Response, err error, nav navigation) {
	target := r.URL
	src := ""
	switch {
	case err != nil:
		src = errorPage("This page could not be loaded", target, err.Error())
		v.OnLog("error", err.Error())
	default:
		frag := ""
		if u, e := url.Parse(r.URL); e == nil && u.Fragment != "" {
			frag = "#" + u.EscapedFragment()
		}
		target, _, _ = strings.Cut(res.URL, "#")
		target += frag
		t, _, _ := strings.Cut(strings.ToLower(header(res, "content-type")), ";")
		t = strings.TrimSpace(t)
		switch {
		case t == "text/html" || t == "application/xhtml+xml" || t == "" && looksLikeHTML(res.Body):
			src = decodeText(res, true)
		case strings.HasPrefix(t, "image/"):
			src = `<!doctype html><title>Image</title><body style="margin:0;background:#222;display:grid;place-items:center;min-height:100vh"><img style="max-width:100%" src="` + html.EscapeString(target) + `">`
		case strings.HasPrefix(t, "text/"), t == "application/json", t == "":
			src = "<!doctype html><title>" + html.EscapeString(target) + "</title><pre style='white-space:pre-wrap'>" + html.EscapeString(decodeText(res, false)) + "</pre>"
		default:
			src = errorPage("This type of file cannot be shown", target, t)
		}
	}
	u, e := url.Parse(target)
	if e != nil {
		u = &url.URL{Scheme: "about", Opaque: "blank"}
	}
	if p := v.page; p != nil {
		if v.at < len(v.entries) {
			v.entries[v.at].x, v.entries[v.at].y = p.scrollX, p.scrollY
		}
		p.close()
	}
	v.nextDoc++
	p := newPage(v, u, src)
	p.docID = v.nextDoc
	if nav.entry > 0 {
		v.at = nav.entry - 1
		old := v.entries[v.at].doc
		for i := range v.entries { // the document has been recreated
			if v.entries[i].doc == old {
				v.entries[i].doc = p.docID
			}
		}
		p.scrollX, p.scrollY = v.entries[v.at].x, v.entries[v.at].y
	} else {
		v.push(target, nil, p.docID, nav.replace)
		p.fragment = u.Fragment
	}
	v.page = p
	v.painter.Image = p.image
	p.parse()
}

func looksLikeHTML(b []byte) bool {
	s := strings.ToLower(strings.TrimSpace(string(b[:min(len(b), 512)])))
	return strings.HasPrefix(s, "<!doctype html") || strings.HasPrefix(s, "<html") || strings.HasPrefix(s, "<!--")
}

func errorPage(title, u, detail string) string {
	return `<!doctype html><title>` + title + `</title><style>body{font:16px/1.5 sans-serif;max-width:600px;margin:15vh auto;padding:0 20px;color:#333}
h1{font-size:24px}code{word-break:break-all;color:#777}</style><h1>` + title + `</h1><p><code>` + html.EscapeString(shorten(u)) + `</code><p>` + html.EscapeString(detail)
}

func (v *View) push(u string, state any, doc int, replace bool) {
	e := entry{url: u, state: state, doc: doc}
	if replace && len(v.entries) > 0 {
		v.entries[v.at] = e
		return
	}
	if len(v.entries) > 0 {
		if v.page != nil {
			v.entries[v.at].x, v.entries[v.at].y = v.page.scrollX, v.page.scrollY
		}
		v.entries = slices.Clone(v.entries[:v.at+1])
	}
	v.entries = append(v.entries, e)
	v.at = len(v.entries) - 1
}

// Go moves through the session history.
func (v *View) Go(delta int) {
	to := v.at + delta
	if to < 0 || to >= len(v.entries) || delta == 0 {
		return
	}
	e := v.entries[to]
	p := v.page
	if p == nil || p.docID != e.doc {
		v.load(webapi.Request{URL: e.url}, navigation{entry: to + 1})
		return
	}
	v.entries[v.at].x, v.entries[v.at].y = p.scrollX, p.scrollY
	v.at = to
	old := p.url.String()
	if u, err := url.Parse(e.url); err == nil {
		p.setURL(u)
	}
	state, ok := e.state.(js.Value)
	if !ok {
		state = js.Null
	}
	p.api.Fire(nil, p.api.NewEvent("PopStateEvent", "popstate", map[string]js.Value{"state": state}))
	if a, _, _ := strings.Cut(old, "#"); strings.HasPrefix(e.url, a) && old != e.url {
		p.api.Fire(nil, p.api.NewEvent("HashChangeEvent", "hashchange", map[string]js.Value{"oldURL": js.Str(old), "newURL": js.Str(e.url)}))
	}
	p.ScrollTo(nil, e.x, e.y)
}

// Reload loads the current page again.
func (v *View) Reload() {
	if len(v.entries) > 0 {
		v.load(webapi.Request{URL: v.entries[v.at].url}, navigation{entry: v.at + 1})
	}
}

// ---- platform services

func (v *View) setCursor(c string) {
	if v.win != nil {
		v.win.SetCursor(c)
	}
}

func (v *View) clipboard() string {
	if v.win == nil {
		return ""
	}
	return v.win.Clipboard()
}

func (v *View) setClipboard(s string) {
	if v.win != nil {
		v.win.SetClipboard(s)
	}
}

// shortcut handles keys of the browser itself.
func (v *View) shortcut(e platform.Event) bool {
	switch {
	case e.Key == "F5", e.Key == "BrowserRefresh", e.Mods.Ctrl && strings.EqualFold(e.Key, "r"):
		v.Reload()
	case e.Mods.Alt && e.Key == "ArrowLeft", e.Key == "BrowserBack":
		v.Go(-1)
	case e.Mods.Alt && e.Key == "ArrowRight", e.Key == "BrowserForward":
		v.Go(1)
	case e.Mods.Ctrl && !e.Mods.Alt && (e.Key == "+" || e.Key == "="):
		v.setZoom(v.zoom * 1.1)
	case e.Mods.Ctrl && !e.Mods.Alt && e.Key == "-":
		v.setZoom(v.zoom / 1.1)
	case e.Mods.Ctrl && !e.Mods.Alt && e.Key == "0":
		v.setZoom(1)
	default:
		return false
	}
	return true
}

func (v *View) setZoom(z float64) {
	if math.Abs(z-1) < 0.03 {
		z = 1
	}
	v.zoom = max(0.3, min(5, z))
	v.resized()
}

// ---- main loop

// step processes input and tasks and shows a new frame if needed. It is also
// called while the OS runs a modal loop.
func (v *View) step() {
	if v.busy {
		return
	}
	v.busy = true
	defer func() { v.busy = false }()
	if v.win != nil {
		for _, e := range v.win.Events() {
			switch e.Kind {
			case platform.Close:
				v.quit = true
			case platform.Resize:
				v.resized()
			case platform.Expose:
				v.expose = true
			default:
				if e.Kind == platform.MouseMove {
					v.inside = true
				} else if e.Kind == platform.MouseLeave {
					v.inside = false
				}
				if v.page != nil {
					v.page.Handle(e)
				}
			}
		}
	}
	v.loop.Run()
	if v.frameDue() == 0 {
		v.Frame()
	}
}

const blink = 530 * time.Millisecond

// caretOn returns the blink state and the time until it changes.
func (p *Page) caretOn() (bool, time.Duration) {
	if !p.focus.TextControl() || p.caretAt.IsZero() {
		return false, -1
	}
	d := time.Since(p.caretAt)
	return (d/blink)%2 == 0, blink - d%blink
}

// frameDue returns the time until a frame should be produced, or -1.
func (v *View) frameDue() time.Duration {
	if v.w <= 0 || v.h <= 0 { // minimised
		return -1
	}
	p := v.page
	if p == nil {
		if v.expose {
			return 0
		}
		return -1
	}
	wait := time.Duration(-1)
	switch on, next := p.caretOn(); {
	case v.expose, p.styleDirty, p.layoutDirty, p.sheetsDirty, p.paintDirty, p.animating, p.api.NeedsFrame(), on != v.caret, len(p.scrolled) > 0:
		wait = 0
	default:
		wait = next
	}
	if wait < 0 {
		return -1
	}
	gap := 15 * time.Millisecond
	if _, ok := v.renderer.(*gl.Renderer); ok {
		gap = 4 * time.Millisecond // waiting for the display limits the rate
	}
	return max(wait, gap-time.Since(v.lastFrame), 0)
}

// Frame runs animation callbacks, updates the page and shows it.
func (v *View) Frame() {
	v.lastFrame = time.Now()
	p := v.page
	if p == nil {
		if v.expose {
			v.render(&gfx.List{Clear: [4]float32{1, 1, 1, 1}})
		}
		return
	}
	if len(p.scrolled) > 0 {
		s := p.scrolled
		p.scrolled = map[*dom.Node]bool{}
		for n := range s {
			e := p.api.NewEvent("Event", "scroll", nil)
			e.Bubbles = n == p.doc.Node
			p.api.Fire(n, e)
		}
	}
	if p.api.NeedsFrame() {
		p.api.RunFrame(webapi.Now())
	}
	if v.page != p {
		return
	}
	if len(p.anims) > 0 {
		p.tick()
	}
	if !p.ready() {
		if v.expose { // keep showing something while the page loads
			v.render(&gfx.List{Clear: [4]float32{1, 1, 1, 1}})
		}
		p.styleDirty, p.paintDirty = false, false
		p.layoutDirty = true
		p.view.loop.After(50*time.Millisecond, func() { p.styleDirty = true })
		return
	}
	p.update()
	p.api.AfterLayout()
	if p.styleDirty || p.layoutDirty {
		p.update() // observers changed something
	}
	on, _ := p.caretOn()
	if !p.paintDirty && !v.expose && on == v.caret {
		return
	}
	p.paint()
	v.render(&p.frame.List)
	p.refreshHover()
	if v.win != nil {
		t := p.doc.Title()
		if t == "" {
			t = p.url.String()
		}
		v.win.SetTitle(strings.ToValidUTF8(t, "\ufffd"))
	}
}

func (v *View) render(l *gfx.List) {
	if r, ok := v.renderer.(*soft.Renderer); ok && v.expose {
		r.Invalidate()
	}
	v.expose = false
	err := v.renderer.Render(l, v.painter.Atlas, int(v.w), int(v.h))
	if _, ok := v.renderer.(*gl.Renderer); ok && err != nil && v.win != nil {
		v.OnLog("warn", "GPU rendering failed, switching to the CPU: "+err.Error())
		v.renderer = &soft.Renderer{Present: v.win.Present}
		err = v.renderer.Render(l, v.painter.Atlas, int(v.w), int(v.h))
	}
	if err != nil {
		v.OnLog("error", err.Error())
	}
}

func (p *Page) paint() {
	p.paintDirty = false
	if p.tree == nil {
		return
	}
	v := p.view
	v.caret, _ = p.caretOn()
	o := paint.Options{Scale: v.scale, W: int(v.w), H: int(v.h), ScrollX: p.scrollX, ScrollY: p.scrollY, Focus: p.focus, Caret: v.caret}
	v.painter.Paint(&p.frame, p.tree, o)
	if p.popup != nil {
		v.painter.PaintMenu(&p.frame, &p.popup.Menu, o)
	}
}

// Run processes events until the window is closed.
func (v *View) Run() {
	for !v.quit {
		v.wait()
		v.step()
	}
	if v.page != nil {
		v.page.close()
	}
	v.renderer.Close()
	v.win.Close()
}

// wait sleeps until there is something to do.
func (v *View) wait() {
	d := v.loop.Next()
	if f := v.frameDue(); f >= 0 && (d < 0 || f < d) {
		d = f
	}
	if v.win != nil {
		v.win.Wait(d)
		return
	}
	if d < 0 {
		d = time.Second
	}
	select {
	case <-v.ready:
	case <-time.After(d):
	}
}

// Settle runs the view until the page has loaded and then for another extra
// period, or until the timeout. It returns an error if loading did not
// complete.
func (v *View) Settle(extra, timeout time.Duration) error {
	limit := time.Now().Add(timeout)
	var loaded time.Time
	for {
		v.step()
		p := v.page
		if p != nil && p.state == "complete" && loaded.IsZero() {
			loaded = time.Now()
		}
		if !loaded.IsZero() && time.Since(loaded) >= extra && v.frameDue() != 0 && v.loop.Next() != 0 {
			return nil
		}
		if !loaded.IsZero() && time.Since(loaded) >= extra+200*time.Millisecond {
			return nil // continuous animation
		}
		if time.Now().After(limit) {
			return errors.New("timed out waiting for the page to load")
		}
		v.loop.After(10*time.Millisecond, func() {}) // do not sleep past the deadline
		v.wait()
	}
}

// Screenshot renders the current page and returns the pixels.
func (v *View) Screenshot() *image.RGBA {
	w, h := int(v.w), int(v.h)
	l := &gfx.List{Clear: [4]float32{1, 1, 1, 1}}
	if v.page != nil {
		v.page.update()
		v.page.paint()
		l = &v.page.frame.List
	}
	if r, ok := v.renderer.(*gl.Renderer); ok {
		if err := r.Draw(l, v.painter.Atlas, w, h); err != nil {
			v.OnLog("error", err.Error())
		}
		return &image.RGBA{Pix: r.Read(w, h), Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	}
	r := &soft.Renderer{}
	r.Render(l, v.painter.Atlas, w, h)
	return r.Image
}

// SetHeight changes the height of a headless view, for example to capture a
// whole page.
func (v *View) SetHeight(css float64) {
	if v.win == nil {
		v.h = math.Round(math.Min(css, 20000) * v.scale)
		v.resized()
	}
}

// PageHeight returns the height of the document in CSS pixels.
func (v *View) PageHeight() float64 {
	if v.page == nil || v.page.Layout() == nil {
		return 0
	}
	return v.page.tree.H
}

// Eval runs a script in the page and returns its result as text.
func (v *View) Eval(src string) (string, error) {
	if v.page == nil {
		return "", errors.New("no page")
	}
	return v.page.api.Eval(src)
}

// Send delivers an input event, for tests and automation.
func (v *View) Send(e platform.Event) {
	if v.page != nil {
		v.page.Handle(e)
	}
}

// Close releases the resources of a view that is not being Run.
func (v *View) Close() {
	if v.page != nil {
		v.page.close()
	}
	v.renderer.Close()
	if v.win != nil {
		v.win.Close()
	}
}
