package webapi

import (
	"crypto/rand"
	"encoding/base64"
	"math"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/html"
	"gotogay/js"
)

// Storage is the data behind localStorage or sessionStorage.
type Storage struct {
	keys []string
	vals map[string]string
}

func NewStorage() *Storage { return &Storage{vals: map[string]string{}} }

const storageLimit = 5 << 20

func (s *Storage) set(k, v string) bool {
	n := len(k) + len(v)
	for a, b := range s.vals {
		if a != k {
			n += len(a) + len(b)
		}
	}
	if n > storageLimit {
		return false
	}
	if _, ok := s.vals[k]; !ok {
		s.keys = append(s.keys, k)
	}
	s.vals[k] = v
	return true
}

func (s *Storage) remove(k string) {
	if _, ok := s.vals[k]; ok {
		delete(s.vals, k)
		s.keys = slices.DeleteFunc(s.keys, func(x string) bool { return x == k })
	}
}

type storageObject struct {
	b *Bindings
	*Storage
}

var storageMethods = map[string]bool{"getItem": true, "setItem": true, "removeItem": true, "clear": true, "key": true, "length": true}

func (s storageObject) GetOwn(_ *js.Runtime, k string) (js.Value, bool) {
	v, ok := s.vals[k]
	if storageMethods[k] {
		return js.Undefined, false
	}
	return js.Str(v), ok
}
func (s storageObject) SetOwn(rt *js.Runtime, k string, v js.Value) bool {
	if storageMethods[k] {
		return false
	}
	if !s.set(k, rt.ToString(v)) {
		s.b.fail("QuotaExceededError", "The storage quota has been exceeded.")
	}
	return true
}
func (s storageObject) DeleteOwn(_ *js.Runtime, k string) bool { s.remove(k); return true }
func (s storageObject) Keys(*js.Runtime) []string              { return slices.Clone(s.keys) }

// namedElements makes elements available as global variables named by their
// id, below everything else that is global.
type namedElements struct{ b *Bindings }

func (n namedElements) GetOwn(_ *js.Runtime, k string) (js.Value, bool) {
	if k == "" {
		return js.Undefined, false
	}
	e := n.b.Doc.ByID(k)
	if e == nil {
		return js.Undefined, false
	}
	return n.b.wrap(e), true
}
func (namedElements) SetOwn(*js.Runtime, string, js.Value) bool { return false }
func (namedElements) DeleteOwn(*js.Runtime, string) bool        { return false }
func (namedElements) Keys(*js.Runtime) []string                 { return nil }

func (b *Bindings) window() {
	rt, g := b.RT, b.RT.Global
	win := b.class("Window", "EventTarget", nil)
	named := rt.NewObject(win.Proto())
	named.SetExotic(namedElements{b})
	win.SetProto(named)
	g.SetProto(win)
	get := func(name string, f func() js.Value) {
		g.Accessor(rt, name, func(*js.Runtime, js.Value) js.Value { return f() }, func(_ *js.Runtime, _ js.Value, v js.Value) { g.Define(rt, name, v) })
	}
	n := func(name string, f func(m css.Media) float64) {
		get(name, func() js.Value { return js.Number(f(b.Host.Media())) })
	}
	n("innerWidth", func(m css.Media) float64 { return m.W })
	n("innerHeight", func(m css.Media) float64 { return m.H })
	n("outerWidth", func(m css.Media) float64 { return m.W })
	n("outerHeight", func(m css.Media) float64 { return m.H })
	n("devicePixelRatio", func(m css.Media) float64 { return m.DPR })
	for _, s := range []string{"scrollX", "pageXOffset"} {
		get(s, func() js.Value { x, _ := b.Host.Scroll(nil); return js.Number(x) })
	}
	for _, s := range []string{"scrollY", "pageYOffset"} {
		get(s, func() js.Value { _, y := b.Host.Scroll(nil); return js.Number(y) })
	}
	fn := func(name string, n int, f func(a []js.Value) js.Value) {
		g.Method(rt, name, n, func(_ *js.Runtime, _ js.Value, a []js.Value) js.Value { return f(a) })
	}
	fn("scrollTo", 2, func(a []js.Value) js.Value { b.scroll(nil, a, false); return js.Undefined })
	fn("scroll", 2, func(a []js.Value) js.Value { b.scroll(nil, a, false); return js.Undefined })
	fn("scrollBy", 2, func(a []js.Value) js.Value { b.scroll(nil, a, true); return js.Undefined })
	text := func(a []js.Value) string {
		if len(a) == 0 {
			return ""
		}
		return rt.ToString(a[0])
	}
	fn("alert", 0, func(a []js.Value) js.Value {
		s := text(a)
		b.paused(func() { b.Host.Alert(s) })
		return js.Undefined
	})
	fn("confirm", 0, func(a []js.Value) js.Value {
		s, ok := text(a), false
		b.paused(func() { ok = b.Host.Confirm(s) })
		return js.Bool(ok)
	})
	fn("prompt", 0, func(a []js.Value) js.Value {
		b.Host.Log("warn", "prompt() is not supported and returns null")
		return js.Null
	})
	for _, s := range []string{"focus", "blur", "stop", "print", "close", "postMessage"} {
		fn(s, 0, func([]js.Value) js.Value { return js.Undefined })
	}
	fn("open", 0, func(a []js.Value) js.Value {
		if t := js.Arg(a, 1); t.IsString() && slices.Contains([]string{"_self", "_top", "_parent"}, rt.ToString(t)) {
			b.Host.Navigate(css.ResolveURL(b.Doc.Base(), text(a)), false)
		}
		return js.Null
	})
	b.handlers(g, globalHandlers...)
	b.handlers(g, "hashchange", "popstate", "beforeunload", "unload", "message", "storage", "unhandledrejection")

	// Timers.
	timer := func(repeat bool) func(a []js.Value) js.Value {
		return func(a []js.Value) js.Value {
			fn := js.Arg(a, 0)
			if !fn.IsCallable() {
				src := rt.ToString(fn)
				fn = rt.NewFunc("", 0, func(*js.Runtime, js.Value, []js.Value) js.Value {
					v, err := rt.Run(src, "timer")
					if e, ok := err.(*js.Error); ok {
						rt.ThrowValue(e.Value)
					}
					return v
				}).Value()
			}
			ms := rt.ToNumber(js.Arg(a, 1))
			if !(ms > 0) {
				ms = 0
			}
			d := time.Duration(math.Min(ms, 1<<31) * float64(time.Millisecond))
			if repeat {
				d = max(d, 4*time.Millisecond)
			}
			var args []js.Value
			if len(a) > 2 {
				args = slices.Clone(a[2:])
			}
			b.nextID++
			id := b.nextID
			var arm func()
			arm = func() {
				b.timers[id] = b.Host.After(d, func() {
					if _, ok := b.timers[id]; !ok {
						return
					}
					if !repeat {
						delete(b.timers, id)
					}
					b.do(func() { rt.Call(fn, g.Value(), args...) })
					if _, ok := b.timers[id]; ok && repeat {
						arm()
					}
				})
			}
			arm()
			return js.Int(id)
		}
	}
	stop := func(a []js.Value) js.Value {
		if !js.Arg(a, 0).IsNullish() {
			id := rt.ToInt(a[0])
			if c := b.timers[id]; c != nil {
				c()
			}
			delete(b.timers, id)
		}
		return js.Undefined
	}
	fn("setTimeout", 1, timer(false))
	fn("setInterval", 1, timer(true))
	fn("clearTimeout", 1, stop)
	fn("clearInterval", 1, stop)
	fn("requestAnimationFrame", 1, func(a []js.Value) js.Value {
		if !js.Arg(a, 0).IsCallable() {
			rt.Throw("TypeError", "Failed to execute 'requestAnimationFrame': parameter 1 is not a function.")
		}
		b.nextID++
		b.frames = append(b.frames, frameReq{b.nextID, a[0]})
		b.Host.RequestFrame()
		return js.Int(b.nextID)
	})
	cancel := func(l []frameReq, id int) {
		for i := range l {
			if l[i].id == id {
				l[i].fn = js.Undefined
			}
		}
	}
	fn("cancelAnimationFrame", 1, func(a []js.Value) js.Value {
		cancel(b.frames, rt.ToInt(js.Arg(a, 0)))
		cancel(b.running, rt.ToInt(js.Arg(a, 0)))
		return js.Undefined
	})

	// Storage.
	p := b.class("Storage", "", nil)
	of := func(v js.Value) storageObject {
		s, ok := js.DataOf[storageObject](v)
		if !ok {
			rt.Throw("TypeError", "Illegal invocation")
		}
		return s
	}
	p.Method(rt, "getItem", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		if v, ok := of(this).vals[rt.ToString(js.Arg(a, 0))]; ok {
			return js.Str(v)
		}
		return js.Null
	})
	p.Method(rt, "setItem", 2, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		if !of(this).set(rt.ToString(js.Arg(a, 0)), rt.ToString(js.Arg(a, 1))) {
			b.fail("QuotaExceededError", "The storage quota has been exceeded.")
		}
		return js.Undefined
	})
	p.Method(rt, "removeItem", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		of(this).remove(rt.ToString(js.Arg(a, 0)))
		return js.Undefined
	})
	p.Method(rt, "clear", 0, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		s := of(this)
		s.keys, s.vals = nil, map[string]string{}
		return js.Undefined
	})
	p.Method(rt, "key", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		if s, i := of(this), rt.ToInt(js.Arg(a, 0)); i >= 0 && i < len(s.keys) {
			return js.Str(s.keys[i])
		}
		return js.Null
	})
	p.Accessor(rt, "length", func(_ *js.Runtime, this js.Value) js.Value { return js.Int(len(of(this).keys)) }, nil)
	for _, name := range []string{"localStorage", "sessionStorage"} {
		o := rt.NewObject(p)
		s := storageObject{b, b.Host.Storage(name == "sessionStorage")}
		o.SetData(s)
		o.SetExotic(s)
		g.Set(rt, name, o.Value())
	}

	fn("atob", 1, func(a []js.Value) js.Value {
		s := strings.Map(func(r rune) rune {
			if strings.ContainsRune(" \t\n\r\f", r) {
				return -1
			}
			return r
		}, text(a))
		raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
		if err != nil {
			b.fail("InvalidCharacterError", "The string to be decoded is not correctly encoded.")
		}
		r := make([]rune, len(raw))
		for i, c := range raw {
			r[i] = rune(c)
		}
		return js.Str(string(r))
	})
	fn("btoa", 1, func(a []js.Value) js.Value {
		var raw []byte
		for _, r := range text(a) {
			if r > 255 {
				b.fail("InvalidCharacterError", "The string contains characters outside of the Latin1 range.")
			}
			raw = append(raw, byte(r))
		}
		return js.Str(base64.StdEncoding.EncodeToString(raw))
	})
	b.natives()
}

// ParseURL parses an absolute or, with a base, relative URL.
func ParseURL(ref, base string) (*url.URL, bool) {
	ref = strings.ReplaceAll(strings.TrimSpace(ref), " ", "%20")
	u, err := url.Parse(ref)
	if err != nil {
		return nil, false
	}
	if !u.IsAbs() {
		p, err := url.Parse(base)
		if err != nil || !p.IsAbs() {
			return nil, false
		}
		u = p.ResolveReference(u)
	}
	if (u.Scheme == "http" || u.Scheme == "https") && u.Path == "" && u.Opaque == "" {
		u.Path = "/"
	}
	u.Host = strings.ToLower(u.Host)
	if p := u.Port(); u.Scheme == "http" && p == "80" || u.Scheme == "https" && p == "443" {
		u.Host = strings.TrimSuffix(u.Host, ":"+p)
	}
	return u, true
}

// Origin returns the serialised origin of a URL.
func Origin(u *url.URL) string {
	if u.Scheme == "http" || u.Scheme == "https" {
		return u.Scheme + "://" + u.Host
	}
	return "null"
}

// natives defines the functions that prelude.js builds on.
func (b *Bindings) natives() {
	rt := b.RT
	str := func(a []js.Value, i int) string { return rt.ToString(js.Arg(a, i)) }
	b.native.Set(rt, "platform", js.Str(map[string]string{"windows": "Win32"}[runtime.GOOS]+map[string]string{"linux": "Linux x86_64"}[runtime.GOOS]))
	b.nativeFn("now", 0, func([]js.Value) js.Value { return js.Number(Now()) })
	b.nativeFn("log", 2, func(a []js.Value) js.Value { b.Host.Log(str(a, 0), str(a, 1)); return js.Undefined })
	b.nativeFn("stack", 1, func(a []js.Value) js.Value { return js.Str(rt.Describe(js.Arg(a, 0))) })
	b.nativeFn("parseURL", 2, func(a []js.Value) js.Value {
		base := ""
		if v := js.Arg(a, 1); !v.IsUndefined() {
			base = rt.ToString(v)
		}
		u, ok := ParseURL(str(a, 0), base)
		if !ok {
			return js.Null
		}
		q, h := "", ""
		if u.RawQuery != "" {
			q = "?" + strings.ReplaceAll(u.RawQuery, " ", "%20")
		}
		if u.Fragment != "" {
			h = "#" + u.EscapedFragment()
		}
		path := u.EscapedPath()
		if u.Opaque != "" {
			path = u.Opaque
		}
		pass, _ := u.User.Password()
		return rt.StringArray([]string{u.Scheme + ":", u.User.Username(), pass, u.Hostname(), u.Port(), path, q, h, Origin(u)}).Value()
	})
	b.nativeFn("location", 0, func([]js.Value) js.Value { return js.Str(b.Doc.URL) })
	b.nativeFn("base", 0, func([]js.Value) js.Value { return js.Str(b.Doc.Base()) })
	b.nativeFn("navigate", 2, func(a []js.Value) js.Value {
		u, ok := ParseURL(str(a, 0), b.Doc.Base())
		if !ok {
			b.fail("SyntaxError", "'"+str(a, 0)+"' is not a valid URL.")
		}
		if u.Scheme != "javascript" {
			b.Host.Navigate(u.String(), js.Arg(a, 1).Truthy())
		}
		return js.Undefined
	})
	b.nativeFn("reload", 0, func([]js.Value) js.Value { b.Host.Reload(); return js.Undefined })
	b.nativeFn("traverse", 1, func(a []js.Value) js.Value { b.Host.Traverse(rt.ToInt(js.Arg(a, 0))); return js.Undefined })
	b.nativeFn("pushState", 3, func(a []js.Value) js.Value {
		target := b.Doc.URL
		if v := js.Arg(a, 1); !v.IsNullish() {
			u, ok := ParseURL(rt.ToString(v), b.Doc.Base())
			old, _ := ParseURL(b.Doc.URL, "")
			if !ok || old == nil || u.Scheme != old.Scheme || u.Host != old.Host || u.Scheme == "file" && u.Path != old.Path {
				b.fail("SecurityError", "The history entry's URL must have the same origin as the document.")
			}
			target = u.String()
		}
		b.Host.PushState(target, js.Arg(a, 0), js.Arg(a, 2).Truthy())
		return js.Undefined
	})
	b.nativeFn("history", 0, func([]js.Value) js.Value {
		n, s := b.Host.History()
		v, ok := s.(js.Value)
		if !ok {
			v = js.Null
		}
		return rt.NewArray([]js.Value{js.Int(n), v}).Value()
	})
	b.nativeFn("media", 1, func(a []js.Value) js.Value { return js.Bool(b.Host.Media().Match(str(a, 0))) })
	b.nativeFn("supports", 2, func(a []js.Value) js.Value { return js.Bool(css.Supported(strings.ToLower(str(a, 0)), str(a, 1))) })
	b.nativeFn("encode", 1, func(a []js.Value) js.Value { return rt.NewArrayBuffer([]byte(str(a, 0))).Value() })
	b.nativeFn("decode", 1, func(a []js.Value) js.Value {
		raw, _ := js.Bytes(js.Arg(a, 0))
		return js.Str(strings.ToValidUTF8(string(raw), "\ufffd"))
	})
	b.nativeFn("random", 1, func(a []js.Value) js.Value {
		if raw, ok := js.Bytes(js.Arg(a, 0)); ok {
			rand.Read(raw)
		}
		return js.Arg(a, 0)
	})
	b.nativeFn("clipboard", 1, func(a []js.Value) js.Value {
		if len(a) == 0 {
			return js.Str(b.Host.Clipboard())
		}
		b.Host.SetClipboard(str(a, 0))
		return js.Undefined
	})
	b.nativeFn("watch", 1, func(a []js.Value) js.Value {
		b.hooks += rt.ToInt(js.Arg(a, 0))
		b.Host.RequestFrame()
		return js.Undefined
	})
	b.nativeFn("post", 1, func(a []js.Value) js.Value {
		fn := js.Arg(a, 0)
		b.Host.Post(func() { b.do(func() { rt.Call(fn, js.Undefined) }) })
		return js.Undefined
	})
	b.nativeFn("trusted", 3, func(a []js.Value) js.Value { // class, type, init
		init := map[string]js.Value{}
		if o := js.Arg(a, 2).Object(); o != nil {
			for _, c := range eventClasses {
				for _, f := range c.fields {
					if v := o.Get(rt, f.name); !v.IsUndefined() {
						init[f.name] = v
					}
				}
			}
		}
		return b.NewEvent(str(a, 0), str(a, 1), init).obj.Value()
	})
	b.nativeFn("handlers", 2, func(a []js.Value) js.Value {
		b.handlers(a[0].Object(), strings.Fields(str(a, 1))...)
		return js.Undefined
	})
	b.nativeFn("modal", 2, func(a []js.Value) js.Value {
		b.needNode(a, 0, "showModal").Modal = js.Arg(a, 1).Truthy()
		return js.Undefined
	})
	b.nativeFn("parseHTML", 1, func(a []js.Value) js.Value { return b.wrap(parseDocument(str(a, 0), b.Doc.URL).Node) })
	// fetch(url, method, headers, body, manualRedirect, callback) returns a
	// function that cancels the request.
	b.nativeFn("fetch", 6, func(a []js.Value) js.Value {
		r := Request{URL: str(a, 0), Method: str(a, 1), NoRedirect: js.Arg(a, 4).Truthy()}
		if l := js.Arg(a, 2).Object(); l != nil {
			for _, h := range l.Elements() {
				if p := h.Object().Elements(); len(p) == 2 {
					r.Header = append(r.Header, [2]string{rt.ToString(p[0]), rt.ToString(p[1])})
				}
			}
		}
		if raw, ok := js.Bytes(js.Arg(a, 3)); ok {
			r.Body = slices.Clone(raw)
		}
		cb := js.Arg(a, 5)
		cancel := b.Host.Fetch(r, func(res *Response, err error) {
			b.do(func() {
				if err != nil {
					rt.Call(cb, js.Undefined, js.Str(err.Error()))
					return
				}
				var hs []js.Value
				for _, h := range res.Header {
					hs = append(hs, rt.StringArray([]string{h[0], strings.ToValidUTF8(h[1], "\ufffd")}).Value())
				}
				rt.Call(cb, js.Undefined, js.Null, js.Int(res.Status), js.Str(strings.ToValidUTF8(res.StatusText, "\ufffd")), rt.NewArray(hs).Value(), rt.NewArrayBuffer(res.Body).Value(), js.Str(res.URL), js.Bool(res.Redirected))
			})
		})
		return rt.NewFunc("cancel", 0, func(*js.Runtime, js.Value, []js.Value) js.Value { cancel(); return js.Undefined }).Value()
	})
	b.mutations()
}

// ---- MutationObserver

type registration struct {
	n                            *dom.Node
	children, attrs, text, below bool
	filter                       []string
}

type observer struct {
	obj   *js.Object
	fn    js.Value
	regs  []registration
	queue []js.Value
}

func (b *Bindings) mutations() {
	rt := b.RT
	p := b.class("MutationObserver", "", func(rt *js.Runtime, a []js.Value, nt *js.Object) js.Value {
		if !js.Arg(a, 0).IsCallable() {
			rt.Throw("TypeError", "Failed to construct 'MutationObserver': parameter 1 is not a function.")
		}
		o := &observer{fn: a[0], obj: rt.NewObject(protoOf(rt, nt, b.protos["MutationObserver"]))}
		o.obj.SetData(o)
		return o.obj.Value()
	})
	of := func(v js.Value) *observer {
		o, ok := js.DataOf[*observer](v)
		if !ok {
			rt.Throw("TypeError", "Illegal invocation")
		}
		return o
	}
	p.Method(rt, "observe", 2, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		o, r := of(this), registration{n: b.needNode(a, 0, "observe")}
		if c := js.Arg(a, 1).Object(); c != nil {
			on := func(k string) bool { return c.Get(rt, k).Truthy() }
			r.children, r.attrs, r.text, r.below = on("childList"), on("attributes"), on("characterData"), on("subtree")
			if f := c.Get(rt, "attributeFilter").Object(); f != nil {
				r.attrs = true
				for _, v := range f.Elements() {
					r.filter = append(r.filter, rt.ToString(v))
				}
			}
			r.attrs = r.attrs || on("attributeOldValue") && c.Get(rt, "attributes").IsUndefined()
			r.text = r.text || on("characterDataOldValue")
		}
		if !r.children && !r.attrs && !r.text {
			rt.Throw("TypeError", "The options object must set at least one of 'attributes', 'characterData', or 'childList' to true.")
		}
		o.regs = slices.DeleteFunc(o.regs, func(x registration) bool { return x.n == r.n })
		o.regs = append(o.regs, r)
		if !slices.Contains(b.watching, o) {
			b.watching = append(b.watching, o)
		}
		return js.Undefined
	})
	p.Method(rt, "disconnect", 0, func(_ *js.Runtime, this js.Value, _ []js.Value) js.Value {
		o := of(this)
		o.regs, o.queue = nil, nil
		b.watching = slices.DeleteFunc(b.watching, func(x *observer) bool { return x == o })
		return js.Undefined
	})
	p.Method(rt, "takeRecords", 0, func(_ *js.Runtime, this js.Value, _ []js.Value) js.Value {
		o := of(this)
		q := o.queue
		o.queue = nil
		return rt.NewArray(q).Value()
	})
}

func (b *Bindings) record(target *dom.Node, want func(r *registration) bool, make func() js.Value) {
	if len(b.watching) == 0 {
		return
	}
	var rec js.Value
	for _, o := range b.watching {
		for i := range o.regs {
			r := &o.regs[i]
			if !want(r) || r.n != target && !(r.below && r.n.Contains(target)) {
				continue
			}
			if rec.IsUndefined() {
				rec = make()
			}
			o.queue = append(o.queue, rec)
			break
		}
	}
	if rec.IsUndefined() || b.records {
		return
	}
	b.records = true
	deliver := func() {
		b.records = false
		for _, o := range slices.Clone(b.watching) {
			if q := o.queue; len(q) > 0 {
				o.queue = nil
				if err := b.RT.Try(func() { b.RT.Call(o.fn, o.obj.Value(), b.RT.NewArray(q).Value(), o.obj.Value()) }); err != nil {
					b.report(err)
				}
			}
		}
	}
	if b.active > 0 {
		b.RT.Enqueue(deliver)
	} else {
		b.Host.Post(func() { b.do(deliver) })
	}
}

func (b *Bindings) mutation(typ string, target *dom.Node, attr string, added, removed []*dom.Node, prev, next *dom.Node) js.Value {
	o := b.RT.Object()
	set := func(k string, v js.Value) { o.Set(b.RT, k, v) }
	set("type", js.Str(typ))
	set("target", b.wrap(target))
	set("addedNodes", b.static(added))
	set("removedNodes", b.static(removed))
	set("previousSibling", b.wrap(prev))
	set("nextSibling", b.wrap(next))
	set("attributeName", js.Null)
	if attr != "" {
		set("attributeName", js.Str(attr))
	}
	set("oldValue", js.Null)
	return o.Value()
}

// Mutated, Inserted and Removed report changes to the document. The engine
// calls them from the callbacks of dom.Document.
func (b *Bindings) Mutated(n *dom.Node, attr string) {
	switch {
	case attr != "":
		b.record(n, func(r *registration) bool { return r.attrs && (r.filter == nil || slices.Contains(r.filter, attr)) },
			func() js.Value { return b.mutation("attributes", n, attr, nil, nil, nil, nil) })
	case n.Type == dom.TextNode || n.Type == dom.CommentNode:
		b.record(n, func(r *registration) bool { return r.text }, func() js.Value { return b.mutation("characterData", n, "", nil, nil, nil, nil) })
	}
}

func (b *Bindings) Inserted(n *dom.Node) {
	b.record(n.Parent, func(r *registration) bool { return r.children },
		func() js.Value { return b.mutation("childList", n.Parent, "", []*dom.Node{n}, nil, n.Prev, n.Next) })
}

func (b *Bindings) Removed(n, parent, before *dom.Node) {
	b.record(parent, func(r *registration) bool { return r.children }, func() js.Value {
		prev := parent.LastChild
		if before != nil {
			prev = before.Prev
		}
		return b.mutation("childList", parent, "", nil, []*dom.Node{n}, prev, before)
	})
}

func parseDocument(src, url string) *dom.Document {
	d := html.Parse(src)
	d.URL = url
	d.Walk(func(n *dom.Node) bool {
		n.Started = n.Tag == "script"
		n.SyncControl()
		return true
	})
	return d
}

// Text sanitises text received from outside for use in scripts.
func Text(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	return strings.ToValidUTF8(string(raw), "\ufffd")
}
