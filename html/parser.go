package html

import (
	"strings"

	"gotogay/dom"
)

// Parser builds a document incrementally. Run returns whenever a <script>
// element has been completed so that the caller can execute it (possibly
// calling Write) before parsing continues.
type Parser struct {
	doc  *dom.Document
	z    tokenizer
	open []*dom.Node
	// fmt is the list of active formatting elements; nil entries are markers.
	fmt []*dom.Node

	html, head, body *dom.Node
	headDone         bool
	form             *dom.Node
	fragment         bool
	skipNL           bool // drop one newline after <pre> or <textarea>
	inserting        int  // offset at which Write inserts text
}

func NewParser(doc *dom.Document, src string) *Parser {
	p := &Parser{doc: doc}
	src = strings.TrimPrefix(src, "\ufeff")
	p.z.src = normalizeNL(src)
	return p
}

func normalizeNL(s string) string {
	if strings.IndexByte(s, '\r') < 0 {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// Parse parses a complete document without running scripts.
func Parse(src string) *dom.Document {
	doc := dom.NewDocument()
	p := NewParser(doc, src)
	for p.Run() != nil {
	}
	return doc
}

// ParseFragment parses src as the content of an element with the given tag.
func ParseFragment(doc *dom.Document, context, src string) *dom.Node {
	root := doc.NewFragment()
	host := doc.NewElement(context)
	host.TemplateContent = nil
	p := &Parser{doc: doc, fragment: true, html: host, head: host, body: host, headDone: true}
	p.z.src = normalizeNL(src)
	p.open = []*dom.Node{host}
	if _, ok := rawText[context]; ok {
		p.z.rawTag = context
	}
	for p.Run() != nil {
	}
	for host.FirstChild != nil {
		root.Append(host.FirstChild)
	}
	return root
}

// Write inserts markup at the current position (document.write).
func (p *Parser) Write(s string) {
	at := p.z.pos + p.inserting
	s = normalizeNL(s)
	p.z.src = p.z.src[:at] + s + p.z.src[at:]
	p.inserting += len(s)
}

// RunWritten parses the text that has been inserted by Write as far as it is
// complete. Like Run, it returns at the end of script elements.
func (p *Parser) RunWritten() *dom.Node {
	src, at := p.z.src, p.z.pos+p.inserting
	s := src[p.z.pos:at]
	if i := strings.LastIndexByte(s, '<'); i > strings.LastIndexByte(s, '>') {
		s = s[:i] // an unfinished tag
	}
	l := strings.ToLower(s)
	for _, tag := range []string{"script", "style", "textarea", "title", "!--"} {
		if i := strings.LastIndex(l, "<"+tag); i >= 0 {
			end := "</" + tag
			if tag == "!--" {
				end = "-->"
			}
			if !strings.Contains(l[i:], end) {
				s = s[:i]
				l = l[:i]
			}
		}
	}
	if s == "" {
		return nil
	}
	p.z.src = src[:p.z.pos+len(s)]
	n := p.run()
	p.z.src = src
	p.inserting = at - p.z.pos
	return n
}

// Nested calls f, during which Write inserts before text that was written
// earlier but not parsed yet.
func (p *Parser) Nested(f func()) {
	outer := p.inserting
	p.inserting = 0
	f()
	p.inserting += outer
}

// Run parses until a script element is complete, which it returns, or until
// the end of input, when it returns nil.
func (p *Parser) Run() *dom.Node {
	p.inserting = 0
	n := p.run()
	if n == nil && !p.fragment {
		p.needBody()
	}
	return n
}

func (p *Parser) run() *dom.Node {
	for {
		t := p.z.next()
		switch t.kind {
		case tokEOF:
			return nil
		case tokText:
			p.text(t.data)
		case tokComment:
			n := p.doc.NewComment(t.data)
			if p.html == nil {
				p.doc.Append(n)
			} else {
				p.top().Append(n)
			}
		case tokDoctype:
			if p.html == nil && !p.fragment {
				p.doc.Append(&dom.Node{Type: dom.DoctypeNode, Data: t.data, Doc: p.doc})
			}
		case tokStart:
			p.start(t)
		case tokEnd:
			if s := p.end(t.data); s != nil {
				return s
			}
		}
	}
}

func (p *Parser) top() *dom.Node {
	n := p.open[len(p.open)-1]
	if n.TemplateContent != nil {
		return n.TemplateContent
	}
	return n
}
func (p *Parser) cur() *dom.Node { return p.open[len(p.open)-1] }
func (p *Parser) pop()           { p.open = p.open[:len(p.open)-1] }
func (p *Parser) push(n *dom.Node) {
	p.open = append(p.open, n)
}

func (p *Parser) needHTML() {
	if p.html == nil {
		if p.doc.FirstChild == nil || p.doc.FirstChild.Type != dom.DoctypeNode {
			p.doc.Quirks = true
		}
		p.html = p.doc.NewElement("html")
		p.doc.Append(p.html)
		p.push(p.html)
	}
}
func (p *Parser) needHead() {
	p.needHTML()
	if p.head == nil {
		p.head = p.doc.NewElement("head")
		p.html.Append(p.head)
		p.push(p.head)
	}
}
func (p *Parser) closeHead() {
	p.needHead()
	if !p.headDone {
		p.headDone = true
		for len(p.open) > 1 {
			p.pop()
		}
	}
}
func (p *Parser) needBody() {
	if p.body == nil {
		p.closeHead()
		p.body = p.doc.NewElement("body")
		p.html.Append(p.body)
		p.push(p.body)
	}
}

func (p *Parser) inTemplate() bool {
	for _, n := range p.open {
		if n.Tag == "template" {
			return true
		}
	}
	return false
}

func newSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, t := range strings.Fields(s) {
		m[t] = true
	}
	return m
}

var (
	headTags   = newSet("base link meta title style script noscript template")
	closesP    = newSet("address article aside blockquote center details dialog dir div dl fieldset figcaption figure footer form h1 h2 h3 h4 h5 h6 header hgroup hr main menu nav ol p pre search section summary ul listing table")
	formatting = newSet("a b big code em font i nobr s small strike strong tt u")
	headings   = newSet("h1 h2 h3 h4 h5 h6")
	impliedEnd = newSet("dd dt li optgroup option p rb rp rt rtc")
	scopeStop  = newSet("applet caption html table td th marquee object template")
	special    = newSet("address article aside base blockquote body br button caption center col colgroup dd details dir div dl dt embed fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hr html iframe img input li link main menu meta nav noscript ol p param plaintext pre script section select source style summary table tbody td template textarea tfoot th thead title tr track ul wbr")
	tableCtx   = newSet("table tbody thead tfoot tr")
	markerTags = newSet("applet object marquee template td th caption")
	svgCase    = map[string]string{"viewbox": "viewBox", "preserveaspectratio": "preserveAspectRatio"}
)

func (p *Parser) inScope(tag string, extraStop ...string) bool {
	for i := len(p.open) - 1; i >= 0; i-- {
		t := p.open[i].Tag
		if t == tag {
			return true
		}
		if scopeStop[t] {
			return false
		}
		for _, x := range extraStop {
			if t == x {
				return false
			}
		}
	}
	return false
}

// popTo pops up to and including the nearest element with the given tag.
func (p *Parser) popTo(tag string) {
	for len(p.open) > 1 {
		t := p.cur().Tag
		p.pop()
		if t == tag {
			return
		}
	}
}

func (p *Parser) implied(except string) {
	for len(p.open) > 1 && impliedEnd[p.cur().Tag] && p.cur().Tag != except {
		p.pop()
	}
}

func (p *Parser) closeP() {
	if p.inScope("p", "button") {
		p.implied("p")
		p.popTo("p")
	}
}

func (p *Parser) text(s string) {
	if p.skipNL {
		p.skipNL = false
		s = strings.TrimPrefix(s, "\n")
	}
	if s == "" {
		return
	}
	if p.body == nil {
		cur := ""
		if len(p.open) > 0 {
			cur = p.cur().Tag
		}
		if _, raw := rawText[cur]; !raw && cur != "template" && !p.inTemplate() {
			trimmed := strings.TrimLeft(s, " \t\n\f")
			if trimmed == "" {
				return
			}
			s = trimmed
			p.needBody()
		}
	}
	if tableCtx[p.cur().Tag] {
		if strings.TrimSpace(s) != "" {
			p.reconstruct()
			parent, ref := p.insertionPoint()
			appendText(parent, ref, s, p.doc)
			return
		}
		appendText(p.top(), nil, s, p.doc)
		return
	}
	p.reconstruct()
	appendText(p.top(), nil, s, p.doc)
}

func appendText(parent, ref *dom.Node, s string, doc *dom.Document) {
	last := parent.LastChild
	if ref != nil {
		last = ref.Prev
	}
	if last != nil && last.Type == dom.TextNode {
		last.SetData(last.Data + s)
		return
	}
	parent.InsertBefore(doc.NewText(s), ref)
}

// insertionPoint implements foster parenting: content that may not appear
// directly inside a table is placed before it.
func (p *Parser) insertionPoint() (parent, ref *dom.Node) {
	if tableCtx[p.cur().Tag] {
		for i := len(p.open) - 1; i > 0; i-- {
			if p.open[i].Tag == "table" {
				if t := p.open[i]; t.Parent != nil {
					return t.Parent, t
				}
				return p.open[i-1], nil
			}
		}
	}
	return p.top(), nil
}

func (p *Parser) make(t token) *dom.Node {
	n := p.doc.NewElement(t.data)
	n.Attrs = t.attrs
	return n
}

func (p *Parser) insert(t token) *dom.Node {
	n := p.make(t)
	var parent, ref *dom.Node
	if tableParts[t.data] {
		parent = p.top()
	} else {
		parent, ref = p.insertionPoint()
	}
	p.push(n)
	parent.InsertBefore(n, ref)
	return n
}

var tableParts = newSet("caption colgroup col tbody thead tfoot tr td th style script template form")

func (p *Parser) start(t token) {
	p.skipNL = false
	tag := t.data
	if len(p.open) > 0 && p.cur().SVG {
		p.foreign(t)
		return
	}
	switch tag {
	case "html":
		p.needHTML()
		if !p.fragment {
			for _, a := range t.attrs {
				if !p.html.Has(a.Name) {
					p.html.SetAttr(a.Name, a.Value)
				}
			}
		}
		return
	case "head":
		if p.head == nil {
			p.needHTML()
			p.head = p.make(t)
			p.html.Append(p.head)
			p.push(p.head)
		}
		return
	case "body":
		if p.body == nil {
			p.closeHead()
			p.body = p.make(t)
			p.html.Append(p.body)
			p.push(p.body)
		} else if !p.fragment {
			for _, a := range t.attrs {
				if !p.body.Has(a.Name) {
					p.body.SetAttr(a.Name, a.Value)
				}
			}
		}
		return
	}
	if p.body == nil && !p.inTemplate() {
		if headTags[tag] {
			p.needHead()
			if p.headDone { // e.g. <script> between </head> and <body>
				p.push(p.head)
				defer func() {
					for i, n := range p.open {
						if n == p.head {
							p.open = append(p.open[:i], p.open[i+1:]...)
							break
						}
					}
				}()
			}
		} else {
			p.needBody()
		}
	}

	if tablePart[tag] && !p.tableContext() {
		return
	}
	if closesP[tag] && !(tag == "table" && p.doc.Quirks) {
		p.closeP()
	}
	switch {
	case headings[tag]:
		if headings[p.cur().Tag] {
			p.pop()
		}
	case tag == "li":
		p.closeItem("li")
	case tag == "dd" || tag == "dt":
		p.closeItem("dd", "dt")
	case tag == "option" || tag == "optgroup":
		if p.cur().Tag == "option" {
			p.pop()
		}
		if tag == "optgroup" && p.cur().Tag == "optgroup" {
			p.pop()
		}
	case tag == "button":
		if p.inScope("button") {
			p.implied("")
			p.popTo("button")
		}
	case tag == "form":
		if p.form != nil && !p.inTemplate() {
			return
		}
	case tag == "a":
		if p.activeIndex("a") >= 0 {
			p.adoption("a")
		}
	case tag == "nobr":
		if p.inScope("nobr") {
			p.adoption("nobr")
		}
	case tag == "image":
		t.data, tag = "img", "img"
	case tag == "rt" || tag == "rp":
		p.implied("")
	case tag == "table":
		if p.cur().Tag == "table" {
			p.popTo("table")
		}
	case tag == "caption" || tag == "colgroup" || tag == "tbody" || tag == "thead" || tag == "tfoot":
		p.clearToTable("table", "template")
	case tag == "col":
		p.clearToTable("colgroup", "table", "template")
		if p.cur().Tag == "table" {
			p.insert(token{data: "colgroup"})
		}
	case tag == "tr":
		p.clearToTable("tbody", "thead", "tfoot", "table", "template")
		if p.cur().Tag == "table" {
			p.insert(token{data: "tbody"})
		}
	case tag == "td" || tag == "th":
		p.clearToTable("tr", "tbody", "thead", "tfoot", "table", "template")
		if p.cur().Tag == "table" {
			p.insert(token{data: "tbody"})
		}
		if c := p.cur().Tag; c == "tbody" || c == "thead" || c == "tfoot" {
			p.insert(token{data: "tr"})
		}
	}

	if formatting[tag] {
		p.reconstruct()
		p.fmt = append(p.fmt, p.insert(t))
		return
	}
	if !special[tag] || tag == "br" || tag == "img" || tag == "input" || tag == "button" || tag == "select" || tag == "textarea" {
		p.reconstruct()
	}
	if tag == "svg" || tag == "math" {
		p.foreign(t)
		return
	}
	n := p.insert(t)
	switch {
	case dom.IsVoid(tag):
		p.pop()
	case tag == "form":
		p.form = n
	case tag == "pre" || tag == "listing":
		p.skipNL = true
	case markerTags[tag]:
		p.fmt = append(p.fmt, nil)
	}
	if _, ok := rawText[tag]; ok {
		p.z.rawTag = tag
		p.skipNL = tag == "textarea"
	}
}

// foreign inserts an element of an <svg> or <math> subtree.
func (p *Parser) foreign(t token) {
	n := p.make(t)
	n.SVG = true
	n.Control, n.TemplateContent = nil, nil
	for i, a := range n.Attrs {
		if c, ok := svgCase[a.Name]; ok {
			n.Attrs[i].Name = c
		}
	}
	parent, ref := p.insertionPoint()
	parent.InsertBefore(n, ref)
	if !t.selfClose {
		p.push(n)
	}
	p.z.cdata = p.cur().SVG
}

var tablePart = newSet("caption colgroup col tbody thead tfoot tr td th")

// tableContext reports whether table parts are meaningful at this point;
// elsewhere their tags are ignored.
func (p *Parser) tableContext() bool {
	for _, n := range p.open {
		if n.Tag == "table" || n.Tag == "template" || tablePart[n.Tag] {
			return true
		}
	}
	return false
}

func (p *Parser) closeItem(tags ...string) {
	for i := len(p.open) - 1; i > 0; i-- {
		t := p.open[i].Tag
		for _, x := range tags {
			if t == x {
				p.implied(t)
				p.popTo(t)
				p.closeP()
				return
			}
		}
		if special[t] && t != "address" && t != "div" && t != "p" {
			break
		}
	}
	p.closeP()
}

// clearToTable pops until the current node is one of the stop tags, but only
// when such a node is open.
func (p *Parser) clearToTable(stop ...string) {
	for i := len(p.open) - 1; i >= 0; i-- {
		for _, s := range stop {
			if p.open[i].Tag == s {
				for j := len(p.open) - 1; j > i; j-- {
					if markerTags[p.open[j].Tag] {
						p.clearMarker()
					}
				}
				p.open = p.open[:i+1]
				return
			}
		}
		if p.open[i].Tag == "table" {
			return
		}
	}
}

func (p *Parser) clearMarker() {
	for len(p.fmt) > 0 {
		n := p.fmt[len(p.fmt)-1]
		p.fmt = p.fmt[:len(p.fmt)-1]
		if n == nil {
			return
		}
	}
}

// end handles an end tag, returning the element if it completes a script.
func (p *Parser) end(tag string) *dom.Node {
	p.skipNL = false
	if len(p.open) == 0 {
		if tag == "br" {
			p.start(token{kind: tokStart, data: tag})
		}
		return nil
	}
	if p.cur().SVG {
		for i := len(p.open) - 1; i > 0 && p.open[i].SVG; i-- {
			if p.open[i].Tag == tag {
				p.open = p.open[:i]
				break
			}
		}
		p.z.cdata = p.cur().SVG
		return nil
	}
	switch {
	case tag == "head":
		if p.head != nil && !p.headDone {
			p.closeHead()
		}
		return nil
	case tag == "body" || tag == "html":
		// Content after </body> still belongs to the body.
		return nil
	case tag == "p":
		if !p.inScope("p", "button") {
			p.start(token{kind: tokStart, data: "p"})
		}
		p.closeP()
		return nil
	case tag == "br":
		p.start(token{kind: tokStart, data: "br"})
		return nil
	case formatting[tag]:
		p.adoption(tag)
		return nil
	case tag == "form" && !p.inTemplate():
		f := p.form
		p.form = nil
		for i, n := range p.open {
			if n == f {
				p.implied("")
				p.open = append(p.open[:i:i], p.open[i+1:]...)
				break
			}
		}
		return nil
	case headings[tag]:
		for i := len(p.open) - 1; i > 0 && !scopeStop[p.open[i].Tag]; i-- {
			if headings[p.open[i].Tag] {
				p.open = p.open[:i]
				break
			}
		}
		return nil
	case tableCtx[tag] || tag == "td" || tag == "th" || tag == "caption":
		// Table structure closes anything left open inside it.
		for i := len(p.open) - 1; i > 0; i-- {
			t := p.open[i].Tag
			if t == tag {
				p.clearToTable(tag)
				if markerTags[tag] {
					p.clearMarker()
				}
				p.pop()
				return nil
			}
			if t == "table" || t == "template" {
				return nil
			}
		}
		return nil
	}
	if closesP[tag] || tag == "button" || tag == "li" || tag == "dd" || tag == "dt" {
		// Block-level elements also close open ones inside of them.
		for i := len(p.open) - 1; i > 0; i-- {
			switch t := p.open[i].Tag; {
			case t == tag:
				p.open = p.open[:i]
				return nil
			case scopeStop[t], tag == "li" && (t == "ul" || t == "ol"):
				return nil
			}
		}
		return nil
	}
	for i := len(p.open) - 1; i > 0; i-- {
		n := p.open[i]
		if n.Tag == tag {
			p.open = p.open[:i]
			if markerTags[tag] {
				p.clearMarker()
			}
			if tag == "script" && !p.fragment {
				return n
			}
			return nil
		}
		if special[n.Tag] && !(impliedEnd[n.Tag] && special[tag]) {
			return nil
		}
	}
	return nil
}

func (p *Parser) activeIndex(tag string) int {
	for i := len(p.fmt) - 1; i >= 0 && p.fmt[i] != nil; i-- {
		if p.fmt[i].Tag == tag {
			return i
		}
	}
	return -1
}

func (p *Parser) openIndex(n *dom.Node) int {
	for i := len(p.open) - 1; i >= 0; i-- {
		if p.open[i] == n {
			return i
		}
	}
	return -1
}

// reconstruct reopens formatting elements that were closed implicitly.
func (p *Parser) reconstruct() {
	i := len(p.fmt)
	for i > 0 && p.fmt[i-1] != nil && p.openIndex(p.fmt[i-1]) < 0 {
		i--
	}
	for ; i < len(p.fmt); i++ {
		old := p.fmt[i]
		p.fmt[i] = p.insert(token{data: old.Tag, attrs: append([]dom.Attr(nil), old.Attrs...)})
	}
}

// adoption is the "adoption agency algorithm", which repairs misnested
// formatting such as <b><p></b></p>.
func (p *Parser) adoption(tag string) {
	for range 8 {
		fi := p.activeIndex(tag)
		if fi < 0 {
			for i := len(p.open) - 1; i > 0; i-- {
				if p.open[i].Tag == tag {
					p.open = p.open[:i]
					return
				}
				if special[p.open[i].Tag] {
					return
				}
			}
			return
		}
		f := p.fmt[fi]
		oi := p.openIndex(f)
		if oi < 0 {
			p.fmt = append(p.fmt[:fi], p.fmt[fi+1:]...)
			return
		}
		fb := -1
		for i := oi + 1; i < len(p.open); i++ {
			if special[p.open[i].Tag] {
				fb = i
				break
			}
		}
		if fb < 0 {
			p.open = p.open[:oi]
			p.fmt = append(p.fmt[:fi], p.fmt[fi+1:]...)
			return
		}
		furthest, ancestor := p.open[fb], p.open[oi-1]
		last, bookmark := furthest, fi
		for i := fb - 1; i > oi; i-- {
			node := p.open[i]
			ai := -1
			for k, a := range p.fmt {
				if a == node {
					ai = k
				}
			}
			if ai < 0 {
				p.open = append(p.open[:i], p.open[i+1:]...)
				continue
			}
			clone := node.Clone(false)
			p.fmt[ai], p.open[i] = clone, clone
			if last == furthest {
				bookmark = ai + 1
			}
			clone.Append(last)
			last = clone
		}
		if tableCtx[ancestor.Tag] {
			parent, ref := p.insertionPointFor(ancestor)
			parent.InsertBefore(last, ref)
		} else {
			ancestor.Append(last)
		}
		clone := f.Clone(false)
		for furthest.FirstChild != nil {
			clone.Append(furthest.FirstChild)
		}
		furthest.Append(clone)
		// Replace f in both lists.
		p.fmt = append(p.fmt[:bookmark], append([]*dom.Node{clone}, p.fmt[bookmark:]...)...)
		for i, a := range p.fmt {
			if a == f {
				p.fmt = append(p.fmt[:i], p.fmt[i+1:]...)
				break
			}
		}
		oi = p.openIndex(f)
		p.open = append(p.open[:oi], p.open[oi+1:]...)
		at := p.openIndex(furthest) + 1
		p.open = append(p.open[:at], append([]*dom.Node{clone}, p.open[at:]...)...)
	}
}

func (p *Parser) insertionPointFor(n *dom.Node) (parent, ref *dom.Node) {
	t := n.Closest("table")
	if t == nil || t.Parent == nil {
		return n, nil
	}
	return t.Parent, t
}
