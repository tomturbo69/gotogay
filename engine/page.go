// Package engine runs pages: it loads documents and their resources, executes
// scripts, keeps style and layout up to date, dispatches input and paints.
package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"  // decoders
	_ "image/jpeg" //
	_ "image/png"  //
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/gfx"
	"gotogay/html"
	"gotogay/js"
	"gotogay/layout"
	"gotogay/paint"
	"gotogay/webapi"
)

// Page is a loaded document. It belongs to the goroutine of its loop.
type Page struct {
	view *View
	url  *url.URL
	doc  *dom.Document
	api  *webapi.Bindings
	css  *css.Engine
	tree *layout.Tree

	parser   *html.Parser
	inParser bool
	ctx      context.Context
	cancel   context.CancelFunc
	closed   bool

	// What has to be redone before the next frame.
	sheetsDirty, styleDirty, layoutDirty, paintDirty bool
	updating                                         bool

	sheets   map[string]*sheet // external style sheets and imports, by URL
	inline   map[*dom.Node]*inlineSheet
	blocking int // style sheets that scripts and rendering wait for
	resume   func()
	images   map[string]*picture
	loose    map[string][]*dom.Node // disconnected <img> elements waiting for a URL
	fonts    map[string]bool
	deferred []*pendingScript
	loading  int // resources that delay the load event
	state    string
	loaded   bool
	script   *dom.Node // currently executing
	written  *dom.Node // external script inserted by document.write

	scrollX, scrollY float64
	fragment         string // to scroll to after layout

	anims     map[*dom.Node]*animState
	animating bool

	focus     *dom.Node
	hover     *dom.Node
	pressed   *dom.Node
	pressHit  *paint.Hit
	mouse     [2]float64
	buttons   int
	clicks    int
	clickAt   time.Time
	clickPos  [2]float64
	drag      func(x, y float64) // active scroll bar, slider or selection drag
	caretAt   time.Time
	changed   string // value of the focused control when it got the focus
	undo      map[*dom.Node]*history
	popup     *popup
	scrolled  map[*dom.Node]bool // scroll events to fire
	frame     paint.Frame
	docID     int
	mouseMods [4]bool
}

type sheet struct {
	sheet *css.Sheet
	done  bool
}

type inlineSheet struct {
	src   string
	sheet *css.Sheet
}

type picture struct {
	img          *gfx.Image
	w, h         int
	done, failed bool
}

type pendingScript struct {
	n    *dom.Node
	src  string
	name string
	done bool
	err  error
}

func newPage(v *View, u *url.URL, src string) *Page {
	p := &Page{view: v, url: u, doc: dom.NewDocument(), css: css.NewEngine(), state: "loading",
		sheets: map[string]*sheet{}, inline: map[*dom.Node]*inlineSheet{}, images: map[string]*picture{}, fonts: map[string]bool{}, loose: map[string][]*dom.Node{},
		anims: map[*dom.Node]*animState{}, undo: map[*dom.Node]*history{}, scrolled: map[*dom.Node]bool{},
		sheetsDirty: true, styleDirty: true, layoutDirty: true, paintDirty: true}
	p.doc.URL = u.String()
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.api = webapi.New(js.New(), p.doc, p)
	p.doc.OnMutate, p.doc.OnInsert, p.doc.OnRemove = p.mutated, p.inserted, p.removed
	p.parser = html.NewParser(p.doc, src)
	v.fonts.ClearWeb()
	return p
}

func (p *Page) close() {
	if p.closed {
		return
	}
	p.api.Fire(nil, p.api.NewEvent("Event", "pagehide", nil))
	p.closed = true
	p.cancel()
}

// post runs f on the event loop unless the page has been closed.
func (p *Page) post(f func()) {
	p.view.loop.Post(func() {
		if !p.closed {
			f()
		}
	})
}

// ---- document changes

func (p *Page) mutated(n *dom.Node, attr string) {
	p.api.Mutated(n, attr)
	if attr == "src" || attr == "srcset" {
		if n.Tag == "img" {
			p.loadImage(n)
		} else if n.Tag == "script" && attr == "src" && !p.inParser {
			p.insertedScript(n)
		}
	}
	if n.Type == dom.CommentNode {
		return
	}
	switch n.Tag {
	case "style", "link":
		p.sheetsDirty = true
	case "base":
		p.sheetsDirty = true
	}
	p.styleDirty = true
	switch {
	case attr == "class", attr == "style", attr == "id", strings.HasPrefix(attr, "data-"), strings.HasPrefix(attr, "aria-"):
		// The new styles decide whether the layout changes.
	default:
		p.layoutDirty = true
	}
}

func (p *Page) inserted(n *dom.Node) {
	p.api.Inserted(n)
	n.Walk(func(c *dom.Node) bool {
		switch c.Tag {
		case "style", "link":
			p.sheetsDirty = true
			if c.Tag == "link" {
				p.linkSheet(c)
			}
		case "script":
			if !p.inParser {
				p.insertedScript(c)
			}
		case "img":
			if c.Aux == nil {
				p.loadImage(c)
			}
		case "input", "select", "textarea":
			c.SyncControl()
			if c.Has("autofocus") && p.focus == nil {
				p.post(func() {
					if p.focus == nil {
						p.setFocus(c, false)
					}
				})
			}
		}
		return true
	})
}

func (p *Page) removed(n, parent, before *dom.Node) {
	p.api.Removed(n, parent, before)
	if n.Type != dom.ElementNode {
		return
	}
	if p.focus != nil && n.Contains(p.focus) {
		p.focus.Focus, p.focus = false, nil
	}
	if p.hover != nil && n.Contains(p.hover) {
		p.hover = nil
	}
	if p.pressed != nil && n.Contains(p.pressed) {
		p.pressed, p.drag = nil, nil
	}
	n.Walk(func(c *dom.Node) bool {
		c.Hover, c.Active = false, false
		delete(p.anims, c)
		if c.Tag == "style" || c.Tag == "link" {
			p.sheetsDirty = true
			delete(p.inline, c)
		}
		return true
	})
}

// ---- resources

// fetch loads a resource for the page itself, delaying the load event.
func (p *Page) fetch(u string, done func(*webapi.Response, error)) {
	p.loading++
	p.request(webapi.Request{URL: u}, func(r *webapi.Response, err error) {
		if err == nil && r.Status >= 400 {
			err = fmt.Errorf("HTTP status %d", r.Status)
		}
		if err != nil {
			p.Log("error", fmt.Sprintf("Cannot load %s: %v", shorten(u), err))
		}
		done(r, err)
		p.loading--
		p.checkLoaded()
	})
}

func shorten(u string) string {
	if len(u) > 200 {
		return u[:200] + "…"
	}
	return u
}

func (p *Page) request(r webapi.Request, done func(*webapi.Response, error)) (cancel func()) {
	ctx, cancel := context.WithCancel(p.ctx)
	page := p.url
	go func() {
		res, err := p.view.net.Do(ctx, r, page)
		p.post(func() {
			cancelled := ctx.Err() != nil
			cancel()
			if !cancelled {
				done(res, err)
			}
		})
	}()
	return cancel
}

// linkSheet starts loading the style sheet of a <link>.
func (p *Page) linkSheet(n *dom.Node) *sheet {
	rel := strings.Fields(strings.ToLower(n.Get("rel")))
	ok := false
	for _, r := range rel {
		if r == "alternate" {
			return nil
		}
		ok = ok || r == "stylesheet"
	}
	if !ok || n.Get("href") == "" || n.Has("disabled") {
		return nil
	}
	return p.loadSheet(css.ResolveURL(p.doc.Base(), n.Get("href")), n)
}

func (p *Page) loadSheet(u string, n *dom.Node) *sheet {
	if s := p.sheets[u]; s != nil {
		return s
	}
	s := &sheet{}
	p.sheets[u] = s
	p.blocking++
	p.fetch(u, func(r *webapi.Response, err error) {
		s.done = true
		if err == nil {
			s.sheet = css.ParseSheet(decodeText(r, false), r.URL)
			for _, i := range s.sheet.Imports {
				p.loadSheet(i.URL, nil)
			}
		}
		p.sheetsDirty, p.styleDirty = true, true
		if n != nil {
			p.simpleEvent(n, map[bool]string{true: "load", false: "error"}[err == nil])
		}
		p.unblock()
	})
	return s
}

func (p *Page) unblock() {
	p.blocking--
	if p.blocking == 0 && p.resume != nil {
		f := p.resume
		p.resume = nil
		f()
	}
}

// collectSheets returns the active sheets in cascade order.
func (p *Page) collectSheets() []*css.Sheet {
	var out []*css.Sheet
	media := p.Media()
	var add func(s *css.Sheet, depth int)
	add = func(s *css.Sheet, depth int) {
		if s == nil || depth > 8 {
			return
		}
		for _, i := range s.Imports {
			if i.Media == "" || media.Match(i.Media) {
				add(p.loadSheet(i.URL, nil).sheet, depth+1)
			}
		}
		out = append(out, s)
		p.loadFonts(s)
	}
	p.doc.Walk(func(n *dom.Node) bool {
		if n.Tag != "style" && n.Tag != "link" || n.SVG && n.Tag == "link" {
			return true
		}
		if m := n.Get("media"); m != "" && !media.Match(m) {
			return true
		}
		if n.Tag == "link" {
			if s := p.linkSheet(n); s != nil {
				add(s.sheet, 0)
			}
			return true
		}
		if n.Has("disabled") {
			return true
		}
		src := n.Text()
		s := p.inline[n]
		if s == nil || s.src != src {
			s = &inlineSheet{src, css.ParseSheet(src, p.doc.Base())}
			p.inline[n] = s
		}
		add(s.sheet, 0)
		return true
	})
	return out
}

func (p *Page) loadFonts(s *css.Sheet) {
	for _, f := range s.FontFaces {
		key := fmt.Sprintf("%s|%d|%v|%v", f.Family, f.Weight, f.Italic, f.URLs)
		if p.fonts[key] || len(f.URLs) == 0 {
			continue
		}
		p.fonts[key] = true
		var try func(i int)
		try = func(i int) {
			if i == len(f.URLs) {
				return
			}
			p.fetch(f.URLs[i], func(r *webapi.Response, err error) {
				if err == nil {
					w := f.Weight
					if w == 0 {
						w = 400
					}
					if err = p.view.fonts.AddFont(f.Family, r.Body, w, w, f.Italic, nil); err == nil {
						p.styleDirty, p.layoutDirty = true, true
						return
					}
					p.Log("warn", fmt.Sprintf("Cannot use font %s: %v", shorten(f.URLs[i]), err))
				}
				try(i + 1)
			})
		}
		// Formats that cannot be used are skipped without loading them.
		start := 0
		for start < len(f.URLs)-1 && strings.Contains(strings.ToLower(f.URLs[start]), ".woff2") {
			start++
		}
		try(start)
	}
}

// imageURL selects the source of an <img>, considering srcset and <picture>.
func (p *Page) imageURL(n *dom.Node) string {
	pick := func(srcset, sizes string) string {
		m := p.Media()
		width := m.W
		for _, s := range strings.Split(sizes, ",") {
			s = strings.TrimSpace(s)
			if i := strings.LastIndex(s, ")"); i > 0 && strings.HasPrefix(s, "(") {
				if !m.Match(s[:i+1]) {
					continue
				}
				s = strings.TrimSpace(s[i+1:])
			}
			var v float64
			var unit string
			if k, _ := fmt.Sscanf(s, "%f%s", &v, &unit); k == 2 {
				switch unit {
				case "px":
					width = v
				case "vw":
					width = v * m.W / 100
				case "em", "rem":
					width = v * 16
				}
			}
			break
		}
		best, bd := "", 0.0
		for _, c := range strings.Split(srcset, ", ") {
			f := strings.Fields(strings.Trim(c, ", \n\t"))
			if len(f) == 0 {
				continue
			}
			d := 1.0
			if len(f) > 1 {
				v, _ := strconv.ParseFloat(f[1][:len(f[1])-1], 64)
				if d = v; strings.HasSuffix(f[1], "w") {
					d = v / math.Max(1, width)
				}
			}
			if best == "" || bd < m.DPR && d > bd || d >= m.DPR && d < bd {
				best, bd = f[0], d
			}
		}
		return best
	}
	src := ""
	if n.Parent != nil && n.Parent.Tag == "picture" {
		for c := n.Parent.FirstElement(); c != nil && c != n; c = c.NextElement() {
			t := c.Get("type")
			if c.Tag == "source" && (c.Get("media") == "" || p.Media().Match(c.Get("media"))) &&
				(t == "" || t == "image/png" || t == "image/jpeg" || t == "image/webp" || t == "image/gif") {
				if src = pick(c.Get("srcset"), c.Get("sizes")); src != "" {
					break
				}
			}
		}
	}
	if src == "" && n.Get("srcset") != "" {
		src = pick(n.Get("srcset"), n.Get("sizes"))
	}
	if src == "" {
		src = strings.TrimSpace(n.Get("src"))
	}
	if src == "" {
		return ""
	}
	return css.ResolveURL(p.doc.Base(), src)
}

// loadImage loads the image of an <img> and fires its events.
func (p *Page) loadImage(n *dom.Node) {
	u := p.imageURL(n)
	if u == "" {
		n.Aux = nil
		return
	}
	n.Aux = u
	pic := p.picture(u)
	if pic.done {
		p.post(func() { p.imageDone(n, u, pic) })
	} else if !n.Connected() {
		p.loose[u] = append(p.loose[u], n)
	}
}

func (p *Page) imageDone(n *dom.Node, u string, pic *picture) {
	if n.Aux != u {
		return
	}
	p.simpleEvent(n, map[bool]string{true: "error", false: "load"}[pic.failed])
}

const maxPixels = 100 << 20

func decodeImage(b []byte) (*image.RGBA, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width*c.Height > maxPixels {
		return nil, errors.New("the image is too large")
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	out := image.NewRGBA(image.Rect(0, 0, m.Bounds().Dx(), m.Bounds().Dy()))
	draw.Draw(out, out.Rect, m, m.Bounds().Min, draw.Src)
	return out, nil
}

// picture returns the image at a URL, starting to load it if necessary.
func (p *Page) picture(u string) *picture {
	if u == "" {
		return &picture{}
	}
	if pic := p.images[u]; pic != nil {
		return pic
	}
	pic := &picture{}
	p.images[u] = pic
	p.fetch(u, func(r *webapi.Response, err error) {
		finish := func(m *image.RGBA, err error) {
			pic.done = true
			if err != nil {
				pic.failed = true
				p.Log("warn", fmt.Sprintf("Cannot display %s: %v", shorten(u), err))
			} else {
				pic.img, pic.w, pic.h = gfx.NewImage(m), m.Rect.Dx(), m.Rect.Dy()
			}
			p.layoutDirty = true
			p.doc.Walk(func(n *dom.Node) bool {
				if n.Tag == "img" && n.Aux == u {
					p.imageDone(n, u, pic)
				}
				return true
			})
			for _, n := range p.loose[u] {
				if !n.Connected() {
					p.imageDone(n, u, pic)
				}
			}
			delete(p.loose, u)
		}
		if err != nil {
			finish(nil, err)
			return
		}
		p.loading++
		go func() {
			m, err := decodeImage(r.Body)
			p.post(func() {
				finish(m, err)
				p.loading--
				p.checkLoaded()
			})
		}()
	})
	return pic
}

// ---- parsing and scripts

// parse continues building the document until it has to wait.
func (p *Page) parse() {
	for !p.closed {
		s := p.written
		if p.written = nil; s == nil {
			p.inParser = true
			s = p.parser.Run()
			p.inParser = false
		}
		if s == nil {
			break
		}
		if !p.parsedScript(s) {
			return // parse is called again when the script has run
		}
	}
	p.finishParsing()
}

func scriptType(n *dom.Node) string {
	t := strings.ToLower(strings.TrimSpace(n.Get("type")))
	if i := strings.IndexByte(t, ';'); i >= 0 {
		t = t[:i]
	}
	switch t {
	case "", "text/javascript", "application/javascript", "text/ecmascript", "application/ecmascript", "application/x-javascript":
		return "classic"
	case "module":
		return "module"
	}
	return ""
}

// prepare checks whether a script element is to be executed.
func (p *Page) prepare(n *dom.Node) bool {
	if n.Started || n.SVG {
		return false
	}
	switch scriptType(n) {
	case "classic":
	case "module":
		n.Started = true
		p.Log("warn", "Module scripts are not supported; ignoring "+n.Get("src"))
		return false
	default:
		return false
	}
	return n.Has("src") || n.FirstChild != nil
}

// parsedScript handles a script found by the parser. It returns false if
// parsing has to wait.
func (p *Page) parsedScript(n *dom.Node) bool {
	if !p.prepare(n) {
		return true
	}
	n.Started = true
	if !n.Has("src") {
		if p.blocking > 0 {
			p.resume = func() {
				p.runScript(n, n.Text(), p.doc.URL)
				p.parse()
			}
			return false
		}
		p.runScript(n, n.Text(), p.doc.URL)
		return true
	}
	s := &pendingScript{n: n, name: css.ResolveURL(p.doc.Base(), n.Get("src"))}
	switch {
	case n.Has("async"):
		p.loadScript(s, func() { p.runPending(s) })
	case n.Has("defer"):
		p.deferred = append(p.deferred, s)
		p.loadScript(s, p.runDeferred)
	default:
		p.loadScript(s, func() {
			next := func() {
				p.runPending(s)
				p.parse()
			}
			if p.blocking > 0 {
				p.resume = next
				return
			}
			next()
		})
		return false
	}
	return true
}

func (p *Page) loadScript(s *pendingScript, done func()) {
	p.fetch(s.name, func(r *webapi.Response, err error) {
		s.done, s.err = true, err
		if err == nil {
			s.src = decodeText(r, false)
		}
		done()
	})
}

func (p *Page) runPending(s *pendingScript) {
	if s.err != nil {
		p.simpleEvent(s.n, "error")
		return
	}
	p.runScript(s.n, s.src, s.name)
	p.simpleEvent(s.n, "load")
}

func (p *Page) runScript(n *dom.Node, src, name string) {
	old := p.script
	p.script = n
	p.api.Run(src, name)
	p.script = old
}

// insertedScript handles scripts inserted by other scripts.
func (p *Page) insertedScript(n *dom.Node) {
	if !n.Connected() || !p.prepare(n) {
		return
	}
	n.Started = true
	if !n.Has("src") {
		p.runScript(n, n.Text(), p.doc.URL)
		return
	}
	s := &pendingScript{n: n, name: css.ResolveURL(p.doc.Base(), n.Get("src"))}
	p.loadScript(s, func() { p.runPending(s) })
}

func (p *Page) finishParsing() {
	if p.state != "loading" {
		return
	}
	p.setState("interactive")
	p.runDeferred()
}

// runDeferred runs deferred scripts in order once the document is complete.
func (p *Page) runDeferred() {
	if p.state != "interactive" || p.blocking > 0 && len(p.deferred) > 0 {
		if p.blocking > 0 && p.resume == nil && p.state == "interactive" {
			p.resume = p.runDeferred
		}
		return
	}
	for len(p.deferred) > 0 && p.deferred[0].done {
		s := p.deferred[0]
		p.deferred = p.deferred[1:]
		p.runPending(s)
	}
	if len(p.deferred) == 0 && !p.loaded {
		p.loaded = true
		e := p.api.NewEvent("Event", "DOMContentLoaded", nil)
		e.Bubbles = true
		p.api.Fire(p.doc.Node, e)
		p.post(p.checkLoaded)
	}
}

func (p *Page) setState(s string) {
	p.state = s
	p.api.Fire(p.doc.Node, p.api.NewEvent("Event", "readystatechange", nil))
}

// checkLoaded fires the load event when nothing is outstanding.
func (p *Page) checkLoaded() {
	if !p.loaded || p.loading > 0 || p.state == "complete" {
		return
	}
	// Style and layout may discover more images and fonts.
	p.update()
	if p.loading > 0 {
		return
	}
	p.setState("complete")
	p.api.Fire(nil, p.api.NewEvent("Event", "load", nil))
	p.api.Fire(nil, p.api.NewEvent("Event", "pageshow", nil))
}

func (p *Page) simpleEvent(n *dom.Node, typ string) { p.api.Fire(n, p.api.NewEvent("Event", typ, nil)) }

// ---- style and layout

func (p *Page) Media() css.Media {
	return css.Media{W: p.view.w / p.view.scale, H: p.view.h / p.view.scale, DPR: p.view.scale, Dark: p.view.dark}
}

// ready reports whether there is something worth showing yet.
func (p *Page) ready() bool {
	return p.doc.Body() != nil && (p.blocking == 0 || time.Since(p.view.navStart) > 3*time.Second)
}

func (p *Page) restyle() {
	if p.sheetsDirty {
		p.sheetsDirty = false
		p.css.Base = p.doc.Base()
		p.css.Update(p.collectSheets(), p.Media())
	}
	p.styleDirty = false
	root := p.doc.DocumentElement()
	if root == nil {
		return
	}
	same := !p.layoutDirty && p.tree != nil
	swap := map[*css.Style]*css.Style{}
	p.styleTree(root, nil, &same, swap)
	if !same {
		p.layoutDirty = true
	} else {
		for _, b := range p.tree.Boxes {
			swapStyles(b, swap)
		}
	}
	p.paintDirty = true
}

// styleTree computes styles below n. same is cleared if the layout may be
// affected; otherwise swap collects the replaced styles.
func (p *Page) styleTree(n *dom.Node, parent *css.Style, same *bool, swap map[*css.Style]*css.Style) {
	old, _ := n.Style.(*css.Style)
	s := p.computeStyle(n, parent)
	n.Style = s
	switch {
	case !*same:
	case old == nil, !css.SameLayout(old, s), len(old.Pseudos) > 0 || len(s.Pseudos) > 0:
		*same = false
	case (n.Control != nil || s.Display == "list-item") && old.Color != s.Color:
		*same = false // layout derives styles for the content of these
	default:
		swap[old] = s
	}
	if s.Display == "none" {
		return
	}
	for c := n.FirstElement(); c != nil; c = c.NextElement() {
		p.styleTree(c, s, same, swap)
	}
}

// update brings style and layout up to date.
func (p *Page) update() {
	if p.updating || p.doc.DocumentElement() == nil {
		return
	}
	p.updating = true
	defer func() { p.updating = false }()
	for range 3 { // loading of cached images can dirty the layout again
		if p.styleDirty || p.sheetsDirty {
			p.restyle()
		}
		if !p.layoutDirty && p.tree != nil {
			break
		}
		p.layoutDirty = false
		p.paintDirty = true
		m := p.Media()
		p.tree = layout.Build(p.doc, layout.Env{Fonts: p.view.fonts, ViewW: m.W, ViewH: m.H,
			Image: func(u string) (w, h float64, ok, failed bool) {
				pic := p.picture(u)
				return float64(pic.w), float64(pic.h), pic.done && !pic.failed, pic.failed
			}, ImageURL: p.imageURL})
		p.tree.Layout()
	}
	p.clampScroll()
	if p.fragment != "" && p.state != "loading" {
		p.scrollToFragment(p.fragment)
	}
}

func (p *Page) clampScroll() {
	if p.tree == nil || p.tree.Root == nil {
		return
	}
	x, y := p.maxScroll()
	if p.state != "loading" {
		p.scrollX, p.scrollY = clamp(p.scrollX, x), clamp(p.scrollY, y)
	}
	for n, b := range p.tree.Boxes {
		if (n.ScrollX != 0 || n.ScrollY != 0) && b.Scrolls() {
			mx, my := b.ScrollRange()
			n.ScrollX, n.ScrollY = clamp(n.ScrollX, mx), clamp(n.ScrollY, my)
		}
	}
	p.tree.Stick(p.scrollX, p.scrollY)
}

func clamp(v, hi float64) float64 {
	if !(v > 0) {
		return 0
	}
	return math.Min(v, math.Max(0, hi))
}

func (p *Page) maxScroll() (x, y float64) {
	m := p.Media()
	return math.Max(0, p.tree.W-m.W), math.Max(0, p.tree.H-m.H)
}

func (p *Page) image(u string) *gfx.Image { return p.picture(u).img }
