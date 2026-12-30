// Package webapi exposes documents and browser services to JavaScript. The
// core DOM is implemented natively; APIs that are mostly plumbing are written
// in JavaScript in prelude.js, on top of a few native functions.
package webapi

import (
	_ "embed"
	"fmt"
	"strings"
	"time"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/gfx"
	"gotogay/js"
	"gotogay/layout"
)

// Request is an HTTP request made by a script.
type Request struct {
	URL, Method string
	Header      [][2]string
	Body        []byte
	NoRedirect  bool
	Anonymous   bool // do not send or store cookies
}

type Response struct {
	URL        string
	Status     int
	StatusText string
	Header     [][2]string
	Body       []byte
	Redirected bool
}

// Host is what the bindings need from the engine. All methods are called on
// the page's goroutine; callbacks must be invoked there too.
type Host interface {
	// Layout returns the up-to-date layout; it may be nil.
	Layout() *layout.Tree
	Rects(n *dom.Node) []gfx.Rect // relative to the viewport
	ComputedStyle(n *dom.Node) *css.Style
	Media() css.Media
	HitTest(x, y float64) *dom.Node

	Scroll(n *dom.Node) (x, y float64) // nil means the page
	ScrollTo(n *dom.Node, x, y float64)
	ScrollIntoView(n *dom.Node, block string)

	Navigate(url string, replace bool)
	Reload()
	Traverse(delta int)
	PushState(url string, state any, replace bool)
	History() (length int, state any)

	Active() *dom.Node
	Focus(n *dom.Node) // nil removes the focus
	// Click performs the activation behaviour of n around dispatch, which
	// reports whether the default action is allowed.
	Click(n *dom.Node, dispatch func() bool)
	Submit(form, submitter *dom.Node, event bool)

	Fetch(r Request, done func(*Response, error)) (cancel func())
	Post(f func())
	After(d time.Duration, f func()) (cancel func())
	RequestFrame()

	Alert(msg string)
	Confirm(msg string) bool
	Log(level, msg string)
	Cookie() string
	SetCookie(string)
	Write(s string)
	Storage(session bool) *Storage
	Clipboard() string
	SetClipboard(string)
	Loading() string // document.readyState
	Script() *dom.Node
	Image(n *dom.Node) (w, h int, complete bool)
}

// Bindings connects one document to one JavaScript runtime.
type Bindings struct {
	RT   *js.Runtime
	Doc  *dom.Document
	Host Host
	// Limit stops scripts that run for longer.
	Limit time.Duration
	// Captured receives all pointer events while set.
	Captured *dom.Node

	active    int
	timer     *time.Timer
	started   time.Time
	win       target
	protos    map[string]*js.Object
	tags      map[string]string // element name to class
	timers    map[int]func()
	nextID    int
	frames    []frameReq
	running   []frameReq // callbacks of the current frame
	watching  []*observer
	records   bool // delivery of mutation records is scheduled
	hook      js.Value
	hooks     int
	native    *js.Object
	current   js.Value // window.event
	reporting bool     // an error event is being handled
}

type frameReq struct {
	id int
	fn js.Value
}

//go:embed prelude.js
var prelude string

// New installs the browser API in rt.
func New(rt *js.Runtime, doc *dom.Document, h Host) *Bindings {
	b := &Bindings{RT: rt, Doc: doc, Host: h, Limit: 10 * time.Second, protos: map[string]*js.Object{}, tags: map[string]string{}, timers: map[int]func(){}}
	g := rt.Global
	b.native = rt.Object()
	b.events()
	b.nodes()
	b.elements()
	b.styles()
	b.window()
	for _, n := range []string{"window", "self", "top", "parent", "frames"} {
		g.Set(rt, n, g.Value())
	}
	g.Set(rt, "document", b.wrap(doc.Node))
	v, err := rt.Run(prelude, "prelude.js")
	if err == nil {
		err = rt.Try(func() { rt.Call(v, js.Undefined, b.native.Value(), g.Value()) })
	}
	if err != nil {
		panic("webapi prelude: " + err.Error())
	}
	b.hook = b.native.Get(rt, "afterLayout")
	rt.OnUnhandledRejection = func(v js.Value) { b.Host.Log("error", "Unhandled rejection: "+rt.Describe(v)) }
	return b
}

// ---- running script code

func (b *Bindings) enter() {
	if b.active++; b.active == 1 && b.Limit > 0 {
		b.timer = time.AfterFunc(b.Limit, func() { b.RT.Interrupt(fmt.Sprintf("it ran for more than %v", b.Limit)) })
	}
}

func (b *Bindings) leave() {
	if b.active == 1 {
		b.RT.RunJobs(b.report)
		if b.timer != nil {
			b.timer.Stop()
		}
		b.RT.ClearInterrupt()
	}
	b.active--
}

// paused runs f, such as a modal dialog, without counting its time.
func (b *Bindings) paused(f func()) {
	if b.timer != nil {
		b.timer.Stop()
		defer b.timer.Reset(b.Limit)
	}
	f()
}

// do runs f as an entry point from the event loop.
func (b *Bindings) do(f func()) error {
	b.enter()
	defer b.leave()
	err := b.RT.Try(f)
	if err != nil {
		b.report(err)
	}
	return err
}

// Running reports whether script code is on the stack.
func (b *Bindings) Running() bool { return b.active > 0 }

// Run executes a classic script.
func (b *Bindings) Run(src, file string) error {
	b.enter()
	defer b.leave()
	_, err := b.RT.Run(src, file)
	if err != nil {
		b.report(err)
	}
	return err
}

// Eval runs a script and returns the text of its result.
func (b *Bindings) Eval(src string) (string, error) {
	b.enter()
	defer b.leave()
	v, err := b.RT.Run(src, "eval")
	if err != nil {
		return "", err
	}
	return b.RT.Describe(v), nil
}

func (b *Bindings) report(err error) {
	if e, ok := err.(*js.Error); ok {
		ev := b.NewEvent("ErrorEvent", "error", map[string]js.Value{"message": js.Str(b.message(e.Value)), "error": e.Value, "filename": js.Str(""), "lineno": js.Int(0), "colno": js.Int(0)})
		ev.Cancelable = true
		if len(b.win.listeners) > 0 && !b.reporting {
			b.reporting = true
			defer func() { b.reporting = false }()
			if !b.dispatch(&b.win, b.RT.Global.Value(), nil, ev) {
				return
			}
		}
		b.Host.Log("error", "Uncaught "+e.Text)
		return
	}
	b.Host.Log("error", err.Error())
}

func (b *Bindings) message(v js.Value) (s string) {
	b.RT.Try(func() { s = "Uncaught " + b.RT.ToString(v) })
	return
}

// ---- helpers for defining classes

func (b *Bindings) class(name, parent string, ctor js.CtorFunc) *js.Object {
	var pc *js.Object
	if parent != "" {
		pc = b.RT.Global.Get(b.RT, parent).Object()
	}
	if ctor == nil {
		ctor = func(rt *js.Runtime, _ []js.Value, _ *js.Object) js.Value {
			rt.Throw("TypeError", "Illegal constructor")
			return js.Undefined
		}
	}
	_, p := b.RT.NewClass(name, 0, pc, ctor, nil)
	p.SetTag(b.RT, name)
	b.protos[name] = p
	return p
}

func protoOf(rt *js.Runtime, newTarget *js.Object, def *js.Object) *js.Object {
	if newTarget != nil {
		if p := newTarget.Get(rt, "prototype").Object(); p != nil {
			return p
		}
	}
	return def
}

func (b *Bindings) node(v js.Value) *dom.Node {
	if o := v.Object(); o != nil {
		if n, ok := o.Data().(*dom.Node); ok {
			return n
		}
	}
	return nil
}

func (b *Bindings) this(v js.Value) *dom.Node {
	n := b.node(v)
	if n == nil {
		b.RT.Throw("TypeError", "Illegal invocation")
	}
	return n
}

func (b *Bindings) needNode(args []js.Value, i int, method string) *dom.Node {
	n := b.node(js.Arg(args, i))
	if n == nil {
		b.RT.Throw("TypeError", fmt.Sprintf("Failed to execute '%s': parameter %d is not of type 'Node'.", method, i+1))
	}
	return n
}

type getter func(n *dom.Node) js.Value
type setter func(n *dom.Node, v js.Value)

func (b *Bindings) prop(p *js.Object, name string, get getter, set setter) {
	var s func(*js.Runtime, js.Value, js.Value)
	if set != nil {
		s = func(_ *js.Runtime, this, v js.Value) { set(b.this(this), v) }
	}
	p.Accessor(b.RT, name, func(_ *js.Runtime, this js.Value) js.Value { return get(b.this(this)) }, s)
}

func (b *Bindings) method(p *js.Object, name string, n int, f func(n *dom.Node, args []js.Value) js.Value) {
	p.Method(b.RT, name, n, func(_ *js.Runtime, this js.Value, args []js.Value) js.Value { return f(b.this(this), args) })
}

// reflect defines string properties that mirror attributes. Entries are
// "property" or "property=attribute".
func (b *Bindings) reflect(p *js.Object, names ...string) {
	for _, s := range names {
		name, attr, ok := strings.Cut(s, "=")
		if !ok {
			attr = strings.ToLower(name)
		}
		b.prop(p, name, func(n *dom.Node) js.Value { return js.Str(n.Get(attr)) },
			func(n *dom.Node, v js.Value) { n.SetAttr(attr, b.RT.ToString(v)) })
	}
}

func (b *Bindings) reflectBool(p *js.Object, names ...string) {
	for _, name := range names {
		attr := strings.ToLower(name)
		b.prop(p, name, func(n *dom.Node) js.Value { return js.Bool(n.Has(attr)) }, func(n *dom.Node, v js.Value) { setBool(n, attr, v.Truthy()) })
	}
}

func setBool(n *dom.Node, attr string, on bool) {
	if on {
		n.SetAttr(attr, "")
	} else {
		n.RemoveAttr(attr)
	}
}

// reflectNum mirrors numeric attributes: "property:default".
func (b *Bindings) reflectNum(p *js.Object, names ...string) {
	for _, s := range names {
		name, d, _ := strings.Cut(s, ":")
		attr := strings.ToLower(name)
		def := num(d, 0)
		b.prop(p, name, func(n *dom.Node) js.Value { return js.Number(num(n.Get(attr), def)) },
			func(n *dom.Node, v js.Value) { n.SetAttr(attr, b.RT.ToString(js.Number(b.RT.ToNumber(v)))) })
	}
}

// reflectURL mirrors attributes holding URLs, resolving them on access.
func (b *Bindings) reflectURL(p *js.Object, names ...string) {
	for _, name := range names {
		b.prop(p, name, func(n *dom.Node) js.Value {
			v, ok := n.Attr(name)
			if !ok {
				return js.Str("")
			}
			return js.Str(css.ResolveURL(b.base(n), v))
		}, func(n *dom.Node, v js.Value) { n.SetAttr(name, b.RT.ToString(v)) })
	}
}

func (b *Bindings) base(n *dom.Node) string {
	if n.Doc != nil && n.Doc.URL != "" {
		return n.Doc.Base()
	}
	return b.Doc.Base()
}

func num(s string, def float64) float64 {
	var f float64
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%g", &f); err == nil {
		return f
	}
	return def
}

func (b *Bindings) fail(name, msg string) {
	rt := b.RT
	if c := rt.Global.Get(rt, "DOMException"); c.IsCallable() {
		rt.ThrowValue(rt.Construct(c, js.Str(msg), js.Str(name)))
	}
	rt.Throw("Error", name+": "+msg)
}

func (b *Bindings) nativeFn(name string, n int, f func(args []js.Value) js.Value) {
	b.native.Method(b.RT, name, n, func(_ *js.Runtime, _ js.Value, args []js.Value) js.Value { return f(args) })
}

// ---- frames

// NeedsFrame reports whether scripts wait for the next frame.
func (b *Bindings) NeedsFrame() bool { return len(b.frames) > 0 }

// RunFrame calls the animation frame callbacks.
func (b *Bindings) RunFrame(now float64) {
	l := b.frames
	b.running, b.frames = l, nil
	for i := range l {
		if fn := l[i].fn; !fn.IsUndefined() {
			b.do(func() { b.RT.Call(fn, js.Undefined, js.Number(now)) })
		}
	}
}

// AfterLayout lets size and visibility observers check for changes.
func (b *Bindings) AfterLayout() {
	if b.hooks > 0 {
		b.do(func() { b.RT.Call(b.hook, js.Undefined) })
	}
}
