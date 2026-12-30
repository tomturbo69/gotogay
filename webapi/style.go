package webapi

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/js"
	"gotogay/layout"
)

// cssName converts a DOM property name to a CSS property name.
func cssName(k string) string {
	if k == "cssFloat" {
		return "float"
	}
	if strings.HasPrefix(k, "-") {
		return k
	}
	var b strings.Builder
	for i, c := range k {
		if c >= 'A' && c <= 'Z' {
			b.WriteByte('-')
			c += 32
		} else if i == 0 && strings.HasPrefix(k, "webkit") {
			b.WriteByte('-')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func known(name string) bool { return css.KnownProperty(name) }

// decl is a CSSStyleDeclaration: the style attribute of n or, if computed,
// its computed style.
type decl struct {
	b        *Bindings
	n        *dom.Node
	computed bool
	pseudo   string
}

func (d *decl) get(name string) string {
	if !d.computed {
		return css.InlineValue(d.n.Get("style"), name)
	}
	s := d.b.Host.ComputedStyle(d.n)
	if s != nil && d.pseudo != "" {
		s = s.Pseudos[d.pseudo]
	}
	if s == nil {
		return ""
	}
	switch name {
	case "width", "height", "top", "left", "right", "bottom", "margin-top", "margin-right", "margin-bottom", "margin-left", "padding-top", "padding-right", "padding-bottom", "padding-left":
		t := d.b.Host.Layout()
		if t == nil || d.pseudo != "" {
			break
		}
		if x := t.Boxes[d.n]; x != nil && x.Kind != layout.Inline {
			v := math.NaN()
			switch name {
			case "width":
				if v = x.W; s.BoxSizing != "border-box" {
					v = x.ContentW()
				}
			case "height":
				if v = x.H; s.BoxSizing != "border-box" {
					v = x.ContentH()
				}
			case "margin-top", "margin-right", "margin-bottom", "margin-left":
				v = x.Margin[slices.Index([]string{"margin-top", "margin-right", "margin-bottom", "margin-left"}, name)]
			case "padding-top", "padding-right", "padding-bottom", "padding-left":
				v = x.Padding[slices.Index([]string{"padding-top", "padding-right", "padding-bottom", "padding-left"}, name)]
			}
			if v == v {
				return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) + "px"
			}
		}
	}
	return s.Value(name)
}

func (d *decl) set(name, value string, important bool) {
	if d.computed {
		d.b.fail("NoModificationAllowedError", "Computed styles are read-only.")
	}
	value = strings.TrimSpace(value)
	custom := strings.HasPrefix(name, "--")
	if value != "" && !custom && !css.Supported(name, value) || strings.ContainsAny(value, ";{}") {
		return
	}
	var out []string
	longs := css.Longhands(name)
	for _, x := range css.SplitInline(d.n.Get("style")) {
		if x.Name == name || slices.Contains(longs, x.Name) {
			continue
		}
		if all := css.Longhands(x.Name); value == "" && x.Name != name && slices.Contains(all, name) {
			// Removing one part of a shorthand splits it.
			for _, l := range all {
				if l != name {
					if v := css.InlineValue(x.Name+":"+x.Value, l); v != "" {
						out = append(out, l+": "+v+imp(x.Important))
					}
				}
			}
			continue
		}
		out = append(out, x.Name+": "+x.Value+imp(x.Important))
	}
	if value != "" {
		out = append(out, name+": "+value+imp(important))
	}
	if len(out) == 0 {
		if d.n.Has("style") {
			d.n.SetAttr("style", "")
		}
		return
	}
	d.n.SetAttr("style", strings.Join(out, "; ")+";")
}

func imp(on bool) string {
	if on {
		return " !important"
	}
	return ""
}

func (d *decl) names() []string {
	if d.computed {
		return css.Properties
	}
	var l []string
	for _, x := range css.SplitInline(d.n.Get("style")) {
		l = append(l, x.Name)
	}
	return l
}

func (d *decl) GetOwn(rt *js.Runtime, k string) (js.Value, bool) {
	if i, ok := index(k); ok {
		if l := d.names(); i < len(l) {
			return js.Str(l[i]), true
		}
		return js.Undefined, false
	}
	if n := cssName(k); known(n) {
		return js.Str(d.get(n)), true
	}
	return js.Undefined, false
}

func (d *decl) SetOwn(rt *js.Runtime, k string, v js.Value) bool {
	n := cssName(k)
	if !known(n) {
		return false
	}
	s := ""
	if v != js.Null {
		s = rt.ToString(v)
	}
	d.set(n, s, false)
	return true
}
func (d *decl) DeleteOwn(*js.Runtime, string) bool { return false }
func (d *decl) Keys(*js.Runtime) []string          { return d.names() }

func (b *Bindings) decl(d *decl) js.Value {
	o := b.RT.NewObject(b.protos["CSSStyleDeclaration"])
	o.SetData(d)
	o.SetExotic(d)
	return o.Value()
}

// dataset maps data-* attributes to properties.
type dataset struct{ n *dom.Node }

func dataAttr(k string) string {
	var b strings.Builder
	b.WriteString("data-")
	for _, c := range k {
		if c >= 'A' && c <= 'Z' {
			b.WriteByte('-')
			c += 32
		}
		b.WriteRune(c)
	}
	return b.String()
}

func (d dataset) GetOwn(_ *js.Runtime, k string) (js.Value, bool) {
	v, ok := d.n.Attr(dataAttr(k))
	return js.Str(v), ok
}
func (d dataset) SetOwn(rt *js.Runtime, k string, v js.Value) bool {
	d.n.SetAttr(dataAttr(k), rt.ToString(v))
	return true
}
func (d dataset) DeleteOwn(_ *js.Runtime, k string) bool {
	d.n.RemoveAttr(dataAttr(k))
	return true
}
func (d dataset) Keys(*js.Runtime) []string {
	var l []string
	for _, a := range d.n.Attrs {
		if s, ok := strings.CutPrefix(a.Name, "data-"); ok {
			var b strings.Builder
			for i := 0; i < len(s); i++ {
				if s[i] == '-' && i+1 < len(s) && s[i+1] >= 'a' && s[i+1] <= 'z' {
					i++
					b.WriteByte(s[i] - 32)
				} else {
					b.WriteByte(s[i])
				}
			}
			l = append(l, b.String())
		}
	}
	return l
}

func (b *Bindings) styles() {
	rt := b.RT
	p := b.class("CSSStyleDeclaration", "", nil)
	of := func(v js.Value) *decl {
		d, ok := js.DataOf[*decl](v)
		if !ok {
			rt.Throw("TypeError", "Illegal invocation")
		}
		return d
	}
	name := func(v js.Value) string {
		s := rt.ToString(v)
		if !strings.HasPrefix(s, "--") {
			s = strings.ToLower(s)
		}
		return s
	}
	p.Method(rt, "getPropertyValue", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		n := name(js.Arg(a, 0))
		if !known(n) && !strings.HasPrefix(n, "--") {
			return js.Str("")
		}
		return js.Str(strings.TrimSpace(of(this).get(n)))
	})
	p.Method(rt, "getPropertyPriority", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		n := name(js.Arg(a, 0))
		for _, x := range css.SplitInline(of(this).n.Get("style")) {
			if x.Name == n && x.Important {
				return js.Str("important")
			}
		}
		return js.Str("")
	})
	p.Method(rt, "setProperty", 2, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		v := ""
		if js.Arg(a, 1) != js.Null {
			v = rt.ToString(js.Arg(a, 1))
		}
		of(this).set(name(js.Arg(a, 0)), v, js.Arg(a, 2).IsString() && rt.ToString(a[2]) == "important")
		return js.Undefined
	})
	p.Method(rt, "removeProperty", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		d, n := of(this), name(js.Arg(a, 0))
		old := d.get(n)
		d.set(n, "", false)
		return js.Str(old)
	})
	p.Method(rt, "item", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
		if l, i := of(this).names(), rt.ToInt(js.Arg(a, 0)); i >= 0 && i < len(l) {
			return js.Str(l[i])
		}
		return js.Str("")
	})
	p.Accessor(rt, "length", func(_ *js.Runtime, this js.Value) js.Value { return js.Int(len(of(this).names())) }, nil)
	p.Accessor(rt, "cssText", func(_ *js.Runtime, this js.Value) js.Value {
		d := of(this)
		if d.computed {
			return js.Str("")
		}
		return js.Str(d.n.Get("style"))
	}, func(_ *js.Runtime, this, v js.Value) {
		if d := of(this); !d.computed {
			d.n.SetAttr("style", rt.ToString(v))
		}
	})

	for _, p := range []*js.Object{b.protos["HTMLElement"], b.protos["SVGElement"]} {
		b.prop(p, "style", func(n *dom.Node) js.Value {
			d := b.data(n)
			if v, ok := d.aux["style"]; ok {
				return v
			}
			v := b.decl(&decl{b: b, n: n})
			b.cache(d, "style", v)
			return v
		}, func(n *dom.Node, v js.Value) { n.SetAttr("style", rt.ToString(v)) })
		b.prop(p, "dataset", func(n *dom.Node) js.Value {
			o := rt.Object()
			o.SetExotic(dataset{n})
			return o.Value()
		}, nil)
	}
	rt.Global.Method(rt, "getComputedStyle", 1, func(_ *js.Runtime, _ js.Value, a []js.Value) js.Value {
		ps := ""
		if v := js.Arg(a, 1); v.IsString() {
			ps = strings.TrimLeft(rt.ToString(v), ":")
		}
		return b.decl(&decl{b: b, n: b.needNode(a, 0, "getComputedStyle"), computed: true, pseudo: ps})
	})
	b.tokenList()
}

// tokenList implements DOMTokenList for class attributes.
func (b *Bindings) tokenList() {
	rt := b.RT
	p := b.class("DOMTokenList", "", nil)
	get := func(v js.Value) (*dom.Node, []string) {
		n := b.this(v)
		var out []string
		for _, c := range n.Classes() {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
		return n, out
	}
	set := func(n *dom.Node, l []string) { n.SetAttr("class", strings.Join(l, " ")) }
	token := func(v js.Value) string {
		s := rt.ToString(v)
		if s == "" {
			b.fail("SyntaxError", "The token provided must not be empty.")
		}
		if strings.ContainsAny(s, " \t\n\r\f") {
			b.fail("InvalidCharacterError", "The token must not contain white space.")
		}
		return s
	}
	m := func(name string, n int, f func(this js.Value, a []js.Value) js.Value) {
		p.Method(rt, name, n, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value { return f(this, a) })
	}
	m("add", 0, func(this js.Value, a []js.Value) js.Value {
		n, l := get(this)
		for _, v := range a {
			if t := token(v); !slices.Contains(l, t) {
				l = append(l, t)
			}
		}
		set(n, l)
		return js.Undefined
	})
	m("remove", 0, func(this js.Value, a []js.Value) js.Value {
		n, l := get(this)
		for _, v := range a {
			if i := slices.Index(l, token(v)); i >= 0 {
				l = slices.Delete(l, i, i+1)
			}
		}
		if n.Has("class") {
			set(n, l)
		}
		return js.Undefined
	})
	m("toggle", 1, func(this js.Value, a []js.Value) js.Value {
		n, l := get(this)
		t := token(js.Arg(a, 0))
		i := slices.Index(l, t)
		on := i < 0
		if len(a) > 1 && !a[1].IsUndefined() {
			on = a[1].Truthy()
		}
		switch {
		case on && i < 0:
			set(n, append(l, t))
		case !on && i >= 0:
			set(n, slices.Delete(l, i, i+1))
		}
		return js.Bool(on)
	})
	m("replace", 2, func(this js.Value, a []js.Value) js.Value {
		n, l := get(this)
		i := slices.Index(l, token(js.Arg(a, 0)))
		if i < 0 {
			return js.Bool(false)
		}
		if t := token(js.Arg(a, 1)); slices.Contains(l, t) {
			l = slices.Delete(l, i, i+1)
		} else {
			l[i] = t
		}
		set(n, l)
		return js.Bool(true)
	})
	m("contains", 1, func(this js.Value, a []js.Value) js.Value {
		return js.Bool(b.this(this).HasClass(rt.ToString(js.Arg(a, 0))))
	})
	m("item", 1, func(this js.Value, a []js.Value) js.Value {
		if _, l := get(this); true {
			if i := rt.ToInt(js.Arg(a, 0)); i >= 0 && i < len(l) {
				return js.Str(l[i])
			}
		}
		return js.Null
	})
	m("toString", 0, func(this js.Value, _ []js.Value) js.Value { return js.Str(b.this(this).Get("class")) })
	m("_list", 0, func(this js.Value, _ []js.Value) js.Value { _, l := get(this); return rt.StringArray(l).Value() })
	p.Accessor(rt, "length", func(_ *js.Runtime, this js.Value) js.Value { _, l := get(this); return js.Int(len(l)) }, nil)
	b.prop(p, "value", func(n *dom.Node) js.Value { return js.Str(n.Get("class")) }, func(n *dom.Node, v js.Value) { n.SetAttr("class", rt.ToString(v)) })
	b.prop(b.protos["Element"], "classList", func(n *dom.Node) js.Value {
		d := b.data(n)
		if v, ok := d.aux["classList"]; ok {
			return v
		}
		o := rt.NewObject(b.protos["DOMTokenList"])
		o.SetData(n)
		b.cache(d, "classList", o.Value())
		return o.Value()
	}, func(n *dom.Node, v js.Value) { n.SetAttr("class", rt.ToString(v)) })
}

// ---- geometry

func (b *Bindings) box(n *dom.Node) (*layout.Tree, *layout.Box) {
	t := b.Host.Layout()
	if t == nil {
		return nil, nil
	}
	return t, t.Boxes[n]
}

func (b *Bindings) isPage(n *dom.Node) bool {
	return n == b.Doc.DocumentElement() || n == b.Doc.Body() && b.Doc.Quirks
}

func offsetParent(n *dom.Node) *dom.Node {
	s, _ := n.Style.(*css.Style)
	if s == nil || s.Position == "fixed" || n.Tag == "body" || n.Tag == "html" {
		return nil
	}
	for p := n.ParentElement(); p != nil; p = p.ParentElement() {
		if ps, _ := p.Style.(*css.Style); p.Tag == "body" || ps != nil && ps.Position != "static" ||
			s.Position == "static" && (p.Tag == "td" || p.Tag == "th" || p.Tag == "table") {
			return p
		}
	}
	return nil
}

func (b *Bindings) geometry(p *js.Object) {
	rt := b.RT
	number := func(name string, f func(n *dom.Node) float64) {
		b.prop(p, name, func(n *dom.Node) js.Value { return js.Number(f(n)) }, nil)
	}
	rect := func(x, y, w, h float64) js.Value {
		return rt.Construct(rt.Global.Get(rt, "DOMRect"), js.Number(x), js.Number(y), js.Number(w), js.Number(h))
	}
	b.method(p, "getBoundingClientRect", 0, func(n *dom.Node, _ []js.Value) js.Value {
		l := b.Host.Rects(n)
		if len(l) == 0 {
			return rect(0, 0, 0, 0)
		}
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, r := range l {
			x0, y0, x1, y1 = math.Min(x0, r.X), math.Min(y0, r.Y), math.Max(x1, r.X+r.W), math.Max(y1, r.Y+r.H)
		}
		return rect(x0, y0, x1-x0, y1-y0)
	})
	b.method(p, "getClientRects", 0, func(n *dom.Node, _ []js.Value) js.Value {
		var out []js.Value
		for _, r := range b.Host.Rects(n) {
			out = append(out, rect(r.X, r.Y, r.W, r.H))
		}
		return rt.NewArray(out).Value()
	})
	// size returns the untransformed border box.
	size := func(n *dom.Node) (w, h float64) {
		_, x := b.box(n)
		switch {
		case x == nil:
		case x.Kind == layout.Inline:
			for i, r := range b.Host.Rects(n) {
				if i == 0 {
					w = r.W
				}
				w, h = math.Max(w, r.W), h+r.H
			}
		default:
			w, h = x.W, x.H
		}
		return
	}
	number("offsetWidth", func(n *dom.Node) float64 { w, _ := size(n); return math.Round(w) })
	number("offsetHeight", func(n *dom.Node) float64 { _, h := size(n); return math.Round(h) })
	offset := func(n *dom.Node) (x, y float64) {
		t, bx := b.box(n)
		if bx == nil {
			return
		}
		x, y = t.Origin(bx)
		if o := offsetParent(n); o != nil && o.Tag != "body" {
			if ob := t.Boxes[o]; ob != nil {
				ox, oy := t.Origin(ob)
				x, y = x-ox-ob.Border[3], y-oy-ob.Border[0]
				if ob.Scrolls() {
					x, y = x+o.ScrollX, y+o.ScrollY
				}
			}
		}
		return
	}
	number("offsetLeft", func(n *dom.Node) float64 { x, _ := offset(n); return math.Round(x) })
	number("offsetTop", func(n *dom.Node) float64 { _, y := offset(n); return math.Round(y) })
	b.prop(p, "offsetParent", func(n *dom.Node) js.Value {
		if _, x := b.box(n); x == nil {
			return js.Null
		}
		return b.wrap(offsetParent(n))
	}, nil)
	client := func(n *dom.Node, axis int) float64 {
		t, x := b.box(n)
		if t != nil && b.isPage(n) {
			return []float64{t.Env.ViewW, t.Env.ViewH}[axis]
		}
		if x == nil || x.Kind == layout.Inline {
			return 0
		}
		if axis == 0 {
			return math.Round(x.W - x.Border[1] - x.Border[3])
		}
		return math.Round(x.H - x.Border[0] - x.Border[2])
	}
	number("clientWidth", func(n *dom.Node) float64 { return client(n, 0) })
	number("clientHeight", func(n *dom.Node) float64 { return client(n, 1) })
	border := func(i int) func(*dom.Node) float64 {
		return func(n *dom.Node) float64 {
			if _, x := b.box(n); x != nil {
				return x.Border[i]
			}
			return 0
		}
	}
	number("clientLeft", border(3))
	number("clientTop", border(0))
	number("scrollWidth", func(n *dom.Node) float64 {
		t, x := b.box(n)
		if t != nil && b.isPage(n) {
			return math.Round(math.Max(t.W, t.Env.ViewW))
		}
		if x == nil {
			return 0
		}
		return math.Round(math.Max(x.ScrollW, client(n, 0)))
	})
	number("scrollHeight", func(n *dom.Node) float64 {
		t, x := b.box(n)
		if t != nil && b.isPage(n) {
			return math.Round(math.Max(t.H, t.Env.ViewH))
		}
		if x == nil {
			return 0
		}
		return math.Round(math.Max(x.ScrollH, client(n, 1)))
	})
	at := func(n *dom.Node) *dom.Node {
		if b.isPage(n) {
			return nil
		}
		return n
	}
	b.prop(p, "scrollLeft", func(n *dom.Node) js.Value { x, _ := b.Host.Scroll(at(n)); return js.Number(x) }, func(n *dom.Node, v js.Value) {
		_, y := b.Host.Scroll(at(n))
		b.Host.ScrollTo(at(n), rt.ToNumber(v), y)
	})
	b.prop(p, "scrollTop", func(n *dom.Node) js.Value { _, y := b.Host.Scroll(at(n)); return js.Number(y) }, func(n *dom.Node, v js.Value) {
		x, _ := b.Host.Scroll(at(n))
		b.Host.ScrollTo(at(n), x, rt.ToNumber(v))
	})
	b.method(p, "scrollTo", 2, func(n *dom.Node, a []js.Value) js.Value { b.scroll(at(n), a, false); return js.Undefined })
	b.method(p, "scroll", 2, func(n *dom.Node, a []js.Value) js.Value { b.scroll(at(n), a, false); return js.Undefined })
	b.method(p, "scrollBy", 2, func(n *dom.Node, a []js.Value) js.Value { b.scroll(at(n), a, true); return js.Undefined })
	b.method(p, "scrollIntoView", 0, func(n *dom.Node, a []js.Value) js.Value {
		block := "start"
		if o := js.Arg(a, 0).Object(); o != nil {
			if v := o.Get(rt, "block"); v.IsString() {
				block = rt.ToString(v)
			}
		} else if len(a) > 0 && !a[0].Truthy() {
			block = "end"
		}
		b.Host.ScrollIntoView(n, block)
		return js.Undefined
	})
}

// scroll implements scrollTo and scrollBy. Smooth scrolling is immediate.
func (b *Bindings) scroll(n *dom.Node, a []js.Value, relative bool) {
	x, y := b.Host.Scroll(n)
	bx, by := 0.0, 0.0
	if relative {
		bx, by = x, y
	}
	num := func(v js.Value, base, def float64) float64 {
		if v.IsUndefined() {
			return def
		}
		if f := b.RT.ToNumber(v); f-f == 0 {
			return base + f
		}
		return base
	}
	if o := js.Arg(a, 0).Object(); o != nil {
		x, y = num(o.Get(b.RT, "left"), bx, x), num(o.Get(b.RT, "top"), by, y)
	} else {
		x, y = num(js.Arg(a, 0), bx, x), num(js.Arg(a, 1), by, y)
	}
	b.Host.ScrollTo(n, x, y)
}
