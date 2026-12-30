package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/gfx"
	"gotogay/js"
	"gotogay/layout"
	"gotogay/paint"
	"gotogay/webapi"
)

// This file implements webapi.Host.

var _ webapi.Host = (*Page)(nil)

func (p *Page) Layout() *layout.Tree {
	p.update()
	if p.tree == nil || p.tree.Root == nil {
		return nil
	}
	return p.tree
}

func (p *Page) Rects(n *dom.Node) []gfx.Rect {
	t := p.Layout()
	if t == nil {
		return nil
	}
	return paint.Rects(t, n, p.scrollX, p.scrollY)
}

func (p *Page) ComputedStyle(n *dom.Node) *css.Style {
	if !n.Connected() || n.Root() != p.doc.Node {
		return nil
	}
	if p.styleDirty || p.sheetsDirty {
		p.update()
	}
	// Styles below display: none are not kept up to date by layout.
	hidden := false
	for q := n; q != nil && !hidden; q = q.ParentElement() {
		s, _ := q.Style.(*css.Style)
		hidden = s == nil || s.Display == "none" && q != n
	}
	if hidden {
		var compute func(n *dom.Node) *css.Style
		compute = func(n *dom.Node) *css.Style {
			if n == nil {
				return nil
			}
			return p.css.Compute(n, compute(n.ParentElement()))
		}
		return compute(n)
	}
	s, _ := n.Style.(*css.Style)
	return s
}

func (p *Page) HitTest(x, y float64) *dom.Node {
	if p.Layout() == nil {
		return nil
	}
	p.paint()
	if h := p.frame.HitTest(x*p.view.scale, y*p.view.scale); h != nil {
		return h.Node
	}
	return nil
}

func (p *Page) Scroll(n *dom.Node) (x, y float64) {
	if n == nil {
		p.update()
		return p.scrollX, p.scrollY
	}
	return n.ScrollX, n.ScrollY
}

func (p *Page) ScrollTo(n *dom.Node, x, y float64) {
	t := p.Layout()
	if t == nil {
		return
	}
	if n == nil {
		mx, my := p.maxScroll()
		x, y = clamp(x, mx), clamp(y, my)
		if x == p.scrollX && y == p.scrollY {
			return
		}
		p.scrollX, p.scrollY = x, y
		n = p.doc.Node
	} else {
		b := t.Boxes[n]
		if b == nil || !b.Scrolls() {
			return
		}
		mx, my := b.ScrollRange()
		x, y = clamp(x, mx), clamp(y, my)
		if x == n.ScrollX && y == n.ScrollY {
			return
		}
		n.ScrollX, n.ScrollY = x, y
	}
	t.Stick(p.scrollX, p.scrollY)
	p.scrolled[n] = true
	p.paintDirty = true
}

// ScrollIntoView scrolls all containers so that n becomes visible. block is
// start, center, end or nearest.
func (p *Page) ScrollIntoView(n *dom.Node, block string) {
	t := p.Layout()
	if t == nil || t.Boxes[n] == nil {
		return
	}
	move := func(lo, size, from, view, scroll float64, how string) float64 {
		switch how {
		case "start":
			return scroll + lo - from
		case "end":
			return scroll + lo + size - from - view
		case "center":
			return scroll + lo + size/2 - from - view/2
		}
		if lo < from {
			return scroll + lo - from
		}
		if lo+size > from+view {
			return scroll + min(lo+size-from-view, lo-from)
		}
		return scroll
	}
	for b := t.Boxes[n].Owner; b != nil && b != t.Root; b = b.Owner {
		if b.Scrolls() && b.Node != nil && b.Pseudo == "" {
			rs, c := p.Rects(n), p.Rects(b.Node)
			if len(rs) == 0 || len(c) == 0 {
				return
			}
			w, h := b.W-b.Border[1]-b.Border[3], b.H-b.Border[0]-b.Border[2]
			p.ScrollTo(b.Node, move(rs[0].X, rs[0].W, c[0].X+b.Border[3], w, b.Node.ScrollX, "nearest"),
				move(rs[0].Y, rs[0].H, c[0].Y+b.Border[0], h, b.Node.ScrollY, block))
		}
	}
	if rs := p.Rects(n); len(rs) > 0 {
		m := p.Media()
		p.ScrollTo(nil, move(rs[0].X, rs[0].W, 0, m.W, p.scrollX, "nearest"), move(rs[0].Y, rs[0].H, 0, m.H, p.scrollY, block))
	}
}

func (p *Page) scrollToFragment(f string) {
	if s, err := url.PathUnescape(f); err == nil {
		f = s
	}
	n := p.doc.ByID(f)
	if n == nil {
		n = p.doc.Find(func(n *dom.Node) bool { return n.Tag == "a" && n.Get("name") == f })
	}
	p.fragment = ""
	if n == nil && (f == "" || f == "top") {
		p.post(func() { p.ScrollTo(nil, 0, 0) })
		return
	}
	if p.doc.Target != n {
		p.doc.Target = n
		p.styleDirty = true
	}
	if n != nil {
		p.post(func() { p.ScrollIntoView(n, "start") })
	}
}

// Navigate loads a URL, or scrolls if only the fragment differs.
func (p *Page) Navigate(ref string, replace bool) {
	u, err := url.Parse(ref)
	if err != nil {
		p.Log("error", err.Error())
		return
	}
	if sameDocument(p.url, u) {
		old := p.url.String()
		p.setURL(u)
		p.view.push(u.String(), nil, p.docID, replace || old == u.String())
		p.fragment = u.Fragment
		if u.Fragment == "" {
			p.ScrollTo(nil, 0, 0)
		}
		p.styleDirty = true
		if old != u.String() {
			p.post(func() {
				p.api.Fire(nil, p.api.NewEvent("HashChangeEvent", "hashchange", map[string]js.Value{"oldURL": js.Str(old), "newURL": js.Str(u.String())}))
			})
		}
		return
	}
	if u.Scheme == "file" {
		if err := allowed(p.url, &url.URL{Scheme: "file", Path: u.Path}); err != nil && p.url.Scheme != "file" {
			p.Log("error", "Navigation blocked: "+err.Error())
			return
		}
	}
	switch u.Scheme {
	case "http", "https", "file", "data", "about":
		p.post(func() { p.view.load(webapi.Request{URL: ref}, navigation{replace: replace || p.state != "complete"}) })
	default:
		p.Log("warn", fmt.Sprintf("Cannot open %s: the scheme %q is not supported", shorten(ref), u.Scheme))
	}
}

// sameDocument reports whether two URLs differ only in a fragment that b has.
func sameDocument(a, b *url.URL) bool {
	x, y := *a, *b
	x.Fragment, x.RawFragment, y.Fragment, y.RawFragment = "", "", "", ""
	return x.String() == y.String() && strings.Contains(b.String(), "#")
}

func (p *Page) setURL(u *url.URL) {
	p.url = u
	p.doc.URL = u.String()
}

func (p *Page) Reload()             { p.post(p.view.Reload) }
func (p *Page) Traverse(delta int)  { p.post(func() { p.view.Go(delta) }) }
func (p *Page) History() (int, any) { return len(p.view.entries), p.view.entries[p.view.at].state }
func (p *Page) PushState(ref string, state any, replace bool) {
	u, err := url.Parse(ref)
	if err != nil {
		return
	}
	p.setURL(u)
	p.view.push(ref, state, p.docID, replace)
}

func (p *Page) Active() *dom.Node     { return p.focus }
func (p *Page) Focus(n *dom.Node)     { p.setFocus(n, p.focus != nil && p.focus.KeyFocus) }
func (p *Page) Script() *dom.Node     { return p.script }
func (p *Page) Loading() string       { return p.state }
func (p *Page) RequestFrame()         { p.paintDirty = true }
func (p *Page) Clipboard() string     { return p.view.clipboard() }
func (p *Page) SetClipboard(s string) { p.view.setClipboard(s) }

func (p *Page) Post(f func()) { p.post(f) }
func (p *Page) After(d time.Duration, f func()) (cancel func()) {
	return p.view.loop.After(d, func() {
		if !p.closed {
			f()
		}
	})
}

func (p *Page) Alert(msg string) {
	if p.view.win == nil {
		p.Log("info", "alert: "+msg)
		return
	}
	p.view.win.Alert(msg)
}

func (p *Page) Confirm(msg string) bool {
	if p.view.win == nil {
		p.Log("info", "confirm (answered no): "+msg)
		return false
	}
	return p.view.win.Confirm(msg)
}

func (p *Page) Log(level, msg string) {
	if p.view.OnLog != nil {
		p.view.OnLog(level, msg)
	}
}

func (p *Page) Cookie() string {
	if p.url.Scheme != "http" && p.url.Scheme != "https" {
		return ""
	}
	var l []string
	for _, c := range p.view.net.jar.Cookies(p.url) {
		l = append(l, c.Name+"="+c.Value)
	}
	return strings.Join(l, "; ")
}

func (p *Page) SetCookie(s string) {
	if c, err := http.ParseSetCookie(s); err == nil && !c.HttpOnly {
		p.view.net.jar.SetCookies(p.url, []*http.Cookie{c})
	}
}

// Write implements document.write, which only works while parsing.
func (p *Page) Write(s string) {
	if p.state != "loading" || p.script == nil {
		p.Log("warn", "document.write() is ignored after the document has been parsed")
		return
	}
	p.parser.Write(s)
	for p.written == nil {
		p.inParser = true
		n := p.parser.RunWritten()
		p.inParser = false
		if n == nil {
			return
		}
		if n.Has("src") {
			p.written = n // continues when the current script is done
			return
		}
		if p.prepare(n) {
			n.Started = true
			p.parser.Nested(func() { p.runScript(n, n.Text(), p.doc.URL) })
		}
	}
}

func (p *Page) Storage(session bool) *webapi.Storage {
	key := webapi.Origin(p.url)
	if key == "null" {
		key = p.url.Scheme + ":" + p.url.Path
	}
	if session {
		key += " session"
	}
	s := p.view.storage[key]
	if s == nil {
		s = webapi.NewStorage()
		p.view.storage[key] = s
	}
	return s
}

func (p *Page) Image(n *dom.Node) (w, h int, complete bool) {
	u := p.imageURL(n)
	if u == "" {
		return 0, 0, true
	}
	pic := p.images[u]
	if pic == nil {
		return 0, 0, false
	}
	return pic.w, pic.h, pic.done
}

// Fetch performs a script's request subject to the same-origin policy.
func (p *Page) Fetch(r webapi.Request, done func(*webapi.Response, error)) (cancel func()) {
	u, err := url.Parse(r.URL)
	if err != nil {
		p.post(func() { done(nil, err) })
		return func() {}
	}
	page := p.url
	cross := (u.Scheme == "http" || u.Scheme == "https") && webapi.Origin(u) != webapi.Origin(page)
	if u.Scheme == "file" && (page.Scheme != "file" || !p.view.opt.AllowFiles) {
		// A page that was saved to disk must not be able to read other files.
		p.post(func() { done(nil, errors.New("scripts cannot read local files")) })
		return func() {}
	}
	r.Anonymous = cross
	ctx, stop := context.WithCancel(p.ctx)
	go func() {
		var res *webapi.Response
		var err error
		if cross {
			if ask := needsPreflight(r); ask != nil {
				err = p.preflight(ctx, r, ask, page)
			}
		}
		if err == nil {
			res, err = p.view.net.Do(ctx, r, page)
		}
		if err == nil && !corsAllows(page, res) {
			res, err = nil, errors.New("the server does not allow access from "+webapi.Origin(page))
		}
		p.post(func() {
			if ctx.Err() == nil {
				stop()
				done(res, err)
			}
		})
	}()
	return stop
}

// needsPreflight lists the headers that require the server's permission; the
// result is nil if the request is a simple one.
func needsPreflight(r webapi.Request) []string {
	var l []string
	for _, h := range r.Header {
		switch k := strings.ToLower(h[0]); k {
		case "accept", "accept-language", "content-language":
		case "content-type":
			t, _, _ := strings.Cut(h[1], ";")
			switch strings.TrimSpace(strings.ToLower(t)) {
			case "text/plain", "application/x-www-form-urlencoded", "multipart/form-data":
			default:
				l = append(l, k)
			}
		default:
			l = append(l, k)
		}
	}
	if l == nil && r.Method != "GET" && r.Method != "HEAD" && r.Method != "POST" {
		l = []string{}
	}
	return l
}

func (p *Page) preflight(ctx context.Context, r webapi.Request, headers []string, page *url.URL) error {
	q := webapi.Request{URL: r.URL, Method: "OPTIONS", NoRedirect: true, Anonymous: true, Header: [][2]string{{"Access-Control-Request-Method", r.Method}}}
	if len(headers) > 0 {
		q.Header = append(q.Header, [2]string{"Access-Control-Request-Headers", strings.Join(headers, ",")})
	}
	res, err := p.view.net.Do(ctx, q, page)
	if err != nil {
		return err
	}
	has := func(name, want string) bool {
		for _, v := range strings.Split(header(res, name), ",") {
			if v = strings.TrimSpace(v); v == "*" || strings.EqualFold(v, want) {
				return true
			}
		}
		return false
	}
	ok := res.Status >= 200 && res.Status < 300 && corsAllows(page, res)
	if r.Method != "GET" && r.Method != "HEAD" && r.Method != "POST" {
		ok = ok && has("access-control-allow-methods", r.Method)
	}
	for _, h := range headers {
		ok = ok && has("access-control-allow-headers", h)
	}
	if !ok {
		return errors.New("the server does not permit this cross-origin request")
	}
	return nil
}

// ---- forms

// Submit submits a form. With event set, it is validated and a submit event
// is fired first.
func (p *Page) Submit(f, by *dom.Node, event bool) {
	if !f.Connected() {
		return
	}
	if event {
		if !f.Has("novalidate") && (by == nil || !by.Has("formnovalidate")) {
			if bad := p.api.CheckForm(f); bad != nil {
				p.setFocus(bad, true)
				p.ScrollIntoView(bad, "nearest")
				p.Log("info", "The form was not submitted because a field is missing or not valid")
				return
			}
		}
		e := p.api.NewEvent("SubmitEvent", "submit", map[string]js.Value{"submitter": p.api.Wrap(by)})
		e.Bubbles, e.Cancelable = true, true
		if !p.api.Fire(f, e) {
			return
		}
	}
	attr := func(name string) string {
		if by != nil && by.Has("form"+name) {
			return by.Get("form" + name)
		}
		return f.Get(name)
	}
	method := strings.ToLower(attr("method"))
	if method == "dialog" {
		if d := f.Closest("dialog"); d != nil {
			v := js.Undefined
			if by != nil && by.Has("value") {
				v = js.Str(by.Get("value"))
			}
			w := p.api.Wrap(d)
			p.api.RT.Try(func() { p.api.RT.Call(w.Object().Get(p.api.RT, "close"), w, v) })
		}
		return
	}
	var enc []string
	for _, e := range f.Entries(by) {
		enc = append(enc, url.QueryEscape(e[0])+"="+url.QueryEscape(e[1]))
	}
	body := strings.Join(enc, "&")
	action, err := url.Parse(css.ResolveURL(p.doc.Base(), attr("action")))
	if err != nil {
		return
	}
	if method == "post" && (action.Scheme == "http" || action.Scheme == "https") {
		p.post(func() {
			p.view.load(webapi.Request{URL: action.String(), Method: "POST", Body: []byte(body),
				Header: [][2]string{{"Content-Type", "application/x-www-form-urlencoded"}}}, navigation{})
		})
		return
	}
	action.RawQuery, action.Fragment = body, ""
	p.Navigate(action.String(), false)
}

// Click runs the activation behaviour of the element that was clicked.
func (p *Page) Click(n *dom.Node, dispatch func() bool) {
	if css.Disabled(n) {
		return
	}
	// Find the element that reacts to the click.
	var act *dom.Node
	for q := n; q != nil && act == nil; q = q.Parent {
		switch q.Tag {
		case "a", "area":
			if q.Has("href") {
				act = q
			}
		case "button", "input", "label", "select", "textarea":
			act = q
		case "summary":
			if q.Parent != nil && q.Parent.Tag == "details" {
				act = q
			}
		}
	}
	if act == nil {
		dispatch()
		return
	}
	typ := ""
	if act.Tag == "input" {
		typ = act.InputType()
	}
	if typ == "checkbox" || typ == "radio" {
		// The state changes before the event and is restored if prevented.
		was := act.Control.Checked
		var other *dom.Node
		for _, o := range act.RadioGroup() {
			if o.Control.Checked {
				other = o
			}
		}
		act.SetChecked(typ == "radio" || !was)
		if !dispatch() {
			act.SetChecked(was)
			if other != nil {
				other.SetChecked(true)
			}
			return
		}
		if act.Control.Checked != was {
			p.inputEvents(act)
		}
		return
	}
	if !dispatch() {
		return
	}
	switch {
	case act.Tag == "a" || act.Tag == "area":
		href := strings.TrimSpace(act.Get("href"))
		if code, ok := strings.CutPrefix(href, "javascript:"); ok {
			if s, err := url.PathUnescape(code); err == nil {
				code = s
			}
			p.api.Run(code, "javascript: link")
			return
		}
		p.Navigate(css.ResolveURL(p.doc.Base(), href), false)
	case act.Tag == "label":
		c := webapi.Labelled(act)
		if c != nil && c != n && !c.Contains(n) {
			if webapi.Focusable(c) {
				p.setFocus(c, false)
			}
			if c.Tag != "select" && !c.TextControl() {
				p.api.Click(c, nil)
			}
		}
	case act.Tag == "summary":
		first := act.Parent.FirstElement()
		for first != nil && first.Tag != "summary" {
			first = first.NextElement()
		}
		if first == act {
			d := act.Parent
			if d.Has("open") {
				d.RemoveAttr("open")
			} else {
				d.SetAttr("open", "")
			}
			p.post(func() { p.simpleEvent(d, "toggle") })
		}
	case act.Tag == "button" || typ == "submit" || typ == "image" || typ == "reset":
		kind := typ
		if act.Tag == "button" {
			kind = webapi.ButtonType(act)
		}
		if f := act.Form(); f != nil {
			switch kind {
			case "submit", "image":
				p.Submit(f, act, true)
			case "reset":
				p.api.Reset(f)
			}
		}
	case typ == "file":
		p.Log("warn", "File inputs are not supported yet")
	}
}
