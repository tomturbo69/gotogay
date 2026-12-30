package webapi

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/js"
	"gotogay/layout"
)

// Classes of elements without properties of their own, or with properties
// that are only mirrored attributes.
var elementClasses = []struct{ class, tags, strs, bools, nums, urls string }{
	{"HTMLHtmlElement", "html", "", "", "", ""},
	{"HTMLHeadElement", "head", "", "", "", ""},
	{"HTMLBodyElement", "body", "", "", "", ""},
	{"HTMLTitleElement", "title", "", "", "", ""},
	{"HTMLBaseElement", "base", "target", "", "", "href"},
	{"HTMLMetaElement", "meta", "name content httpEquiv=http-equiv", "", "", ""},
	{"HTMLLinkElement", "link", "rel media type as", "disabled", "", "href"},
	{"HTMLStyleElement", "style", "media type", "disabled", "", ""},
	{"HTMLScriptElement", "script", "type charset integrity", "async defer noModule", "", "src"},
	{"HTMLTemplateElement", "template", "", "", "", ""},
	{"HTMLDivElement", "div", "align", "", "", ""},
	{"HTMLSpanElement", "span", "", "", "", ""},
	{"HTMLParagraphElement", "p", "align", "", "", ""},
	{"HTMLHeadingElement", "h1 h2 h3 h4 h5 h6", "align", "", "", ""},
	{"HTMLPreElement", "pre listing", "", "", "", ""},
	{"HTMLQuoteElement", "blockquote q", "cite", "", "", ""},
	{"HTMLHRElement", "hr", "", "", "", ""},
	{"HTMLBRElement", "br", "", "", "", ""},
	{"HTMLUListElement", "ul", "type", "", "", ""},
	{"HTMLOListElement", "ol", "type", "reversed", "start:1", ""},
	{"HTMLLIElement", "li", "", "", "value:0", ""},
	{"HTMLDListElement", "dl", "", "", "", ""},
	{"HTMLAnchorElement", "a", "target rel download hreflang type", "", "", ""},
	{"HTMLAreaElement", "area", "alt coords shape target", "", "", ""},
	{"HTMLImageElement", "img", "alt srcset sizes loading decoding useMap", "isMap", "", "src"},
	{"HTMLTableElement", "table", "", "", "", ""},
	{"HTMLTableSectionElement", "thead tbody tfoot", "", "", "", ""},
	{"HTMLTableRowElement", "tr", "", "", "", ""},
	{"HTMLTableCellElement", "td th", "headers scope", "", "colSpan:1 rowSpan:1", ""},
	{"HTMLTableCaptionElement", "caption", "", "", "", ""},
	{"HTMLTableColElement", "col colgroup", "", "", "span:1", ""},
	{"HTMLFormElement", "form", "name target acceptCharset=accept-charset enctype autocomplete", "noValidate", "", ""},
	{"HTMLInputElement", "input", "name placeholder min max step pattern accept autocomplete alt formAction", "disabled readOnly required multiple autofocus", "maxLength:-1 minLength:-1 size:20", "src"},
	{"HTMLTextAreaElement", "textarea", "name placeholder wrap autocomplete", "disabled readOnly required autofocus", "rows:2 cols:20 maxLength:-1 minLength:-1", ""},
	{"HTMLSelectElement", "select", "name autocomplete", "disabled required multiple autofocus", "size:0", ""},
	{"HTMLOptionElement", "option", "", "disabled", "", ""},
	{"HTMLOptGroupElement", "optgroup", "label", "disabled", "", ""},
	{"HTMLButtonElement", "button", "name value", "disabled autofocus", "", ""},
	{"HTMLLabelElement", "label", "htmlFor=for", "", "", ""},
	{"HTMLFieldSetElement", "fieldset", "name", "disabled", "", ""},
	{"HTMLLegendElement", "legend", "", "", "", ""},
	{"HTMLOutputElement", "output", "name", "", "", ""},
	{"HTMLProgressElement", "progress", "", "", "max:1 value:0", ""},
	{"HTMLMeterElement", "meter", "", "", "value:0 min:0 max:1 low:0 high:1 optimum:0", ""},
	{"HTMLDetailsElement", "details", "", "open", "", ""},
	{"HTMLDialogElement", "dialog", "", "open", "", ""},
	{"HTMLIFrameElement", "iframe", "name width height", "", "", "src"},
	{"HTMLCanvasElement", "canvas", "", "", "width:300 height:150", ""},
	{"HTMLVideoElement", "video", "", "controls autoplay loop muted", "width:0 height:0", "src"},
	{"HTMLAudioElement", "audio", "", "controls autoplay loop muted", "", "src"},
	{"HTMLSourceElement", "source", "type srcset media sizes", "", "", "src"},
}

var plainTags = `abbr address article aside b bdi bdo cite code dd dfn dt em figcaption figure footer header hgroup i kbd main mark nav noscript
rp rt ruby s samp section small strong sub summary sup u var wbr center tt big strike search acronym nobr`

func (b *Bindings) elements() {
	rt := b.RT
	he := b.class("HTMLElement", "Element", nil)
	b.class("SVGElement", "Element", nil)
	b.class("HTMLUnknownElement", "HTMLElement", nil)
	for _, t := range strings.Fields(plainTags) {
		b.tags[t] = "HTMLElement"
	}
	b.reflect(he, "title", "lang", "dir", "accessKey", "nonce")
	b.reflectBool(he, "hidden", "inert")
	b.handlers(b.protos["Element"], globalHandlers...)
	b.prop(he, "tabIndex", func(n *dom.Node) js.Value {
		def := -1.0
		if Focusable(n) {
			def = 0
		}
		return js.Number(num(n.Get("tabindex"), def))
	}, func(n *dom.Node, v js.Value) { n.SetAttr("tabindex", rt.ToString(js.Int(rt.ToInt(v)))) })
	b.prop(he, "draggable", func(n *dom.Node) js.Value { return js.Bool(n.Get("draggable") == "true") }, func(n *dom.Node, v js.Value) { n.SetAttr("draggable", rt.ToString(js.Bool(v.Truthy()))) })
	b.prop(he, "contentEditable", func(*dom.Node) js.Value { return js.Str("inherit") }, func(n *dom.Node, v js.Value) { n.SetAttr("contenteditable", rt.ToString(v)) })
	b.prop(he, "isContentEditable", func(*dom.Node) js.Value { return js.Bool(false) }, nil)
	b.prop(he, "innerText", func(n *dom.Node) js.Value { return js.Str(b.innerText(n)) }, func(n *dom.Node, v js.Value) {
		n.RemoveChildren()
		for i, l := range strings.Split(rt.ToString(v), "\n") {
			if i > 0 {
				n.Append(n.Doc.NewElement("br"))
			}
			if l != "" {
				n.Append(n.Doc.NewText(l))
			}
		}
	})
	b.method(he, "click", 0, func(n *dom.Node, _ []js.Value) js.Value { b.Click(n, nil); return js.Undefined })
	for _, p := range []*js.Object{he, b.protos["SVGElement"]} {
		b.method(p, "focus", 0, func(n *dom.Node, _ []js.Value) js.Value {
			if Focusable(n) || n.Has("tabindex") {
				b.Host.Focus(n)
			}
			return js.Undefined
		})
		b.method(p, "blur", 0, func(n *dom.Node, _ []js.Value) js.Value {
			if b.Host.Active() == n {
				b.Host.Focus(nil)
			}
			return js.Undefined
		})
	}
	media := b.class("HTMLMediaElement", "HTMLElement", nil)
	_ = media
	for _, c := range elementClasses {
		p := b.class(c.class, "HTMLElement", nil)
		for _, t := range strings.Fields(c.tags) {
			b.tags[t] = c.class
		}
		b.reflect(p, strings.Fields(c.strs)...)
		b.reflectBool(p, strings.Fields(c.bools)...)
		b.reflectNum(p, strings.Fields(c.nums)...)
		b.reflectURL(p, strings.Fields(c.urls)...)
	}
	b.handlers(b.protos["HTMLBodyElement"], "hashchange", "popstate", "beforeunload", "unload", "message", "storage")

	b.prop(b.protos["HTMLTemplateElement"], "content", func(n *dom.Node) js.Value { return b.wrap(n.TemplateContent) }, nil)
	b.prop(b.protos["HTMLScriptElement"], "text", func(n *dom.Node) js.Value { return js.Str(n.Text()) }, func(n *dom.Node, v js.Value) { n.SetText(rt.ToString(v)) })
	b.method(b.protos["HTMLCanvasElement"], "getContext", 1, func(*dom.Node, []js.Value) js.Value { return js.Null })
	b.prop(b.protos["HTMLTableCellElement"], "cellIndex", func(n *dom.Node) js.Value {
		i := 0
		for p := n.PrevElement(); p != nil; p = p.PrevElement() {
			i++
		}
		return js.Int(i)
	}, nil)

	img := b.protos["HTMLImageElement"]
	b.prop(img, "naturalWidth", func(n *dom.Node) js.Value { w, _, _ := b.Host.Image(n); return js.Int(w) }, nil)
	b.prop(img, "naturalHeight", func(n *dom.Node) js.Value { _, h, _ := b.Host.Image(n); return js.Int(h) }, nil)
	b.prop(img, "complete", func(n *dom.Node) js.Value { _, _, c := b.Host.Image(n); return js.Bool(c) }, nil)
	b.prop(img, "currentSrc", func(n *dom.Node) js.Value { return js.Str(css.ResolveURL(b.base(n), n.Get("src"))) }, nil)
	for i, name := range []string{"width", "height"} {
		b.prop(img, name, func(n *dom.Node) js.Value {
			if _, x := b.box(n); x != nil {
				return js.Number([]float64{x.ContentW(), x.ContentH()}[i])
			}
			w, h, _ := b.Host.Image(n)
			return js.Number(num(n.Get(name), float64([]int{w, h}[i])))
		}, func(n *dom.Node, v js.Value) { n.SetAttr(name, rt.ToString(js.Int(rt.ToInt(v)))) })
	}
	b.controls()
}

// Focusable reports whether an element takes the focus by default.
func Focusable(n *dom.Node) bool {
	switch n.Tag {
	case "a", "area":
		return n.Has("href")
	case "input":
		return n.InputType() != "hidden" && !css.Disabled(n)
	case "button", "select", "textarea":
		return !css.Disabled(n)
	case "summary":
		return n.Parent != nil && n.Parent.Tag == "details"
	}
	return n.Has("tabindex")
}

// Click dispatches a click event and performs the default action.
func (b *Bindings) Click(n *dom.Node, init map[string]js.Value) {
	if css.Disabled(n) {
		return
	}
	if init == nil {
		init = map[string]js.Value{}
	}
	init["view"] = b.RT.Global.Value()
	e := b.NewEvent("PointerEvent", "click", init)
	e.Bubbles, e.Cancelable, e.Composed = true, true, true
	b.Host.Click(n, func() bool { return b.Fire(n, e) })
}

func (b *Bindings) innerText(n *dom.Node) string {
	if s, _ := n.Style.(*css.Style); s == nil || s.Display == "none" || !n.Connected() {
		return n.Text()
	}
	b.Host.ComputedStyle(n)
	var out strings.Builder
	space := false // pending white space
	line := func(k int) {
		s := out.String()
		if s == "" {
			return
		}
		have := len(s) - len(strings.TrimRight(s, "\n"))
		for ; have < k; have++ {
			out.WriteByte('\n')
		}
		space = false
	}
	var walk func(n *dom.Node, pre bool)
	walk = func(n *dom.Node, pre bool) {
		if n.Type == dom.TextNode {
			if pre {
				out.WriteString(n.Data)
				return
			}
			for _, c := range n.Data {
				if unicode.IsSpace(c) && c != '\u00a0' {
					space = true
					continue
				}
				if s := out.String(); space && s != "" && s[len(s)-1] != '\n' {
					out.WriteByte(' ')
				}
				space = false
				out.WriteRune(c)
			}
			return
		}
		s, _ := n.Style.(*css.Style)
		if n.Type != dom.ElementNode || s == nil || s.Display == "none" || s.Visibility != "visible" {
			return
		}
		if n.Tag == "br" {
			out.WriteByte('\n')
			space = false
			return
		}
		block := 0
		switch s.Display {
		case "block", "flex", "grid", "list-item", "table", "table-row", "flow-root", "table-caption":
			block = 1
			if n.Tag == "p" {
				block = 2
			}
		}
		line(block)
		for c := n.FirstChild; c != nil; c = c.Next {
			walk(c, strings.HasPrefix(s.WhiteSpace, "pre") && s.WhiteSpace != "pre-line")
		}
		if s.Display == "table-cell" && n.NextElement() != nil {
			out.WriteByte('\t')
			space = false
		}
		line(block)
	}
	for c := n.FirstChild; c != nil; c = c.Next {
		walk(c, false)
	}
	return strings.Trim(out.String(), "\n")
}

func (b *Bindings) controls() {
	rt := b.RT
	in, ta, sel, opt, form := b.protos["HTMLInputElement"], b.protos["HTMLTextAreaElement"], b.protos["HTMLSelectElement"], b.protos["HTMLOptionElement"], b.protos["HTMLFormElement"]
	for _, p := range []*js.Object{in, ta, sel, b.protos["HTMLButtonElement"], b.protos["HTMLFieldSetElement"], b.protos["HTMLOutputElement"]} {
		b.prop(p, "form", func(n *dom.Node) js.Value { return b.wrap(n.Form()) }, nil)
		b.prop(p, "labels", func(n *dom.Node) js.Value {
			return b.static(b.Doc.FindAll(func(l *dom.Node) bool { return l.Tag == "label" && Labelled(l) == n }))
		}, nil)
		b.prop(p, "willValidate", func(n *dom.Node) js.Value { return js.Bool(n.Control != nil && !css.Disabled(n)) }, nil)
		check := func(n *dom.Node, _ []js.Value) js.Value { return js.Bool(b.Check(n)) }
		b.method(p, "checkValidity", 0, check)
		b.method(p, "reportValidity", 0, check)
		b.method(p, "setCustomValidity", 1, func(n *dom.Node, a []js.Value) js.Value {
			b.cache(b.data(n), "validity", js.Str(rt.ToString(js.Arg(a, 0))))
			return js.Undefined
		})
		custom := func(n *dom.Node) string {
			if v, ok := b.data(n).aux["validity"]; ok {
				return rt.ToString(v)
			}
			return ""
		}
		b.prop(p, "validationMessage", func(n *dom.Node) js.Value {
			if s := custom(n); s != "" || css.Valid(n) {
				return js.Str(s)
			}
			return js.Str("The value is not valid.")
		}, nil)
		b.prop(p, "validity", func(n *dom.Node) js.Value {
			o := rt.Object()
			ok := css.Valid(n)
			o.Set(rt, "valid", js.Bool(ok && custom(n) == ""))
			o.Set(rt, "customError", js.Bool(custom(n) != ""))
			missing := !ok && n.Has("required") && n.Control != nil && (n.Control.Value == "" || n.InputType() == "checkbox" || n.InputType() == "radio")
			o.Set(rt, "valueMissing", js.Bool(missing))
			o.Set(rt, "typeMismatch", js.Bool(!ok && !missing))
			return o.Value()
		}, nil)
	}
	value := func(n *dom.Node) js.Value {
		if n.Control == nil {
			return js.Str("")
		}
		if t := n.InputType(); n.Tag == "input" && (t == "checkbox" || t == "radio") && !n.Has("value") {
			return js.Str("on")
		}
		return js.Str(n.Control.Value)
	}
	setValue := func(n *dom.Node, v js.Value) {
		s := ""
		if v != js.Null {
			s = rt.ToString(v)
		}
		if n.Tag == "input" {
			switch n.InputType() {
			case "hidden", "submit", "button", "reset", "checkbox", "radio":
				n.SetAttr("value", s)
				return
			}
		}
		n.SetValue(s)
	}
	for _, p := range []*js.Object{in, ta, sel} {
		b.prop(p, "value", value, setValue)
	}
	b.prop(in, "type", func(n *dom.Node) js.Value { return js.Str(n.InputType()) }, func(n *dom.Node, v js.Value) { n.SetAttr("type", rt.ToString(v)) })
	b.prop(ta, "type", func(*dom.Node) js.Value { return js.Str("textarea") }, nil)
	b.prop(sel, "type", func(n *dom.Node) js.Value {
		if n.Has("multiple") {
			return js.Str("select-multiple")
		}
		return js.Str("select-one")
	}, nil)
	b.prop(b.protos["HTMLButtonElement"], "type", func(n *dom.Node) js.Value { return js.Str(ButtonType(n)) }, func(n *dom.Node, v js.Value) { n.SetAttr("type", rt.ToString(v)) })
	b.prop(in, "defaultValue", func(n *dom.Node) js.Value { return js.Str(n.Get("value")) }, func(n *dom.Node, v js.Value) { n.SetAttr("value", rt.ToString(v)) })
	b.prop(ta, "defaultValue", func(n *dom.Node) js.Value { return js.Str(n.Text()) }, func(n *dom.Node, v js.Value) { n.SetText(rt.ToString(v)) })
	b.prop(in, "defaultChecked", func(n *dom.Node) js.Value { return js.Bool(n.Has("checked")) }, func(n *dom.Node, v js.Value) { setBool(n, "checked", v.Truthy()) })
	b.prop(in, "checked", func(n *dom.Node) js.Value { return js.Bool(n.Control.Checked) }, func(n *dom.Node, v js.Value) { n.SetChecked(v.Truthy()) })
	b.prop(in, "indeterminate", func(*dom.Node) js.Value { return js.Bool(false) }, func(*dom.Node, js.Value) {})
	b.prop(in, "files", func(*dom.Node) js.Value { return js.Null }, nil)
	b.prop(in, "valueAsNumber", func(n *dom.Node) js.Value { return js.Number(rt.ToNumber(orNaN(n.Control.Value))) }, func(n *dom.Node, v js.Value) { n.SetValue(rt.ToString(v)) })
	b.prop(ta, "textLength", func(n *dom.Node) js.Value { return js.Int(js.Len(n.Control.Value)) }, nil)
	for _, p := range []*js.Object{in, ta} {
		// Offsets are exposed in UTF-16 units but stored in runes.
		units := func(n *dom.Node, runes int) int {
			s := n.Control.Value
			for i := range s {
				if runes == 0 {
					return js.Len(s[:i])
				}
				runes--
			}
			return js.Len(s)
		}
		runes := func(n *dom.Node, units int) int {
			c := 0
			for _, r := range n.Control.Value {
				if units <= 0 {
					break
				}
				units--
				if r > 0xffff {
					units--
				}
				c++
			}
			return c
		}
		b.prop(p, "selectionStart", func(n *dom.Node) js.Value {
			return js.Int(units(n, min(n.Control.SelStart, n.Control.SelEnd)))
		}, func(n *dom.Node, v js.Value) {
			n.Control.SelStart = runes(n, rt.ToInt(v))
			b.Host.RequestFrame()
		})
		b.prop(p, "selectionEnd", func(n *dom.Node) js.Value {
			return js.Int(units(n, max(n.Control.SelStart, n.Control.SelEnd)))
		}, func(n *dom.Node, v js.Value) {
			n.Control.SelEnd = runes(n, rt.ToInt(v))
			b.Host.RequestFrame()
		})
		b.prop(p, "selectionDirection", func(n *dom.Node) js.Value {
			if n.Control.SelEnd < n.Control.SelStart {
				return js.Str("backward")
			}
			return js.Str("forward")
		}, nil)
		b.method(p, "setSelectionRange", 2, func(n *dom.Node, a []js.Value) js.Value {
			n.Control.SelStart, n.Control.SelEnd = runes(n, rt.ToInt(js.Arg(a, 0))), runes(n, rt.ToInt(js.Arg(a, 1)))
			b.Host.RequestFrame()
			return js.Undefined
		})
		b.method(p, "setRangeText", 1, func(n *dom.Node, a []js.Value) js.Value {
			r := []rune(n.Control.Value)
			s, e := min(n.Control.SelStart, n.Control.SelEnd), max(n.Control.SelStart, n.Control.SelEnd)
			if len(a) > 2 {
				s, e = runes(n, rt.ToInt(a[1])), runes(n, rt.ToInt(a[2]))
			}
			s, e = min(s, len(r)), max(min(s, len(r)), min(e, len(r)))
			n.SetValue(string(r[:s]) + rt.ToString(js.Arg(a, 0)) + string(r[e:]))
			return js.Undefined
		})
		b.method(p, "select", 0, func(n *dom.Node, _ []js.Value) js.Value {
			n.Control.SelStart, n.Control.SelEnd = 0, utf8.RuneCountInString(n.Control.Value)
			b.Host.Focus(n)
			b.Host.RequestFrame()
			return js.Undefined
		})
	}
	step := func(dir float64) func(n *dom.Node, a []js.Value) js.Value {
		return func(n *dom.Node, a []js.Value) js.Value {
			k := 1.0
			if len(a) > 0 {
				k = rt.ToNumber(a[0])
			}
			n.SetValue(rt.ToString(js.Number(num(n.Control.Value, 0) + dir*k*num(n.Get("step"), 1))))
			return js.Undefined
		}
	}
	b.method(in, "stepUp", 0, step(1))
	b.method(in, "stepDown", 0, step(-1))

	options := func(n *dom.Node) js.Value { return b.live(n, "HTMLOptionsCollection", "options", n.Options) }
	b.prop(sel, "options", options, nil)
	b.prop(sel, "length", func(n *dom.Node) js.Value { return js.Int(len(n.Options())) }, nil)
	b.prop(sel, "selectedOptions", func(n *dom.Node) js.Value {
		if o := n.Control.Selected; o != nil {
			return b.static([]*dom.Node{o})
		}
		return b.static(nil)
	}, nil)
	b.prop(sel, "selectedIndex", func(n *dom.Node) js.Value { return js.Int(slices.Index(n.Options(), n.Control.Selected)) }, func(n *dom.Node, v js.Value) {
		if i, l := rt.ToInt(v), n.Options(); i >= 0 && i < len(l) {
			n.Select(l[i])
		} else {
			n.Select(nil)
		}
	})
	b.method(sel, "item", 1, func(n *dom.Node, a []js.Value) js.Value {
		if i, l := rt.ToInt(js.Arg(a, 0)), n.Options(); i >= 0 && i < len(l) {
			return b.wrap(l[i])
		}
		return js.Null
	})
	b.method(sel, "add", 2, func(n *dom.Node, a []js.Value) js.Value {
		ref := b.node(js.Arg(a, 1))
		if v := js.Arg(a, 1); v.IsNumber() {
			if i, l := rt.ToInt(v), n.Options(); i >= 0 && i < len(l) {
				ref = l[i]
			}
		}
		p := n
		if ref != nil {
			p = ref.Parent
		}
		b.insert(p, b.needNode(a, 0, "add"), ref)
		return js.Undefined
	})
	b.method(sel, "remove", 1, func(n *dom.Node, a []js.Value) js.Value {
		if len(a) == 0 {
			n.Remove()
		} else if i, l := rt.ToInt(a[0]), n.Options(); i >= 0 && i < len(l) {
			l[i].Remove()
		}
		return js.Undefined
	})
	owner := func(n *dom.Node) *dom.Node { return n.Closest("select") }
	b.prop(opt, "value", func(n *dom.Node) js.Value { return js.Str(dom.OptionValue(n)) }, func(n *dom.Node, v js.Value) { n.SetAttr("value", rt.ToString(v)) })
	b.prop(opt, "text", func(n *dom.Node) js.Value { return js.Str(strings.Join(strings.Fields(n.Text()), " ")) }, func(n *dom.Node, v js.Value) { n.SetText(rt.ToString(v)) })
	b.prop(opt, "label", func(n *dom.Node) js.Value { return js.Str(layout.OptionLabel(n)) }, func(n *dom.Node, v js.Value) { n.SetAttr("label", rt.ToString(v)) })
	b.prop(opt, "index", func(n *dom.Node) js.Value {
		if s := owner(n); s != nil {
			return js.Int(slices.Index(s.Options(), n))
		}
		return js.Int(0)
	}, nil)
	b.prop(opt, "defaultSelected", func(n *dom.Node) js.Value { return js.Bool(n.Has("selected")) }, func(n *dom.Node, v js.Value) { setBool(n, "selected", v.Truthy()) })
	b.prop(opt, "selected", func(n *dom.Node) js.Value {
		if s := owner(n); s != nil {
			return js.Bool(s.Control.Selected == n)
		}
		return js.Bool(n.Has("selected"))
	}, func(n *dom.Node, v js.Value) {
		s := owner(n)
		switch {
		case s == nil:
			setBool(n, "selected", v.Truthy())
		case v.Truthy():
			s.Select(n)
		case s.Control.Selected == n:
			s.Select(nil)
			s.SyncControl()
		}
	})

	b.prop(form, "elements", func(n *dom.Node) js.Value { return b.live(n, "HTMLCollection", "elements", n.Controls) }, nil)
	b.prop(form, "length", func(n *dom.Node) js.Value { return js.Int(len(n.Controls())) }, nil)
	b.prop(form, "action", func(n *dom.Node) js.Value { return js.Str(css.ResolveURL(b.base(n), n.Get("action"))) }, func(n *dom.Node, v js.Value) { n.SetAttr("action", rt.ToString(v)) })
	b.prop(form, "method", func(n *dom.Node) js.Value {
		if m := strings.ToLower(n.Get("method")); m == "post" || m == "dialog" {
			return js.Str(m)
		}
		return js.Str("get")
	}, func(n *dom.Node, v js.Value) { n.SetAttr("method", rt.ToString(v)) })
	b.method(form, "submit", 0, func(n *dom.Node, _ []js.Value) js.Value { b.Host.Submit(n, nil, false); return js.Undefined })
	b.method(form, "requestSubmit", 0, func(n *dom.Node, a []js.Value) js.Value {
		b.Host.Submit(n, b.node(js.Arg(a, 0)), true)
		return js.Undefined
	})
	b.method(form, "reset", 0, func(n *dom.Node, _ []js.Value) js.Value { b.Reset(n); return js.Undefined })
	valid := func(n *dom.Node, _ []js.Value) js.Value { return js.Bool(b.CheckForm(n) == nil) }
	b.method(form, "checkValidity", 0, valid)
	b.method(form, "reportValidity", 0, valid)
	b.prop(b.protos["HTMLFieldSetElement"], "elements", func(n *dom.Node) js.Value {
		return b.live(n, "HTMLCollection", "elements", func() []*dom.Node {
			return descendants(n, func(c *dom.Node) bool { return c.Control != nil && c.Tag != "option" || c.Tag == "button" })
		})
	}, nil)
	b.prop(b.protos["HTMLLabelElement"], "control", func(n *dom.Node) js.Value { return b.wrap(Labelled(n)) }, nil)
	b.prop(b.protos["HTMLOutputElement"], "value", func(n *dom.Node) js.Value { return js.Str(n.Text()) }, func(n *dom.Node, v js.Value) { n.SetText(rt.ToString(v)) })
	b.nativeFn("entries", 2, func(a []js.Value) js.Value {
		var out []js.Value
		for _, e := range b.needNode(a, 0, "FormData").Entries(b.node(js.Arg(a, 1))) {
			out = append(out, rt.StringArray(e[:]).Value())
		}
		return rt.NewArray(out).Value()
	})
}

func orNaN(s string) js.Value {
	if strings.TrimSpace(s) == "" {
		return js.Undefined
	}
	return js.Str(s)
}

// ButtonType returns submit, reset or button.
func ButtonType(n *dom.Node) string {
	if t := strings.ToLower(n.Get("type")); t == "reset" || t == "button" {
		return t
	}
	return "submit"
}

// Labelled returns the control a label refers to.
func Labelled(l *dom.Node) *dom.Node {
	ok := func(n *dom.Node) bool {
		switch n.Tag {
		case "input":
			return n.InputType() != "hidden"
		case "button", "select", "textarea", "meter", "progress", "output":
			return true
		}
		return false
	}
	if id, has := l.Attr("for"); has {
		if n := l.Root().ByID(id); n != nil && ok(n) {
			return n
		}
		return nil
	}
	return l.Find(ok)
}

// Check validates a control, firing an invalid event if necessary.
func (b *Bindings) Check(n *dom.Node) bool {
	if v, ok := b.data(n).aux["validity"]; css.Valid(n) && (!ok || !v.Truthy()) {
		return true
	}
	e := b.NewEvent("Event", "invalid", nil)
	e.Cancelable = true
	b.Fire(n, e)
	return false
}

// CheckForm returns the first invalid control of a form.
func (b *Bindings) CheckForm(f *dom.Node) *dom.Node {
	var bad *dom.Node
	for _, c := range f.Controls() {
		if c.Control != nil && !b.Check(c) && bad == nil {
			bad = c
		}
	}
	return bad
}

// Reset fires a reset event and restores the form's initial values.
func (b *Bindings) Reset(f *dom.Node) {
	e := b.NewEvent("Event", "reset", nil)
	e.Bubbles, e.Cancelable = true, true
	if b.Fire(f, e) {
		f.Reset()
	}
}
