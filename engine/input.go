package engine

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/js"
	"gotogay/layout"
	"gotogay/paint"
	"gotogay/platform"
	"gotogay/text"
	"gotogay/webapi"
)

// Handle processes an input event. Positions are in device pixels.
func (p *Page) Handle(e platform.Event) {
	x, y := e.X/p.view.scale, e.Y/p.view.scale
	p.mouseMods = [4]bool{e.Mods.Ctrl, e.Mods.Shift, e.Mods.Alt, e.Mods.Meta}
	if p.popup != nil && p.popupEvent(e) {
		return
	}
	switch e.Kind {
	case platform.MouseMove:
		p.mouseMove(x, y)
	case platform.MouseLeave:
		if p.buttons == 0 {
			p.setHover(nil)
		}
	case platform.MouseDown:
		p.mouseDown(x, y, e.Button, e.Mods)
	case platform.MouseUp:
		p.mouseUp(x, y, e.Button)
	case platform.Wheel:
		p.wheel(x, y, e)
	case platform.KeyDown:
		p.keyDown(e)
	case platform.KeyUp:
		p.api.Fire(p.keyTarget(), p.keyEvent("keyup", e))
	case platform.Text:
		if p.focus.TextControl() {
			p.insert(e.Text, "insertText")
		}
	case platform.Blur:
		if p.focus != nil {
			p.caretAt = time.Time{}
			p.paintDirty = true
		}
		p.api.Fire(nil, p.api.NewEvent("FocusEvent", "blur", nil))
	case platform.Focus:
		p.caretAt = time.Now()
		p.paintDirty = true
		p.api.Fire(nil, p.api.NewEvent("FocusEvent", "focus", nil))
	}
}

// hit returns what is at a position, bringing the painted frame up to date.
func (p *Page) hit(x, y float64) *paint.Hit {
	p.update()
	if p.paintDirty || p.frame.Hits == nil {
		p.paint()
	}
	return p.frame.HitTest(x*p.view.scale, y*p.view.scale)
}

func (p *Page) mouseInit(x, y float64, button int) map[string]js.Value {
	b := func(i int) js.Value { return js.Bool(p.mouseMods[i]) }
	return map[string]js.Value{"clientX": js.Number(x), "clientY": js.Number(y), "screenX": js.Number(x), "screenY": js.Number(y), "button": js.Int(button), "buttons": js.Int(p.buttons),
		"movementX": js.Number(x - p.mouse[0]), "movementY": js.Number(y - p.mouse[1]), "detail": js.Int(p.clicks),
		"ctrlKey": b(0), "shiftKey": b(1), "altKey": b(2), "metaKey": b(3), "view": p.api.RT.Global.Value()}
}

// pointer fires a pointer event and the matching mouse event.
func (p *Page) pointer(n *dom.Node, kind string, x, y float64, button int, bubbles bool, related *dom.Node) bool {
	if n == nil {
		return true
	}
	ok := true
	for _, c := range []string{"PointerEvent", "MouseEvent"} {
		init := p.mouseInit(x, y, button)
		init["relatedTarget"] = p.api.Wrap(related)
		typ := "mouse" + kind
		if c == "PointerEvent" {
			typ = "pointer" + kind
			init["pressure"] = js.Number(map[bool]float64{true: 0.5}[p.buttons != 0])
		} else if css.Disabled(n) {
			continue
		}
		e := p.api.NewEvent(c, typ, init)
		e.Bubbles, e.Cancelable, e.Composed = bubbles, bubbles, true
		ok = p.api.Fire(n, e) && ok
	}
	return ok
}

// setHover updates :hover and fires the enter and leave events.
func (p *Page) setHover(n *dom.Node) {
	old := p.hover
	if n == old {
		return
	}
	p.hover = n
	restyle := p.css.UsesHover
	for q := old; q != nil; q = q.Parent {
		if n == nil || !q.Contains(n) {
			q.Hover = false
			restyle = restyle || q.Control != nil || q.Tag == "button"
		}
	}
	for q := n; q != nil; q = q.Parent {
		if !q.Hover {
			q.Hover = true
			restyle = restyle || q.Control != nil || q.Tag == "button"
		}
	}
	if restyle {
		p.styleDirty = true
	}
	x, y := p.mouse[0], p.mouse[1]
	p.pointer(old, "out", x, y, 0, true, n)
	for q := old; q != nil && q.Type == dom.ElementNode; q = q.Parent {
		if n == nil || !q.Contains(n) {
			p.pointer(q, "leave", x, y, 0, false, n)
		}
	}
	p.pointer(n, "over", x, y, 0, true, old)
	var enter []*dom.Node
	for q := n; q != nil && q.Type == dom.ElementNode; q = q.Parent {
		if old == nil || !q.Contains(old) {
			enter = append(enter, q)
		}
	}
	for _, q := range slices.Backward(enter) {
		p.pointer(q, "enter", x, y, 0, false, old)
	}
}

func (p *Page) mouseMove(x, y float64) {
	if p.drag != nil {
		p.drag(x, y)
		if p.pressed == nil { // scroll bar
			return
		}
	}
	h := p.hit(x, y)
	var n *dom.Node
	if h != nil {
		n = h.Node
	}
	if p.bar(x, y) != nil {
		p.view.setCursor("default")
		if p.buttons == 0 {
			p.setHover(nil)
			return
		}
	}
	if c := p.api.Captured; c != nil {
		n = c
	} else if p.pressed != nil && h == nil {
		n = p.pressed
	}
	p.setHover(n)
	p.pointer(n, "move", x, y, 0, true, nil)
	p.mouse = [2]float64{x, y}
	if n != nil {
		p.updateCursor(h)
	}
}

func (p *Page) updateCursor(h *paint.Hit) {
	if h == nil {
		return
	}
	s, _ := h.Node.Style.(*css.Style)
	c := "default"
	if s != nil && s.Cursor != "auto" {
		c = s.Cursor
	} else if h.Text != nil && (s == nil || s.UserSelect != "none") {
		c = "text"
	}
	if h.Node.Tag == "label" && s != nil && s.Cursor == "auto" {
		c = "default"
	}
	p.view.setCursor(c)
}

// refreshHover recomputes the hovered element after scrolling or layout.
func (p *Page) refreshHover() {
	if p.hover != nil && p.buttons == 0 && p.view.inside {
		if h := p.frame.HitTest(p.mouse[0]*p.view.scale, p.mouse[1]*p.view.scale); h != nil && h.Node != p.hover {
			p.setHover(h.Node)
			p.updateCursor(h)
		}
	}
}

func (p *Page) bar(x, y float64) *paint.Bar {
	x, y = x*p.view.scale, y*p.view.scale
	for i := range p.frame.Bars {
		if b := &p.frame.Bars[i]; b.Track.Contains(x, y) {
			return b
		}
	}
	return nil
}

func (p *Page) mouseDown(x, y float64, button int, m platform.Mods) {
	if button > 2 { // back and forward buttons act on release
		return
	}
	p.buttons |= []int{1, 4, 2}[button]
	h := p.hit(x, y)
	if b := p.bar(x, y); b != nil && button == 0 {
		p.dragBar(*b, x, y)
		return
	}
	if h == nil {
		return
	}
	n := h.Node
	now := time.Now()
	if button == 0 {
		if now.Sub(p.clickAt) < 500*time.Millisecond && math.Hypot(x-p.clickPos[0], y-p.clickPos[1]) < 5 {
			p.clicks++
		} else {
			p.clicks = 1
		}
		p.clickAt, p.clickPos = now, [2]float64{x, y}
	}
	p.mouse = [2]float64{x, y}
	p.setHover(n)
	p.pressed = n
	for q := n; q != nil; q = q.Parent {
		q.Active = true
	}
	p.styleDirty = true
	if !p.pointer(n, "down", x, y, button, true, nil) || button == 2 {
		return
	}
	// The event handlers may have changed the document.
	if !n.Connected() {
		return
	}
	f := n
	for f != nil && !webapi.Focusable(f) {
		if f.Tag == "label" {
			if c := webapi.Labelled(f); c != nil {
				f = p.focus // the click on the label moves the focus
				break
			}
		}
		f = f.Parent
	}
	p.setFocus(f, false)
	if button != 0 || css.Disabled(n) {
		return
	}
	p.update()
	switch {
	case n.TextControl():
		p.startSelection(n, x, y, m.Shift)
	case n.Tag == "input" && n.InputType() == "range":
		set := func(x, _ float64) { p.dragRange(n, x) }
		set(x, y)
		p.drag = set
	case n.Tag == "select":
		p.openSelect(n)
	}
}

func (p *Page) mouseUp(x, y float64, button int) {
	switch button {
	case 3:
		p.view.Go(-1)
		return
	case 4:
		p.view.Go(1)
		return
	}
	p.buttons &^= []int{1, 4, 2}[button]
	drag, down := p.drag, p.pressed
	p.drag, p.pressed = nil, nil
	if down == nil {
		return
	}
	for q := down; q != nil; q = q.Parent {
		q.Active = false
	}
	p.styleDirty = true
	h := p.hit(x, y)
	n := down
	if c := p.api.Captured; c != nil {
		p.api.Captured = nil
		n = c
	} else if h != nil {
		n = h.Node
	}
	p.pointer(n, "up", x, y, button, true, nil)
	if drag != nil && down.Tag == "input" && down.InputType() == "range" && down.Control.Value != p.changed {
		p.changed = down.Control.Value
		p.inputEvent(down, "change")
	}
	if h == nil || !n.Connected() {
		return
	}
	// A click goes to the nearest common ancestor of press and release.
	for !n.Contains(down) {
		if n = n.Parent; n == nil || n.Type != dom.ElementNode {
			return
		}
	}
	init := p.mouseInit(x, y, button)
	init["pointerType"] = js.Str("mouse")
	switch button {
	case 0:
		p.api.Click(n, init)
		if p.clicks%2 == 0 && n.Connected() {
			e := p.api.NewEvent("MouseEvent", "dblclick", p.mouseInit(x, y, 0))
			e.Bubbles, e.Cancelable = true, true
			p.api.Fire(n, e)
		}
	case 1, 2:
		typ := map[int]string{1: "auxclick", 2: "contextmenu"}[button]
		e := p.api.NewEvent("PointerEvent", typ, init)
		e.Bubbles, e.Cancelable = true, true
		p.api.Fire(n, e)
	}
}

func (p *Page) wheel(x, y float64, e platform.Event) {
	h := p.hit(x, y)
	if h == nil {
		return
	}
	dx, dy := e.DX*100, e.DY*100
	if e.Mods.Shift && dx == 0 {
		dx, dy = dy, 0
	}
	init := p.mouseInit(x, y, 0)
	init["deltaX"], init["deltaY"] = js.Number(dx), js.Number(dy)
	ev := p.api.NewEvent("WheelEvent", "wheel", init)
	ev.Bubbles, ev.Cancelable = true, true
	if !p.api.Fire(h.Node, ev) {
		return
	}
	p.scrollFrom(h.Box, dx, dy)
}

// scrollFrom scrolls the innermost container that can move in a direction.
func (p *Page) scrollFrom(b *layout.Box, dx, dy float64) {
	t := p.Layout()
	if t == nil {
		return
	}
	can := func(pos, max, d float64) bool { return d < 0 && pos > 0 || d > 0 && pos < max-0.5 }
	for ; b != nil && b != t.Root; b = b.Owner {
		if b.Node == nil || t.Boxes[b.Node] != b || !b.Scrolls() {
			continue
		}
		o := b.Style.Overflow
		if o[0] == "hidden" && o[1] == "hidden" || o[0] == "clip" {
			continue
		}
		mx, my := b.ScrollRange()
		if can(b.Node.ScrollX, mx, dx) || can(b.Node.ScrollY, my, dy) {
			p.ScrollTo(b.Node, b.Node.ScrollX+dx, b.Node.ScrollY+dy)
			return
		}
	}
	o := t.Root.Style.Overflow
	if body := p.doc.Body(); o[1] == "visible" && body != nil {
		if s, _ := body.Style.(*css.Style); s != nil {
			o = s.Overflow
		}
	}
	if o[1] == "hidden" || o[1] == "clip" {
		dy = 0
	}
	if o[0] == "hidden" || o[0] == "clip" {
		dx = 0
	}
	p.ScrollTo(nil, p.scrollX+dx, p.scrollY+dy)
}

func (p *Page) dragBar(b paint.Bar, x, y float64) {
	k := p.view.scale
	var n *dom.Node
	if b.Box != nil {
		n = b.Box.Node
	}
	pos := func(x, y float64) float64 {
		if b.Vertical {
			return y * k
		}
		return x * k
	}
	at, size, length := b.Thumb.X, b.Thumb.W, b.Track.W
	start := b.Track.X
	if b.Vertical {
		at, size, length, start = b.Thumb.Y, b.Thumb.H, b.Track.H, b.Track.Y
	}
	grip := pos(x, y) - at
	if grip < 0 || grip > size {
		grip = size / 2
	}
	p.drag = func(x, y float64) {
		sx, sy := p.Scroll(n)
		mx, my := 0.0, 0.0
		if n == nil {
			mx, my = p.maxScroll()
		} else if t := p.Layout(); t != nil && t.Boxes[n] != nil {
			mx, my = t.Boxes[n].ScrollRange()
		}
		t := (pos(x, y) - grip - start) / math.Max(1, length-size)
		if b.Vertical {
			sy = t * my
		} else {
			sx = t * mx
		}
		p.ScrollTo(n, math.Max(0, sx), math.Max(0, sy))
	}
	p.drag(x, y)
}

// ---- focus

func (p *Page) setFocus(n *dom.Node, key bool) {
	if n != nil && (!n.Connected() || css.Disabled(n)) {
		return
	}
	if n == p.focus {
		if n != nil && n.KeyFocus != key {
			n.KeyFocus = key
			p.styleDirty = true
		}
		return
	}
	old := p.focus
	fire := func(n, related *dom.Node, types ...string) {
		if n == nil {
			return
		}
		for i, t := range types {
			e := p.api.NewEvent("FocusEvent", t, map[string]js.Value{"relatedTarget": p.api.Wrap(related)})
			e.Bubbles = i == 1
			p.api.Fire(n, e)
		}
	}
	if old != nil {
		p.commit(old)
		old.Focus, old.KeyFocus = false, false
	}
	p.focus = n
	p.styleDirty = true
	if n != nil {
		n.Focus, n.KeyFocus = true, key
		p.caretAt = time.Now()
		if n.Control != nil {
			p.changed = n.Control.Value
		}
		if key && n.TextControl() && n.Tag == "input" {
			n.Control.SelStart, n.Control.SelEnd = 0, utf8.RuneCountInString(n.Control.Value)
		}
	}
	fire(old, n, "blur", "focusout")
	if p.focus == n {
		fire(n, old, "focus", "focusin")
	}
	if n != nil && key {
		p.ScrollIntoView(n, "nearest")
	}
}

// commit fires a change event if the user edited a text control.
func (p *Page) commit(n *dom.Node) {
	if n.TextControl() && n.Control.Value != p.changed {
		p.changed = n.Control.Value
		p.inputEvent(n, "change")
	}
}

func (p *Page) tab(back bool) {
	type item struct {
		n   *dom.Node
		idx int
	}
	var l []item
	t := p.Layout()
	if t == nil {
		return
	}
	var modal *dom.Node
	p.doc.Walk(func(n *dom.Node) bool {
		if n.Modal && n.Connected() {
			modal = n
		}
		return true
	})
	p.doc.Walk(func(n *dom.Node) bool {
		if webapi.Focusable(n) && (modal == nil || modal.Contains(n)) {
			i, err := strconv.Atoi(n.Get("tabindex"))
			if err != nil {
				i = 0
			}
			s, _ := n.Style.(*css.Style)
			if b := t.Boxes[n]; i >= 0 && b != nil && s != nil && s.Visibility == "visible" {
				if n.Tag == "input" && n.InputType() == "radio" && !n.Control.Checked && n != p.focus {
					for _, o := range n.RadioGroup() {
						if o.Control.Checked {
							return true // only the selected radio button is reached
						}
					}
				}
				if i == 0 {
					i = math.MaxInt32
				}
				l = append(l, item{n, i})
			}
		}
		return true
	})
	if len(l) == 0 {
		return
	}
	slices.SortStableFunc(l, func(a, b item) int { return a.idx - b.idx })
	at := slices.IndexFunc(l, func(i item) bool { return i.n == p.focus })
	switch {
	case at < 0 && back:
		at = len(l) - 1
	case at < 0:
		at = 0
	case back:
		at = (at + len(l) - 1) % len(l)
	default:
		at = (at + 1) % len(l)
	}
	p.setFocus(l[at].n, true)
}

// ---- keyboard

func (p *Page) keyTarget() *dom.Node {
	if p.focus != nil {
		return p.focus
	}
	if b := p.doc.Body(); b != nil {
		return b
	}
	return p.doc.DocumentElement()
}

var keyCodes = map[string]int{"Backspace": 8, "Tab": 9, "Enter": 13, "Shift": 16, "Control": 17, "Alt": 18, "Escape": 27, " ": 32, "PageUp": 33, "PageDown": 34,
	"End": 35, "Home": 36, "ArrowLeft": 37, "ArrowUp": 38, "ArrowRight": 39, "ArrowDown": 40, "Insert": 45, "Delete": 46}

func (p *Page) keyEvent(typ string, e platform.Event) *webapi.Event {
	code := keyCodes[e.Key]
	if r, n := utf8.DecodeRuneInString(e.Key); code == 0 && n == len(e.Key) {
		code = int(unicode.ToUpper(r))
	} else if len(e.Key) > 1 && e.Key[0] == 'F' {
		if n, err := strconv.Atoi(e.Key[1:]); err == nil {
			code = 111 + n
		}
	}
	ev := p.api.NewEvent("KeyboardEvent", typ, map[string]js.Value{"key": js.Str(e.Key), "code": js.Str(e.Code), "repeat": js.Bool(e.Repeat), "keyCode": js.Int(code), "which": js.Int(code),
		"ctrlKey": js.Bool(e.Mods.Ctrl), "shiftKey": js.Bool(e.Mods.Shift), "altKey": js.Bool(e.Mods.Alt), "metaKey": js.Bool(e.Mods.Meta), "view": p.api.RT.Global.Value()})
	ev.Bubbles, ev.Cancelable, ev.Composed = true, true, true
	return ev
}

func (p *Page) keyDown(e platform.Event) {
	if !p.api.Fire(p.keyTarget(), p.keyEvent("keydown", e)) {
		return
	}
	if e.Text != "" || e.Key == "Enter" {
		if !p.api.Fire(p.keyTarget(), p.keyEvent("keypress", e)) {
			return
		}
	}
	if p.view.shortcut(e) {
		return
	}
	n := p.focus
	if e.Key == "Tab" && !e.Mods.Ctrl && !e.Mods.Alt {
		p.tab(e.Mods.Shift)
		return
	}
	if n.TextControl() && p.editKey(n, e) {
		return
	}
	if n != nil && !e.Mods.Ctrl && !e.Mods.Alt && p.controlKey(n, e) {
		return
	}
	if e.Key == "Escape" {
		if d := p.doc.Find(func(n *dom.Node) bool { return n.Modal && n.Has("open") }); d != nil {
			ev := p.api.NewEvent("Event", "cancel", nil)
			ev.Cancelable = true
			if p.api.Fire(d, ev) {
				w := p.api.Wrap(d)
				p.api.RT.Try(func() { p.api.RT.Call(w.Object().Get(p.api.RT, "close"), w) })
				p.styleDirty = true
			}
			return
		}
	}
	if e.Mods.Alt || e.Mods.Ctrl && e.Key != "Home" && e.Key != "End" {
		return
	}
	page := p.Media().H * 0.9
	d := map[string][2]float64{"ArrowDown": {0, 40}, "ArrowUp": {0, -40}, "ArrowRight": {40, 0}, "ArrowLeft": {-40, 0}, "PageDown": {0, page}, "PageUp": {0, -page},
		"Home": {0, -1e9}, "End": {0, 1e9}, " ": {0, page}}[e.Key]
	if e.Key == " " && e.Mods.Shift {
		d[1] = -page
	}
	if d != [2]float64{} {
		var b *layout.Box
		if t := p.Layout(); t != nil {
			from := n
			if from == nil {
				from = p.hover
			}
			b = t.Boxes[from]
		}
		p.scrollFrom(b, d[0], d[1])
	}
}

// controlKey handles keys for controls other than text fields.
func (p *Page) controlKey(n *dom.Node, e platform.Event) bool {
	typ := ""
	if n.Tag == "input" {
		typ = n.InputType()
	}
	step := map[string]int{"ArrowDown": 1, "ArrowRight": 1, "ArrowUp": -1, "ArrowLeft": -1}[e.Key]
	switch {
	case n.Tag == "a" && e.Key == "Enter", (n.Tag == "button" || n.Tag == "summary") && (e.Key == "Enter" || e.Key == " "):
		p.api.Click(n, nil)
	case typ == "checkbox" && e.Key == " ", typ == "radio" && e.Key == " ":
		p.api.Click(n, nil)
	case (typ == "submit" || typ == "reset" || typ == "button" || typ == "image" || typ == "file") && (e.Key == " " || e.Key == "Enter"):
		p.api.Click(n, nil)
	case typ == "radio" && step != 0:
		g := n.RadioGroup()
		g = slices.DeleteFunc(g, css.Disabled)
		if i := slices.Index(g, n); i >= 0 && len(g) > 1 {
			o := g[(i+step+len(g))%len(g)]
			p.setFocus(o, true)
			p.api.Click(o, nil)
		}
	case typ == "range":
		lo, hi, st, v := paint.Range(n)
		if st == 0 {
			st = (hi - lo) / 100
		}
		switch e.Key {
		case "ArrowUp", "ArrowRight":
			v += st
		case "ArrowDown", "ArrowLeft":
			v -= st
		case "PageUp":
			v += (hi - lo) / 10
		case "PageDown":
			v -= (hi - lo) / 10
		case "Home":
			v = lo
		case "End":
			v = hi
		default:
			return false
		}
		if p.setRange(n, v) {
			p.changed = n.Control.Value
			p.inputEvent(n, "change")
		}
	case n.Tag == "select" && (e.Key == " " || e.Key == "Enter" || e.Key == "F4"):
		p.openSelect(n)
	case n.Tag == "select" && step != 0:
		opts := n.Options()
		for i := slices.Index(opts, n.Control.Selected) + step; i >= 0 && i < len(opts); i += step {
			if !css.Disabled(opts[i]) {
				p.choose(n, opts[i])
				break
			}
		}
	case n.Tag == "select" && e.Text != "":
		opts := n.Options()
		at := slices.Index(opts, n.Control.Selected)
		for i := range opts {
			o := opts[(at+1+i+len(opts))%len(opts)]
			if strings.HasPrefix(strings.ToLower(layout.OptionLabel(o)), strings.ToLower(e.Text)) && !css.Disabled(o) {
				p.choose(n, o)
				break
			}
		}
	case (typ == "checkbox" || typ == "radio") && e.Key == "Enter":
		p.implicitSubmit(n)
	default:
		return false
	}
	return true
}

func (p *Page) implicitSubmit(n *dom.Node) {
	f := n.Form()
	if f == nil {
		return
	}
	for _, c := range f.Controls() {
		if c.Tag == "button" && webapi.ButtonType(c) == "submit" || c.Tag == "input" && (c.InputType() == "submit" || c.InputType() == "image") {
			p.api.Click(c, nil)
			return
		}
	}
	p.Submit(f, nil, true)
}

// ---- values

func (p *Page) inputEvent(n *dom.Node, typ string) {
	e := p.api.NewEvent("Event", typ, nil)
	e.Bubbles = true
	p.api.Fire(n, e)
}

func (p *Page) inputEvents(n *dom.Node) {
	p.inputEvent(n, "input")
	p.inputEvent(n, "change")
}

func (p *Page) setRange(n *dom.Node, v float64) bool {
	lo, hi, step, _ := paint.Range(n)
	if step > 0 {
		v = lo + math.Round((v-lo)/step)*step
		if v > hi {
			v -= step
		}
	}
	v = math.Max(lo, math.Min(hi, v))
	if n.SetValue(strconv.FormatFloat(math.Round(v*1e9)/1e9, 'f', -1, 64)) {
		p.inputEvent(n, "input")
		return true
	}
	return false
}

func (p *Page) dragRange(n *dom.Node, x float64) {
	t := p.Layout()
	if t == nil || t.Boxes[n] == nil {
		return
	}
	b := t.Boxes[n]
	lx, _ := paint.Local(t, b, x, 0, p.scrollX, p.scrollY)
	lo, hi, _, _ := paint.Range(n)
	const knob = 16
	k := (lx - b.Border[3] - b.Padding[3] - knob/2) / math.Max(1, b.ContentW()-knob)
	p.setRange(n, lo+(hi-lo)*math.Max(0, math.Min(1, k)))
}

func (p *Page) choose(n, o *dom.Node) {
	if o != nil && n.Control.Selected != o {
		n.Select(o)
		p.inputEvents(n)
	}
}

// openSelect shows the options of a <select>, natively if possible.
func (p *Page) openSelect(n *dom.Node) {
	t := p.Layout()
	if t == nil || css.Disabled(n) {
		return
	}
	var items []platform.MenuItem
	var opts []*dom.Node
	for c := n.FirstElement(); c != nil; c = c.NextElement() {
		add := func(o *dom.Node, prefix string) {
			items = append(items, platform.MenuItem{Label: prefix + layout.OptionLabel(o), Disabled: css.Disabled(o), Checked: o == n.Control.Selected})
			opts = append(opts, o)
		}
		switch c.Tag {
		case "option":
			add(c, "")
		case "optgroup":
			items = append(items, platform.MenuItem{Label: c.Get("label"), Header: true})
			opts = append(opts, nil)
			for _, o := range c.Children() {
				if o.Tag == "option" {
					add(o, "    ")
				}
			}
		}
	}
	r := p.Rects(n)
	if len(items) == 0 || len(r) == 0 {
		return
	}
	k := p.view.scale
	if w := p.view.win; w != nil && !p.view.opt.EngineMenus {
		p.view.Frame() // show the focus before the menu takes over
		if i, ok := w.Menu(items, int(r[0].X*k), int((r[0].Y+r[0].H)*k), int(r[0].W*k)); ok {
			p.endPress()
			if i >= 0 {
				p.choose(n, opts[i])
			}
			return
		}
	}
	p.popup = newPopup(p, items, r[0], func(i int) { p.choose(n, opts[i]) })
	p.endPress()
	p.paintDirty = true
}

// endPress forgets a pressed button whose release went to a menu.
func (p *Page) endPress() {
	for q := p.pressed; q != nil; q = q.Parent {
		q.Active = false
	}
	p.pressed, p.drag, p.buttons = nil, nil, 0
	p.styleDirty = true
}

// ---- text editing

type editState struct {
	value      string
	start, end int
}

type history struct {
	past, future []editState
	kind         string // of the last edit, to merge typing
	at           time.Time
}

func (p *Page) startSelection(n *dom.Node, x, y float64, extend bool) {
	at := func(x, y float64) int {
		t := p.Layout()
		if t == nil || t.Boxes[n] == nil {
			return 0
		}
		lx, ly := paint.Local(t, t.Boxes[n], x, y, p.scrollX, p.scrollY)
		return t.Boxes[n].OffsetAt(lx+n.ScrollX, ly+n.ScrollY)
	}
	c := n.Control
	pos := at(x, y)
	from, to := pos, pos
	switch {
	case p.clicks == 2:
		from, to = wordAt([]rune(c.Value), pos)
	case p.clicks >= 3:
		from, to = 0, utf8.RuneCountInString(c.Value)
		if n.Tag == "textarea" {
			from, to = lineAt([]rune(c.Value), pos)
		}
	case extend:
		from = c.SelStart
	}
	c.SelStart, c.SelEnd = from, to
	p.caretAt = time.Now()
	p.paintDirty = true
	p.drag = func(x, y float64) {
		if q := at(x, y); p.clicks == 1 && q != c.SelEnd {
			c.SelEnd = q
			p.showCaret(n)
		}
	}
}

func class(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return 0
	case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
		return 1
	}
	return 2
}

func wordAt(s []rune, at int) (int, int) {
	if len(s) == 0 {
		return 0, 0
	}
	at = min(at, len(s)-1)
	k := class(s[at])
	a, b := at, at
	for a > 0 && class(s[a-1]) == k {
		a--
	}
	for b < len(s) && class(s[b]) == k {
		b++
	}
	return a, b
}

func lineAt(s []rune, at int) (int, int) {
	at = min(at, len(s))
	a, b := at, at
	for a > 0 && s[a-1] != '\n' {
		a--
	}
	for b < len(s) && s[b] != '\n' {
		b++
	}
	return a, b
}

func editable(n *dom.Node) bool { return n.TextControl() && !n.Has("readonly") && !css.Disabled(n) }

// showCaret scrolls a text control so that the caret is visible.
func (p *Page) showCaret(n *dom.Node) {
	p.caretAt = time.Now()
	p.paintDirty = true
	t := p.Layout()
	if t == nil || t.Boxes[n] == nil {
		return
	}
	b := t.Boxes[n]
	x, y, h := b.Caret(n.Control.SelEnd)
	x, y = x-b.Border[3]-b.Padding[3], y-b.Border[0]-b.Padding[0]
	w, vh := b.ContentW(), b.ContentH()
	sx, sy := n.ScrollX, n.ScrollY
	if x < sx {
		sx = x
	} else if x > sx+w-2 {
		sx = x - w + 2
	}
	if n.Tag == "textarea" {
		if y < sy {
			sy = y
		} else if y+h > sy+vh {
			sy = y + h - vh
		}
	}
	mx, _ := b.ScrollRange()
	n.ScrollX = math.Max(0, math.Min(sx, mx+2))
	if n.Tag == "textarea" {
		p.ScrollTo(n, n.ScrollX, sy)
	}
}

// edit replaces the selection. kind groups consecutive edits for undo.
func (p *Page) edit(n *dom.Node, from, to int, with, kind string) {
	c := n.Control
	r := []rune(c.Value)
	from, to = max(0, min(from, len(r))), max(0, min(to, len(r)))
	if n.Tag == "input" {
		with = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(with)
	}
	if m, err := strconv.Atoi(n.Get("maxlength")); err == nil && m >= 0 {
		room := max(0, m-(len(r)-(to-from)))
		if w := []rune(with); len(w) > room {
			with = string(w[:room])
		}
	}
	data := js.Null
	if with != "" {
		data = js.Str(with)
	}
	before := p.api.NewEvent("InputEvent", "beforeinput", map[string]js.Value{"data": data, "inputType": js.Str(kind)})
	before.Bubbles, before.Cancelable = true, true
	if !p.api.Fire(n, before) || from == to && with == "" {
		return
	}
	h := p.undo[n]
	if h == nil {
		h = &history{}
		p.undo[n] = h
	}
	if h.kind != kind || kind == "insertFromPaste" || time.Since(h.at) > time.Second || len(h.past) == 0 {
		h.past = append(h.past, editState{c.Value, c.SelStart, c.SelEnd})
	}
	h.kind, h.at, h.future = kind, time.Now(), nil
	c.Value, c.Dirty = string(r[:from])+with+string(r[to:]), true
	c.SelStart = from + utf8.RuneCountInString(with)
	c.SelEnd = c.SelStart
	p.edited(n, data, kind)
}

func (p *Page) edited(n *dom.Node, data js.Value, kind string) {
	p.styleDirty, p.layoutDirty = true, true
	p.showCaret(n)
	e := p.api.NewEvent("InputEvent", "input", map[string]js.Value{"data": data, "inputType": js.Str(kind)})
	e.Bubbles = true
	p.api.Fire(n, e)
}

func (p *Page) insert(s, kind string) {
	if n := p.focus; editable(n) {
		c := n.Control
		if n.InputType() == "number" && n.Tag == "input" && strings.Trim(s, "0123456789+-.eE") != "" {
			return
		}
		p.edit(n, min(c.SelStart, c.SelEnd), max(c.SelStart, c.SelEnd), s, kind)
	}
}

// editKey handles a key in a text control.
func (p *Page) editKey(n *dom.Node, e platform.Event) bool {
	c := n.Control
	r := []rune(c.Value)
	c.SelStart, c.SelEnd = min(c.SelStart, len(r)), min(c.SelEnd, len(r))
	a, b := min(c.SelStart, c.SelEnd), max(c.SelStart, c.SelEnd)
	ctrl := e.Mods.Ctrl
	word := func(i, d int) int {
		if d < 0 {
			for i > 0 && class(r[i-1]) == 0 {
				i--
			}
			for k := i; i > 0 && class(r[i-1]) == class(r[k-1]); {
				i--
			}
			return i
		}
		for k := i; i < len(r) && class(r[i]) == class(r[k]) && class(r[i]) != 0; {
			i++
		}
		for i < len(r) && class(r[i]) == 0 {
			i++
		}
		return i
	}
	move := func(to int) bool {
		c.SelEnd = max(0, min(to, len(r)))
		if !e.Mods.Shift {
			c.SelStart = c.SelEnd
		}
		if h := p.undo[n]; h != nil {
			h.kind = ""
		}
		p.showCaret(n)
		return true
	}
	// next steps over a whole grapheme cluster.
	next := func(i, d int) int {
		best := 0
		for _, g := range graphemes(p.view.fonts, r) {
			if d > 0 && g > i {
				return g
			}
			if d < 0 && g < i {
				best = g
			}
		}
		if d > 0 {
			return len(r)
		}
		return best
	}
	switch e.Key {
	case "ArrowLeft":
		if a != b && !e.Mods.Shift && !ctrl {
			return move(a)
		}
		if ctrl {
			return move(word(c.SelEnd, -1))
		}
		return move(next(c.SelEnd, -1))
	case "ArrowRight":
		if a != b && !e.Mods.Shift && !ctrl {
			return move(b)
		}
		if ctrl {
			return move(word(c.SelEnd, 1))
		}
		return move(next(c.SelEnd, 1))
	case "ArrowUp", "ArrowDown", "PageUp", "PageDown":
		if n.Tag == "input" {
			if d := map[string]float64{"ArrowUp": 1, "ArrowDown": -1}[e.Key]; n.InputType() == "number" && d != 0 && editable(n) {
				v, _ := strconv.ParseFloat(c.Value, 64)
				st, err := strconv.ParseFloat(n.Get("step"), 64)
				if err != nil || st <= 0 {
					st = 1
				}
				v += d * st
				if m, err := strconv.ParseFloat(n.Get("min"), 64); err == nil {
					v = math.Max(v, m)
				}
				if m, err := strconv.ParseFloat(n.Get("max"), 64); err == nil {
					v = math.Min(v, m)
				}
				p.edit(n, 0, len(r), strconv.FormatFloat(math.Round(v*1e9)/1e9, 'f', -1, 64), "insertReplacementText")
				return true
			}
			return strings.HasPrefix(e.Key, "Arrow")
		}
		t := p.Layout()
		if t == nil || t.Boxes[n] == nil {
			return true
		}
		x, y, h := t.Boxes[n].Caret(c.SelEnd)
		d := h
		if strings.HasPrefix(e.Key, "Page") {
			d = t.Boxes[n].ContentH()
		}
		if strings.HasSuffix(e.Key, "Up") {
			d = -d
		}
		if y+h/2+d < 0 {
			return move(0)
		}
		if l := t.Boxes[n].Lines; len(l) > 0 && y+h/2+d > l[len(l)-1].Y+l[len(l)-1].H {
			return move(len(r))
		}
		return move(t.Boxes[n].OffsetAt(x, y+h/2+d))
	case "Home":
		if from, _ := lineAt(r, c.SelEnd); !ctrl {
			return move(from)
		}
		return move(0)
	case "End":
		if _, to := lineAt(r, c.SelEnd); !ctrl {
			return move(to)
		}
		return move(len(r))
	case "Backspace", "Delete":
		if !editable(n) {
			return true
		}
		kind := "deleteContentBackward"
		if e.Key == "Delete" {
			kind = "deleteContentForward"
		}
		if a == b {
			d := map[string]int{"Backspace": -1, "Delete": 1}[e.Key]
			o := 0
			if ctrl {
				o = word(a, d)
			} else {
				o = next(a, d)
			}
			a, b = min(a, o), max(a, o)
			if ctrl {
				kind = strings.Replace(kind, "Content", "Word", 1)
			}
		}
		p.edit(n, a, b, "", kind)
		return true
	case "Enter":
		if n.Tag == "textarea" {
			p.insert("\n", "insertLineBreak")
		} else {
			p.commit(n)
			p.implicitSubmit(n)
		}
		return true
	case "Insert":
		if e.Mods.Shift {
			p.paste()
		} else if ctrl {
			p.copy(n, a, b)
		}
		return true
	}
	if ctrl && !e.Mods.Alt {
		switch strings.ToLower(e.Key) {
		case "a":
			c.SelStart, c.SelEnd = 0, len(r)
			p.paintDirty = true
		case "c":
			p.copy(n, a, b)
		case "x":
			if p.copy(n, a, b) && editable(n) {
				p.edit(n, a, b, "", "deleteByCut")
			}
		case "v":
			p.paste()
		case "z":
			p.revert(n, e.Mods.Shift)
		case "y":
			p.revert(n, true)
		default:
			return false
		}
		return true
	}
	if e.Text != "" && !e.Mods.Meta && (!e.Mods.Alt || ctrl) {
		p.insert(e.Text, "insertText")
		return true
	}
	return false
}

// copy puts the selection on the clipboard, except for passwords.
func (p *Page) copy(n *dom.Node, a, b int) bool {
	if a == b || n.Tag == "input" && n.InputType() == "password" {
		return false
	}
	e := p.api.NewEvent("ClipboardEvent", "copy", nil)
	e.Bubbles, e.Cancelable = true, true
	if p.api.Fire(n, e) {
		p.view.setClipboard(string([]rune(n.Control.Value)[a:b]))
	}
	return true
}

func (p *Page) paste() {
	n := p.focus
	e := p.api.NewEvent("ClipboardEvent", "paste", nil)
	e.Bubbles, e.Cancelable = true, true
	if editable(n) && p.api.Fire(n, e) {
		if s := p.view.clipboard(); s != "" {
			p.insert(webapi.Text([]byte(s)), "insertFromPaste")
		}
	}
}

func (p *Page) revert(n *dom.Node, redo bool) {
	h := p.undo[n]
	if h == nil || !editable(n) {
		return
	}
	from, to, kind := &h.past, &h.future, "historyUndo"
	if redo {
		from, to, kind = &h.future, &h.past, "historyRedo"
	}
	if len(*from) == 0 {
		return
	}
	c := n.Control
	s := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, editState{c.Value, c.SelStart, c.SelEnd})
	c.Value, c.SelStart, c.SelEnd = s.value, s.start, s.end
	h.kind = ""
	p.edited(n, js.Null, kind)
}

// graphemes returns the rune offsets at which characters, as perceived by
// users, start.
func graphemes(l *text.Library, r []rune) []int {
	s := string(r)
	var out []int
	runes, pos := 0, 0
	for _, b := range l.Graphemes(s) {
		runes += utf8.RuneCountInString(s[pos:b])
		pos = b
		out = append(out, runes)
	}
	return out
}
