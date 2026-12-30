package webapi

import (
	"slices"
	"strings"
	"time"

	"gotogay/dom"
	"gotogay/js"
)

type listener struct {
	typ                    string
	fn                     js.Value
	capture, once, passive bool
	handler                bool // set through an on… property
	removed                bool
}

// target holds the event listeners of a node, window or other object.
type target struct {
	listeners []*listener
	attrs     map[string]string // source of handlers compiled from attributes
}

// nodeData is stored in dom.Node.Wrapper.
type nodeData struct {
	obj *js.Object
	t   target
	aux map[string]js.Value // cached objects such as classList
}

// Event is the native state of an Event object.
type Event struct {
	Type                          string
	Bubbles, Cancelable, Composed bool
	Prevented, Trusted            bool
	stop, stopNow, passive        bool
	phase                         int
	target, current               js.Value
	path                          []js.Value
	time                          float64
	obj                           *js.Object
	busy                          bool
}

var start = time.Now()

// Now returns milliseconds since the program started.
func Now() float64 { return float64(time.Since(start).Microseconds()) / 1000 }

type field struct {
	name string
	def  js.Value
}

type eventClass struct {
	name, parent string
	fields       []field
}

func fields(l ...any) []field {
	var out []field
	for i := 0; i < len(l); i += 2 {
		out = append(out, field{l[i].(string), l[i+1].(js.Value)})
	}
	return out
}

var zero, no, empty = js.Int(0), js.Bool(false), js.Str("")

var eventClasses = []eventClass{
	{"CustomEvent", "Event", fields("detail", js.Null)},
	{"UIEvent", "Event", fields("detail", zero, "view", js.Null)},
	{"MouseEvent", "UIEvent", fields("clientX", zero, "clientY", zero, "screenX", zero, "screenY", zero, "button", zero, "buttons", zero,
		"relatedTarget", js.Null, "ctrlKey", no, "shiftKey", no, "altKey", no, "metaKey", no, "movementX", zero, "movementY", zero)},
	{"PointerEvent", "MouseEvent", fields("pointerId", js.Int(1), "pointerType", js.Str("mouse"), "isPrimary", js.Bool(true), "pressure", zero, "width", js.Int(1), "height", js.Int(1))},
	{"WheelEvent", "MouseEvent", fields("deltaX", zero, "deltaY", zero, "deltaZ", zero, "deltaMode", zero)},
	{"KeyboardEvent", "UIEvent", fields("key", empty, "code", empty, "location", zero, "repeat", no, "isComposing", no, "keyCode", zero, "which", zero, "charCode", zero,
		"ctrlKey", no, "shiftKey", no, "altKey", no, "metaKey", no)},
	{"InputEvent", "UIEvent", fields("data", js.Null, "inputType", empty, "isComposing", no)},
	{"FocusEvent", "UIEvent", fields("relatedTarget", js.Null)},
	{"SubmitEvent", "Event", fields("submitter", js.Null)},
	{"ErrorEvent", "Event", fields("message", empty, "filename", empty, "lineno", zero, "colno", zero, "error", js.Null)},
	{"ProgressEvent", "Event", fields("lengthComputable", no, "loaded", zero, "total", zero)},
	{"HashChangeEvent", "Event", fields("oldURL", empty, "newURL", empty)},
	{"PopStateEvent", "Event", fields("state", js.Null)},
	{"MessageEvent", "Event", fields("data", js.Null, "origin", empty, "lastEventId", empty, "source", js.Null)},
	{"StorageEvent", "Event", fields("key", js.Null, "oldValue", js.Null, "newValue", js.Null, "url", empty)},
	{"AnimationEvent", "Event", fields("animationName", empty, "elapsedTime", zero, "pseudoElement", empty)},
	{"TransitionEvent", "Event", fields("propertyName", empty, "elapsedTime", zero, "pseudoElement", empty)},
	{"ClipboardEvent", "Event", fields("clipboardData", js.Null)},
	{"MediaQueryListEvent", "Event", fields("matches", no, "media", empty)},
	{"BeforeUnloadEvent", "Event", nil},
}

func (b *Bindings) targetOf(v js.Value) *target {
	o := v.Object()
	if o == nil || o == b.RT.Global {
		return &b.win
	}
	switch d := o.Data().(type) {
	case *dom.Node:
		return &b.data(d).t
	case *target:
		return d
	case nil: // subclass of EventTarget written in JavaScript
		t := &target{}
		o.SetData(t)
		return t
	}
	b.RT.Throw("TypeError", "Illegal invocation")
	return nil
}

func (b *Bindings) events() {
	rt := b.RT
	et := b.class("EventTarget", "", func(rt *js.Runtime, _ []js.Value, nt *js.Object) js.Value {
		o := rt.NewObject(protoOf(rt, nt, b.protos["EventTarget"]))
		o.SetData(&target{})
		return o.Value()
	})
	et.Method(rt, "addEventListener", 2, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		fn := js.Arg(a, 1)
		if fn.Object() == nil {
			return js.Undefined
		}
		t := b.targetOf(this)
		l := &listener{typ: rt.ToString(js.Arg(a, 0)), fn: fn}
		if o := js.Arg(a, 2).Object(); o != nil {
			l.capture, l.once, l.passive = o.Get(rt, "capture").Truthy(), o.Get(rt, "once").Truthy(), o.Get(rt, "passive").Truthy()
			if s := o.Get(rt, "signal").Object(); s != nil {
				if s.Get(rt, "aborted").Truthy() {
					return js.Undefined
				}
				st := b.targetOf(s.Value())
				st.listeners = append(st.listeners, &listener{typ: "abort", fn: rt.NewFunc("", 0, func(*js.Runtime, js.Value, []js.Value) js.Value {
					t.remove(l)
					return js.Undefined
				}).Value()})
			}
		} else {
			l.capture = js.Arg(a, 2).Truthy()
		}
		for _, x := range t.listeners {
			if x.typ == l.typ && x.capture == l.capture && !x.handler && x.fn.Object() == fn.Object() {
				return js.Undefined
			}
		}
		t.listeners = append(t.listeners, l)
		return js.Undefined
	})
	et.Method(rt, "removeEventListener", 2, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		t, typ, fn := b.targetOf(this), rt.ToString(js.Arg(a, 0)), js.Arg(a, 1).Object()
		capture := js.Arg(a, 2).Truthy()
		if o := js.Arg(a, 2).Object(); o != nil {
			capture = o.Get(rt, "capture").Truthy()
		}
		for _, x := range t.listeners {
			if x.typ == typ && x.capture == capture && !x.handler && x.fn.Object() == fn {
				t.remove(x)
				break
			}
		}
		return js.Undefined
	})
	et.Method(rt, "dispatchEvent", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		e, ok := js.DataOf[*Event](js.Arg(a, 0))
		if !ok {
			rt.Throw("TypeError", "Failed to execute 'dispatchEvent': parameter 1 is not of type 'Event'.")
		}
		if e.busy {
			b.fail("InvalidStateError", "The event is already being dispatched.")
		}
		if this.IsNullish() {
			this = rt.Global.Value()
		}
		t, n := b.targetOf(this), b.node(this)
		e.Trusted = false
		if n != nil && e.Type == "click" {
			allowed := true
			b.Host.Click(n, func() bool { allowed = b.dispatch(t, this, n, e); return allowed })
			return js.Bool(allowed)
		}
		return js.Bool(b.dispatch(t, this, n, e))
	})
	for _, m := range []string{"addEventListener", "removeEventListener", "dispatchEvent"} {
		rt.Global.Define(rt, m, et.Get(rt, m))
	}

	ctor := func(name string, fields []field) js.CtorFunc {
		return func(rt *js.Runtime, a []js.Value, nt *js.Object) js.Value {
			if len(a) == 0 {
				rt.Throw("TypeError", "Failed to construct '"+name+"': 1 argument required, but only 0 present.")
			}
			e := &Event{Type: rt.ToString(a[0]), time: Now(), target: js.Null, current: js.Null}
			e.obj = rt.NewObject(protoOf(rt, nt, b.protos[name]))
			e.obj.SetData(e)
			init := js.Arg(a, 1).Object()
			for _, f := range fields {
				v := f.def
				if init != nil {
					if x := init.Get(rt, f.name); !x.IsUndefined() {
						v = x
					}
				}
				e.obj.Set(rt, f.name, v)
			}
			if init != nil {
				e.Bubbles, e.Cancelable, e.Composed = init.Get(rt, "bubbles").Truthy(), init.Get(rt, "cancelable").Truthy(), init.Get(rt, "composed").Truthy()
			}
			return e.obj.Value()
		}
	}
	ev := b.class("Event", "", ctor("Event", nil))
	get := func(name string, f func(e *Event) js.Value, set func(e *Event, v js.Value)) {
		var s func(*js.Runtime, js.Value, js.Value)
		if set != nil {
			s = func(_ *js.Runtime, this, v js.Value) {
				if e, ok := js.DataOf[*Event](this); ok {
					set(e, v)
				}
			}
		}
		ev.Accessor(rt, name, func(_ *js.Runtime, this js.Value) js.Value {
			e, ok := js.DataOf[*Event](this)
			if !ok {
				rt.Throw("TypeError", "Illegal invocation")
			}
			return f(e)
		}, s)
	}
	get("type", func(e *Event) js.Value { return js.Str(e.Type) }, nil)
	get("bubbles", func(e *Event) js.Value { return js.Bool(e.Bubbles) }, nil)
	get("cancelable", func(e *Event) js.Value { return js.Bool(e.Cancelable) }, nil)
	get("composed", func(e *Event) js.Value { return js.Bool(e.Composed) }, nil)
	get("isTrusted", func(e *Event) js.Value { return js.Bool(e.Trusted) }, nil)
	get("defaultPrevented", func(e *Event) js.Value { return js.Bool(e.Prevented) }, nil)
	get("eventPhase", func(e *Event) js.Value { return js.Int(e.phase) }, nil)
	get("target", func(e *Event) js.Value { return e.target }, nil)
	get("srcElement", func(e *Event) js.Value { return e.target }, nil)
	get("currentTarget", func(e *Event) js.Value { return e.current }, nil)
	get("timeStamp", func(e *Event) js.Value { return js.Number(e.time) }, nil)
	get("returnValue", func(e *Event) js.Value { return js.Bool(!e.Prevented) }, func(e *Event, v js.Value) {
		if !v.Truthy() {
			e.prevent()
		}
	})
	get("cancelBubble", func(e *Event) js.Value { return js.Bool(e.stop) }, func(e *Event, v js.Value) { e.stop = e.stop || v.Truthy() })
	do := func(name string, f func(e *Event, a []js.Value) js.Value) {
		ev.Method(rt, name, 0, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
			e, ok := js.DataOf[*Event](this)
			if !ok {
				rt.Throw("TypeError", "Illegal invocation")
			}
			return f(e, a)
		})
	}
	do("preventDefault", func(e *Event, _ []js.Value) js.Value { e.prevent(); return js.Undefined })
	do("stopPropagation", func(e *Event, _ []js.Value) js.Value { e.stop = true; return js.Undefined })
	do("stopImmediatePropagation", func(e *Event, _ []js.Value) js.Value { e.stop, e.stopNow = true, true; return js.Undefined })
	do("composedPath", func(e *Event, _ []js.Value) js.Value { return rt.NewArray(slices.Clone(e.path)).Value() })
	do("initEvent", func(e *Event, a []js.Value) js.Value {
		e.Type, e.Bubbles, e.Cancelable = rt.ToString(js.Arg(a, 0)), js.Arg(a, 1).Truthy(), js.Arg(a, 2).Truthy()
		return js.Undefined
	})
	all := map[string][]field{}
	for _, c := range eventClasses {
		all[c.name] = append(append([]field{}, all[c.parent]...), c.fields...)
		b.class(c.name, c.parent, ctor(c.name, all[c.name]))
	}
	mouse := b.protos["MouseEvent"]
	for alias, name := range map[string]string{"x": "clientX", "y": "clientY", "pageX": "clientX", "pageY": "clientY", "offsetX": "clientX", "offsetY": "clientY"} {
		mouse.Accessor(rt, alias, func(_ *js.Runtime, this js.Value) js.Value {
			v := rt.ToNumber(this.Object().Get(rt, name))
			switch alias {
			case "pageX":
				x, _ := b.Host.Scroll(nil)
				v += x
			case "pageY":
				_, y := b.Host.Scroll(nil)
				v += y
			case "offsetX", "offsetY":
				if e, ok := js.DataOf[*Event](this); ok {
					if n := b.node(e.target); n != nil {
						if r := b.Host.Rects(n); len(r) > 0 {
							if alias == "offsetX" {
								v -= r[0].X
							} else {
								v -= r[0].Y
							}
						}
					}
				}
			}
			return js.Number(v)
		}, nil)
	}
	mod := func(p *js.Object) {
		p.Method(rt, "getModifierState", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
			k := map[string]string{"Control": "ctrlKey", "Shift": "shiftKey", "Alt": "altKey", "Meta": "metaKey"}[rt.ToString(js.Arg(a, 0))]
			return js.Bool(k != "" && this.Object().Get(rt, k).Truthy())
		})
	}
	mod(mouse)
	mod(b.protos["KeyboardEvent"])
	rt.Global.Accessor(rt, "event", func(*js.Runtime, js.Value) js.Value { return b.current }, nil)
}

func (e *Event) prevent() {
	if e.Cancelable && !e.passive {
		e.Prevented = true
	}
}

func (t *target) remove(l *listener) {
	l.removed = true
	if i := slices.Index(t.listeners, l); i >= 0 {
		t.listeners = append(t.listeners[:i:i], t.listeners[i+1:]...)
	}
}

func (t *target) handler(typ string) *listener {
	for _, l := range t.listeners {
		if l.handler && l.typ == typ {
			return l
		}
	}
	return nil
}

func (t *target) setHandler(typ string, fn js.Value) {
	h := t.handler(typ)
	switch {
	case !fn.IsCallable():
		if h != nil {
			t.remove(h)
		}
	case h != nil:
		h.fn = fn
	default:
		t.listeners = append(t.listeners, &listener{typ: typ, fn: fn, handler: true})
	}
}

// Events whose handlers on <body> belong to the window.
var windowEvents = map[string]bool{"load": true, "unload": true, "beforeunload": true, "resize": true, "scroll": true, "hashchange": true, "popstate": true,
	"message": true, "error": true, "blur": true, "focus": true, "storage": true, "online": true, "offline": true}

// attrHandler compiles an on… attribute if it changed.
func (b *Bindings) attrHandler(n *dom.Node, t *target, typ string) {
	src, ok := n.Attr("on" + typ)
	if !ok {
		if _, had := t.attrs[typ]; had {
			delete(t.attrs, typ)
			t.setHandler(typ, js.Null)
		}
		return
	}
	if old, had := t.attrs[typ]; had && old == src {
		return
	}
	if t.attrs == nil {
		t.attrs = map[string]string{}
	}
	t.attrs[typ] = src
	fn, err := b.RT.Run("(function on"+typ+"(event) {"+src+"\n})", n.Tag+" on"+typ)
	if err != nil {
		b.Host.Log("error", err.Error())
	}
	t.setHandler(typ, fn)
}

// handlers defines on… properties.
func (b *Bindings) handlers(p *js.Object, types ...string) {
	for _, typ := range types {
		tgt := func(this js.Value) *target {
			if n := b.node(this); n != nil && n.Tag == "body" && windowEvents[typ] {
				b.attrHandler(n, &b.win, typ)
				return &b.win
			} else if n != nil {
				b.attrHandler(n, &b.data(n).t, typ)
			}
			return b.targetOf(this)
		}
		p.Accessor(b.RT, "on"+typ, func(_ *js.Runtime, this js.Value) js.Value {
			if h := tgt(this).handler(typ); h != nil {
				return h.fn
			}
			return js.Null
		}, func(_ *js.Runtime, this, v js.Value) { tgt(this).setHandler(typ, v) })
	}
}

// NewEvent creates a trusted event of an event class.
func (b *Bindings) NewEvent(class, typ string, init map[string]js.Value) *Event {
	e := &Event{Type: typ, time: Now(), Trusted: true, target: js.Null, current: js.Null}
	e.obj = b.RT.NewObject(b.protos[class])
	e.obj.SetData(e)
	for c := class; c != "Event" && c != ""; {
		next := ""
		for i := range eventClasses {
			if k := &eventClasses[i]; k.name == c {
				for _, f := range k.fields {
					v, ok := init[f.name]
					if !ok {
						v = f.def
					}
					e.obj.Set(b.RT, f.name, v)
				}
				next = k.parent
			}
		}
		c = next
	}
	return e
}

// Fire dispatches a trusted event. A nil node means the window. It reports
// whether the default action may proceed.
func (b *Bindings) Fire(n *dom.Node, e *Event) bool {
	t, v := &b.win, b.RT.Global.Value()
	if n != nil {
		if !b.listens(n, e) {
			return true
		}
		t, v = &b.data(n).t, b.wrap(n)
	}
	b.enter()
	defer b.leave()
	return b.dispatch(t, v, n, e)
}

// listens is a quick check for listeners along the event's path.
func (b *Bindings) listens(n *dom.Node, e *Event) bool {
	has := func(t *target) bool {
		for _, l := range t.listeners {
			if l.typ == e.Type {
				return true
			}
		}
		return false
	}
	if has(&b.win) {
		return true
	}
	for ; n != nil; n = n.Parent {
		if d, ok := n.Wrapper.(*nodeData); ok && has(&d.t) || n.Has("on"+e.Type) {
			return true
		}
	}
	return false
}

type hop struct {
	t *target
	v js.Value
}

func (b *Bindings) dispatch(t *target, v js.Value, n *dom.Node, e *Event) bool {
	e.target, e.busy, e.stop, e.stopNow = v, true, false, false
	path := []hop{{t, v}}
	if n != nil {
		b.attrHandler(n, t, e.Type)
		for p := n.Parent; p != nil; p = p.Parent {
			d := b.data(p)
			if p.Tag == "body" && windowEvents[e.Type] {
				b.attrHandler(p, &b.win, e.Type)
			} else {
				b.attrHandler(p, &d.t, e.Type)
			}
			path = append(path, hop{&d.t, d.obj.Value()})
		}
		if e.Type != "load" && n.Root() == b.Doc.Node {
			path = append(path, hop{&b.win, b.RT.Global.Value()})
		}
	} else if t == &b.win {
		if body := b.Doc.Body(); body != nil && windowEvents[e.Type] {
			b.attrHandler(body, t, e.Type)
		}
	}
	e.path = e.path[:0]
	for _, h := range path {
		e.path = append(e.path, h.v)
	}
	for i := len(path) - 1; i > 0 && !e.stop; i-- {
		e.phase = 1
		b.call(path[i], e, true)
	}
	if !e.stop {
		e.phase = 2
		b.call(path[0], e, true)
		if !e.stopNow {
			b.call(path[0], e, false)
		}
	}
	if e.Bubbles {
		for i := 1; i < len(path) && !e.stop; i++ {
			e.phase = 3
			b.call(path[i], e, false)
		}
	}
	e.phase, e.current, e.path, e.busy = 0, js.Null, nil, false
	return !e.Prevented
}

func (b *Bindings) call(h hop, e *Event, capture bool) {
	e.current = h.v
	rt := b.RT
	for _, l := range h.t.listeners { // removal copies the slice
		if l.removed || l.typ != e.Type || l.capture != capture {
			continue
		}
		if l.once {
			h.t.remove(l)
		}
		e.passive = l.passive
		old := b.current
		b.current = e.obj.Value()
		b.enter()
		err := rt.Try(func() {
			fn, this := l.fn, h.v
			if !fn.IsCallable() {
				this = fn
				if fn = fn.Object().Get(rt, "handleEvent"); !fn.IsCallable() {
					return
				}
			}
			args := []js.Value{e.obj.Value()}
			if l.handler && e.Type == "error" && h.t == &b.win {
				o := e.obj
				args = []js.Value{o.Get(rt, "message"), o.Get(rt, "filename"), o.Get(rt, "lineno"), o.Get(rt, "colno"), o.Get(rt, "error")}
				if r := rt.Call(fn, this, args...); r.Truthy() {
					e.prevent()
				}
				return
			}
			r := rt.Call(fn, this, args...)
			if l.handler && r.Kind() == js.KBool && !r.Truthy() {
				e.prevent()
			}
		})
		if err != nil {
			b.report(err)
		}
		b.leave()
		b.current = old
		e.passive = false
		if e.stopNow {
			return
		}
	}
}

const commonEvents = `click dblclick mousedown mouseup mousemove mouseover mouseout mouseenter mouseleave contextmenu auxclick wheel
pointerdown pointerup pointermove pointerover pointerout pointerenter pointerleave pointercancel keydown keyup keypress input change beforeinput
submit reset invalid select focus blur scroll load error abort resize toggle copy cut paste animationstart animationend animationiteration
transitionstart transitionend transitionrun transitioncancel close cancel touchstart touchmove touchend drag dragstart dragend drop dragover dragenter dragleave`

var globalHandlers = strings.Fields(commonEvents)
