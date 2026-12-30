package webapi

import (
	"slices"
	"strings"
	"unicode/utf16"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/html"
	"gotogay/js"
)

func (b *Bindings) data(n *dom.Node) *nodeData {
	if d, ok := n.Wrapper.(*nodeData); ok {
		return d
	}
	class := "Node"
	switch n.Type {
	case dom.TextNode:
		class = "Text"
	case dom.CommentNode:
		class = "Comment"
	case dom.DocumentNode:
		class = "HTMLDocument"
	case dom.DoctypeNode:
		class = "DocumentType"
	case dom.FragmentNode:
		class = "DocumentFragment"
	case dom.ElementNode:
		switch c, ok := b.tags[n.Tag]; {
		case n.SVG:
			class = "SVGElement"
		case ok:
			class = c
		case strings.Contains(n.Tag, "-"):
			class = "HTMLElement"
		default:
			class = "HTMLUnknownElement"
		}
	}
	d := &nodeData{obj: b.RT.NewObject(b.protos[class])}
	d.obj.SetData(n)
	d.obj.SetClass(class)
	if n.Tag == "form" {
		d.obj.SetExotic(formNames{b, n})
	}
	n.Wrapper = d
	return d
}

// wrap returns the object for a node, or null.
func (b *Bindings) wrap(n *dom.Node) js.Value {
	if n == nil {
		return js.Null
	}
	return b.data(n).obj.Value()
}

// formNames makes the controls of a form its properties.
type formNames struct {
	b *Bindings
	n *dom.Node
}

func (f formNames) GetOwn(_ *js.Runtime, k string) (js.Value, bool) {
	for _, c := range f.n.Controls() {
		if k != "" && (c.Get("name") == k || c.Get("id") == k) {
			return f.b.wrap(c), true
		}
	}
	return js.Undefined, false
}
func (formNames) SetOwn(*js.Runtime, string, js.Value) bool { return false }
func (formNames) DeleteOwn(*js.Runtime, string) bool        { return false }
func (formNames) Keys(*js.Runtime) []string                 { return nil }

// Wrap returns the JavaScript object that represents a node.
func (b *Bindings) Wrap(n *dom.Node) js.Value { return b.wrap(n) }

// list is an array-like view of nodes, live if version is used.
type list struct {
	b       *Bindings
	get     func() []*dom.Node
	doc     *dom.Document
	version uint64
	nodes   []*dom.Node
	valid   bool
	named   bool // HTMLCollection: accessible by id and name
}

func (l *list) items() []*dom.Node {
	if l.get != nil && (!l.valid || l.version != l.doc.Version) {
		l.nodes, l.version, l.valid = l.get(), l.doc.Version, true
	}
	return l.nodes
}

func (l *list) byName(k string) *dom.Node {
	if l.named && k != "" {
		for _, n := range l.items() {
			if n.Get("id") == k || n.Get("name") == k {
				return n
			}
		}
	}
	return nil
}

func index(k string) (int, bool) {
	if k == "" || len(k) > 9 {
		return 0, false
	}
	n := 0
	for _, c := range []byte(k) {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, len(k) == 1 || k[0] != '0'
}

func (l *list) GetOwn(rt *js.Runtime, k string) (js.Value, bool) {
	if i, ok := index(k); ok {
		if n := l.items(); i < len(n) {
			return l.b.wrap(n[i]), true
		}
		return js.Undefined, false
	}
	if n := l.byName(k); n != nil {
		return l.b.wrap(n), true
	}
	return js.Undefined, false
}
func (l *list) SetOwn(_ *js.Runtime, k string, _ js.Value) bool { _, ok := index(k); return ok }
func (l *list) DeleteOwn(*js.Runtime, string) bool              { return false }
func (l *list) Keys(rt *js.Runtime) []string {
	out := make([]string, len(l.items()))
	for i := range out {
		out[i] = rt.ToString(js.Int(i))
	}
	return out
}

func (b *Bindings) list(class string, l *list) js.Value {
	l.b, l.named = b, class != "NodeList"
	o := b.RT.NewObject(b.protos[class])
	o.SetData(l)
	o.SetExotic(l)
	return o.Value()
}

func (b *Bindings) static(nodes []*dom.Node) js.Value { return b.list("NodeList", &list{nodes: nodes}) }

func (b *Bindings) live(n *dom.Node, class, key string, get func() []*dom.Node) js.Value {
	d := b.data(n)
	if v, ok := d.aux[key]; ok {
		return v
	}
	v := b.list(class, &list{get: get, doc: n.Doc})
	b.cache(d, key, v)
	return v
}

func (b *Bindings) cache(d *nodeData, key string, v js.Value) {
	if d.aux == nil {
		d.aux = map[string]js.Value{}
	}
	d.aux[key] = v
}

func (b *Bindings) selector(s string) []css.Selector {
	l, err := css.ParseSelectors(s)
	if err != nil {
		b.fail("SyntaxError", "'"+s+"' is not a valid selector.")
	}
	return l
}

// insert adds a node after validating the tree constraints.
func (b *Bindings) insert(parent, c, ref *dom.Node) {
	switch {
	case parent.Type != dom.ElementNode && parent.Type != dom.DocumentNode && parent.Type != dom.FragmentNode, c.Type == dom.DocumentNode:
		b.fail("HierarchyRequestError", "This node type cannot be inserted here.")
	case c.Contains(parent):
		b.fail("HierarchyRequestError", "The new child element contains the parent.")
	case ref != nil && ref.Parent != parent:
		b.fail("NotFoundError", "The node before which the new node is to be inserted is not a child of this node.")
	case parent.Type == dom.DocumentNode && (c.Type == dom.TextNode || c.Type == dom.ElementNode && parent.FirstElement() != nil && parent.FirstElement() != c):
		b.fail("HierarchyRequestError", "Only one element is allowed in a document.")
	}
	parent.InsertBefore(c, ref)
}

// nodesFrom converts arguments of append() and similar to one node.
func (b *Bindings) nodesFrom(doc *dom.Document, args []js.Value) *dom.Node {
	if len(args) == 1 {
		if n := b.node(args[0]); n != nil {
			return n
		}
	}
	f := doc.NewFragment()
	for _, a := range args {
		n := b.node(a)
		if n == nil {
			n = doc.NewText(b.RT.ToString(a))
		} else if n.Contains(f) || n.Type == dom.DocumentNode {
			b.fail("HierarchyRequestError", "This node cannot be inserted here.")
		}
		f.Append(n)
	}
	return f
}

func (b *Bindings) fragment(context *dom.Node, src string) *dom.Node {
	tag := context.Tag
	if tag == "" || tag == "html" {
		tag = "body"
	}
	f := html.ParseFragment(context.Doc, tag, src)
	f.Walk(func(n *dom.Node) bool {
		n.Started = n.Tag == "script" // never runs
		return true
	})
	return f
}

func (b *Bindings) setInner(n *dom.Node, src string) {
	dst := n
	if n.TemplateContent != nil {
		dst = n.TemplateContent
	}
	f := b.fragment(n, src)
	dst.RemoveChildren()
	dst.Append(f)
}

func descendants(n *dom.Node, ok func(*dom.Node) bool) []*dom.Node {
	return n.FindAll(func(c *dom.Node) bool { return c != n && c.Type == dom.ElementNode && ok(c) })
}

func (b *Bindings) nodes() {
	rt := b.RT
	node := b.class("Node", "EventTarget", nil)
	for i, name := range []string{"ELEMENT_NODE", "ATTRIBUTE_NODE", "TEXT_NODE", "", "", "", "", "COMMENT_NODE", "DOCUMENT_NODE", "DOCUMENT_TYPE_NODE", "DOCUMENT_FRAGMENT_NODE"} {
		if name != "" {
			node.Set(rt, name, js.Int(i+1))
			rt.Global.Get(rt, "Node").Object().Set(rt, name, js.Int(i+1))
		}
	}
	str := func(f func(n *dom.Node) string) getter { return func(n *dom.Node) js.Value { return js.Str(f(n)) } }
	rel := func(f func(n *dom.Node) *dom.Node) getter { return func(n *dom.Node) js.Value { return b.wrap(f(n)) } }
	b.prop(node, "nodeType", func(n *dom.Node) js.Value { return js.Int(int(n.Type)) }, nil)
	b.prop(node, "nodeName", str(func(n *dom.Node) string {
		switch n.Type {
		case dom.ElementNode:
			return tagName(n)
		case dom.TextNode:
			return "#text"
		case dom.CommentNode:
			return "#comment"
		case dom.DocumentNode:
			return "#document"
		case dom.FragmentNode:
			return "#document-fragment"
		}
		return n.Data
	}), nil)
	isData := func(n *dom.Node) bool { return n.Type == dom.TextNode || n.Type == dom.CommentNode }
	setData := func(n *dom.Node, v js.Value) {
		if isData(n) {
			if v.IsNullish() {
				v = js.Str("")
			}
			n.SetData(rt.ToString(v))
		}
	}
	b.prop(node, "nodeValue", func(n *dom.Node) js.Value {
		if isData(n) {
			return js.Str(n.Data)
		}
		return js.Null
	}, setData)
	b.prop(node, "textContent", func(n *dom.Node) js.Value {
		switch {
		case isData(n):
			return js.Str(n.Data)
		case n.Type == dom.DocumentNode || n.Type == dom.DoctypeNode:
			return js.Null
		}
		return js.Str(n.Text())
	}, func(n *dom.Node, v js.Value) {
		switch {
		case isData(n):
			setData(n, v)
		case n.Type == dom.ElementNode || n.Type == dom.FragmentNode:
			s := ""
			if !v.IsNullish() {
				s = rt.ToString(v)
			}
			n.SetText(s)
		}
	})
	b.prop(node, "parentNode", rel(func(n *dom.Node) *dom.Node { return n.Parent }), nil)
	b.prop(node, "parentElement", rel((*dom.Node).ParentElement), nil)
	b.prop(node, "firstChild", rel(func(n *dom.Node) *dom.Node { return n.FirstChild }), nil)
	b.prop(node, "lastChild", rel(func(n *dom.Node) *dom.Node { return n.LastChild }), nil)
	b.prop(node, "previousSibling", rel(func(n *dom.Node) *dom.Node { return n.Prev }), nil)
	b.prop(node, "nextSibling", rel(func(n *dom.Node) *dom.Node { return n.Next }), nil)
	b.prop(node, "ownerDocument", func(n *dom.Node) js.Value {
		if n.Type == dom.DocumentNode || n.Doc == nil {
			return js.Null
		}
		return b.wrap(n.Doc.Node)
	}, nil)
	b.prop(node, "isConnected", func(n *dom.Node) js.Value { return js.Bool(n.Connected()) }, nil)
	b.prop(node, "baseURI", str(b.base), nil)
	b.prop(node, "childNodes", func(n *dom.Node) js.Value {
		return b.live(n, "NodeList", "childNodes", func() []*dom.Node {
			var l []*dom.Node
			for c := n.FirstChild; c != nil; c = c.Next {
				l = append(l, c)
			}
			return l
		})
	}, nil)
	b.method(node, "hasChildNodes", 0, func(n *dom.Node, _ []js.Value) js.Value { return js.Bool(n.FirstChild != nil) })
	b.method(node, "getRootNode", 0, func(n *dom.Node, _ []js.Value) js.Value { return b.wrap(n.Root()) })
	b.method(node, "contains", 1, func(n *dom.Node, a []js.Value) js.Value {
		o := b.node(js.Arg(a, 0))
		return js.Bool(o != nil && n.Contains(o))
	})
	b.method(node, "isSameNode", 1, func(n *dom.Node, a []js.Value) js.Value { return js.Bool(b.node(js.Arg(a, 0)) == n) })
	b.method(node, "isEqualNode", 1, func(n *dom.Node, a []js.Value) js.Value {
		o := b.node(js.Arg(a, 0))
		return js.Bool(o != nil && o.Type == n.Type && o.OuterHTML() == n.OuterHTML())
	})
	b.method(node, "compareDocumentPosition", 1, func(n *dom.Node, a []js.Value) js.Value {
		o := b.needNode(a, 0, "compareDocumentPosition")
		switch {
		case o == n:
			return js.Int(0)
		case o.Root() != n.Root():
			return js.Int(1 | 32 | 4)
		case n.Contains(o):
			return js.Int(16 | 4)
		case o.Contains(n):
			return js.Int(8 | 2)
		}
		first := n.Root().Find(func(c *dom.Node) bool { return c == n || c == o })
		if first == n {
			return js.Int(4)
		}
		return js.Int(2)
	})
	b.method(node, "appendChild", 1, func(n *dom.Node, a []js.Value) js.Value {
		c := b.needNode(a, 0, "appendChild")
		b.insert(n, c, nil)
		return a[0]
	})
	b.method(node, "insertBefore", 2, func(n *dom.Node, a []js.Value) js.Value {
		b.insert(n, b.needNode(a, 0, "insertBefore"), b.node(js.Arg(a, 1)))
		return a[0]
	})
	b.method(node, "removeChild", 1, func(n *dom.Node, a []js.Value) js.Value {
		c := b.needNode(a, 0, "removeChild")
		if c.Parent != n {
			b.fail("NotFoundError", "The node to be removed is not a child of this node.")
		}
		c.Remove()
		return a[0]
	})
	b.method(node, "replaceChild", 2, func(n *dom.Node, a []js.Value) js.Value {
		c, old := b.needNode(a, 0, "replaceChild"), b.needNode(a, 1, "replaceChild")
		if old.Parent != n {
			b.fail("NotFoundError", "The node to be replaced is not a child of this node.")
		}
		if c != old {
			next := old.Next
			if next == c {
				next = c.Next
			}
			if c.Contains(n) {
				b.fail("HierarchyRequestError", "The new child element contains the parent.")
			}
			old.Remove()
			b.insert(n, c, next)
		}
		return a[1]
	})
	b.method(node, "cloneNode", 1, func(n *dom.Node, a []js.Value) js.Value {
		c := n.Clone(js.Arg(a, 0).Truthy())
		return b.wrap(c)
	})
	b.method(node, "normalize", 0, func(n *dom.Node, _ []js.Value) js.Value {
		for _, t := range n.FindAll(func(c *dom.Node) bool { return c.Type == dom.TextNode }) {
			if t.Prev != nil && t.Prev.Type == dom.TextNode && t.Parent != nil {
				t.SetData(t.Prev.Data + t.Data)
				t.Prev.Remove()
			}
			if t.Data == "" {
				t.Remove()
			}
		}
		return js.Undefined
	})

	b.class("NodeList", "", nil)
	b.class("HTMLCollection", "", nil)
	b.class("HTMLOptionsCollection", "HTMLCollection", nil)
	for _, c := range []string{"NodeList", "HTMLCollection"} {
		p := b.protos[c]
		p.Accessor(rt, "length", func(_ *js.Runtime, this js.Value) js.Value {
			l, ok := js.DataOf[*list](this)
			if !ok {
				return js.Undefined
			}
			return js.Int(len(l.items()))
		}, nil)
		p.Method(rt, "item", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
			if l, ok := js.DataOf[*list](this); ok {
				if i := rt.ToInt(js.Arg(a, 0)); i >= 0 && i < len(l.items()) {
					return b.wrap(l.items()[i])
				}
			}
			return js.Null
		})
		p.Method(rt, "namedItem", 1, func(_ *js.Runtime, this js.Value, a []js.Value) js.Value {
			if l, ok := js.DataOf[*list](this); ok {
				return b.wrap(l.byName(rt.ToString(js.Arg(a, 0))))
			}
			return js.Null
		})
	}

	// Character data; offsets are in UTF-16 units.
	cd := b.class("CharacterData", "Node", nil)
	text := b.class("Text", "CharacterData", func(rt *js.Runtime, a []js.Value, _ *js.Object) js.Value {
		s := ""
		if len(a) > 0 {
			s = rt.ToString(a[0])
		}
		return b.wrap(b.Doc.NewText(s))
	})
	b.class("Comment", "CharacterData", func(rt *js.Runtime, a []js.Value, _ *js.Object) js.Value {
		s := ""
		if len(a) > 0 {
			s = rt.ToString(a[0])
		}
		return b.wrap(b.Doc.NewComment(s))
	})
	dt := b.class("DocumentType", "Node", nil)
	b.prop(dt, "name", str(func(n *dom.Node) string { return "html" }), nil)
	b.prop(cd, "data", str(func(n *dom.Node) string { return n.Data }), setData)
	b.prop(cd, "length", func(n *dom.Node) js.Value { return js.Int(js.Len(n.Data)) }, nil)
	splice := func(n *dom.Node, at, count int, with string) string {
		u := utf16.Encode([]rune(n.Data))
		if at < 0 || at > len(u) {
			b.fail("IndexSizeError", "The offset is out of range.")
		}
		end := min(len(u), at+max(0, count))
		cut := string(utf16.Decode(u[at:end]))
		if with != "\x00" {
			n.SetData(string(utf16.Decode(u[:at])) + with + string(utf16.Decode(u[end:])))
		}
		return cut
	}
	b.method(cd, "appendData", 1, func(n *dom.Node, a []js.Value) js.Value {
		n.SetData(n.Data + rt.ToString(js.Arg(a, 0)))
		return js.Undefined
	})
	b.method(cd, "substringData", 2, func(n *dom.Node, a []js.Value) js.Value {
		return js.Str(splice(n, rt.ToInt(js.Arg(a, 0)), rt.ToInt(js.Arg(a, 1)), "\x00"))
	})
	b.method(cd, "deleteData", 2, func(n *dom.Node, a []js.Value) js.Value {
		splice(n, rt.ToInt(js.Arg(a, 0)), rt.ToInt(js.Arg(a, 1)), "")
		return js.Undefined
	})
	b.method(cd, "insertData", 2, func(n *dom.Node, a []js.Value) js.Value {
		splice(n, rt.ToInt(js.Arg(a, 0)), 0, rt.ToString(js.Arg(a, 1)))
		return js.Undefined
	})
	b.method(cd, "replaceData", 3, func(n *dom.Node, a []js.Value) js.Value {
		splice(n, rt.ToInt(js.Arg(a, 0)), rt.ToInt(js.Arg(a, 1)), rt.ToString(js.Arg(a, 2)))
		return js.Undefined
	})
	b.method(text, "splitText", 1, func(n *dom.Node, a []js.Value) js.Value {
		t := n.Doc.NewText(splice(n, rt.ToInt(js.Arg(a, 0)), 1<<30, ""))
		if n.Parent != nil {
			n.Parent.InsertBefore(t, n.Next)
		}
		return b.wrap(t)
	})
	b.prop(text, "wholeText", str(func(n *dom.Node) string { return n.Data }), nil)

	el := b.class("Element", "Node", nil)
	frag := b.class("DocumentFragment", "Node", func(*js.Runtime, []js.Value, *js.Object) js.Value { return b.wrap(b.Doc.NewFragment()) })
	doc := b.class("Document", "Node", func(*js.Runtime, []js.Value, *js.Object) js.Value { return b.wrap(html.Parse("").Node) })
	b.class("HTMLDocument", "Document", nil)
	for _, p := range []*js.Object{el, frag, doc} {
		b.parentNode(p)
	}
	for _, p := range []*js.Object{el, cd, dt} {
		b.childNode(p)
	}
	b.element(el)
	b.document(doc)
	byID := func(n *dom.Node, a []js.Value) js.Value {
		id := rt.ToString(js.Arg(a, 0))
		if id == "" {
			return js.Null
		}
		return b.wrap(n.ByID(id))
	}
	b.method(doc, "getElementById", 1, byID)
	b.method(frag, "getElementById", 1, byID)
}

func tagName(n *dom.Node) string {
	if n.SVG {
		return n.Tag
	}
	return strings.ToUpper(n.Tag)
}

func (b *Bindings) parentNode(p *js.Object) {
	b.prop(p, "children", func(n *dom.Node) js.Value {
		return b.live(n, "HTMLCollection", "children", n.Children)
	}, nil)
	b.prop(p, "firstElementChild", func(n *dom.Node) js.Value { return b.wrap(n.FirstElement()) }, nil)
	b.prop(p, "lastElementChild", func(n *dom.Node) js.Value { return b.wrap(n.LastElement()) }, nil)
	b.prop(p, "childElementCount", func(n *dom.Node) js.Value { return js.Int(len(n.Children())) }, nil)
	b.method(p, "append", 0, func(n *dom.Node, a []js.Value) js.Value {
		b.insert(n, b.nodesFrom(n.Doc, a), nil)
		return js.Undefined
	})
	b.method(p, "prepend", 0, func(n *dom.Node, a []js.Value) js.Value {
		c := b.nodesFrom(n.Doc, a)
		b.insert(n, c, n.FirstChild)
		return js.Undefined
	})
	b.method(p, "replaceChildren", 0, func(n *dom.Node, a []js.Value) js.Value {
		c := b.nodesFrom(n.Doc, a)
		if c.Contains(n) {
			b.fail("HierarchyRequestError", "The new child element contains the parent.")
		}
		n.RemoveChildren()
		b.insert(n, c, nil)
		return js.Undefined
	})
	b.method(p, "querySelector", 1, func(n *dom.Node, a []js.Value) js.Value {
		if l := css.QueryAll(n, b.selector(b.RT.ToString(js.Arg(a, 0))), true); len(l) > 0 {
			return b.wrap(l[0])
		}
		return js.Null
	})
	b.method(p, "querySelectorAll", 1, func(n *dom.Node, a []js.Value) js.Value {
		return b.static(css.QueryAll(n, b.selector(b.RT.ToString(js.Arg(a, 0))), false))
	})
	b.method(p, "getElementsByTagName", 1, func(n *dom.Node, a []js.Value) js.Value {
		t := b.RT.ToString(js.Arg(a, 0))
		low := strings.ToLower(t)
		return b.live(n, "HTMLCollection", "tag:"+t, func() []*dom.Node {
			return descendants(n, func(c *dom.Node) bool { return t == "*" || c.Tag == low || c.Tag == t })
		})
	})
	b.method(p, "getElementsByClassName", 1, func(n *dom.Node, a []js.Value) js.Value {
		s := b.RT.ToString(js.Arg(a, 0))
		want := strings.Fields(s)
		return b.live(n, "HTMLCollection", "class:"+s, func() []*dom.Node {
			return descendants(n, func(c *dom.Node) bool {
				for _, w := range want {
					if !c.HasClass(w) {
						return false
					}
				}
				return len(want) > 0
			})
		})
	})
}

func (b *Bindings) childNode(p *js.Object) {
	place := func(name string, f func(n, c *dom.Node)) {
		b.method(p, name, 0, func(n *dom.Node, a []js.Value) js.Value {
			if n.Parent != nil {
				f(n, b.nodesFrom(n.Doc, a))
			}
			return js.Undefined
		})
	}
	place("before", func(n, c *dom.Node) {
		if n.Parent != nil {
			b.insert(n.Parent, c, n)
		}
	})
	place("after", func(n, c *dom.Node) {
		if n.Parent != nil {
			b.insert(n.Parent, c, n.Next)
		}
	})
	b.method(p, "replaceWith", 0, func(n *dom.Node, a []js.Value) js.Value {
		parent := n.Parent
		if parent == nil {
			return js.Undefined
		}
		mark := n.Doc.NewComment("")
		parent.InsertBefore(mark, n)
		c := b.nodesFrom(n.Doc, a)
		if c != n {
			n.Remove()
		}
		b.insert(parent, c, mark)
		mark.Remove()
		return js.Undefined
	})
	b.method(p, "remove", 0, func(n *dom.Node, _ []js.Value) js.Value { n.Remove(); return js.Undefined })
	b.prop(p, "nextElementSibling", func(n *dom.Node) js.Value { return b.wrap(n.NextElement()) }, nil)
	b.prop(p, "previousElementSibling", func(n *dom.Node) js.Value { return b.wrap(n.PrevElement()) }, nil)
}

func validName(s string) bool {
	return s != "" && !strings.ContainsAny(s, " \t\n\f\r/>=\"'<") && !(s[0] >= '0' && s[0] <= '9')
}

func (b *Bindings) element(p *js.Object) {
	rt := b.RT
	attr := func(n *dom.Node, v js.Value) string {
		s := rt.ToString(v)
		if !n.SVG {
			s = strings.ToLower(s)
		}
		return s
	}
	b.prop(p, "tagName", func(n *dom.Node) js.Value { return js.Str(tagName(n)) }, nil)
	b.prop(p, "localName", func(n *dom.Node) js.Value { return js.Str(n.Tag) }, nil)
	b.prop(p, "namespaceURI", func(n *dom.Node) js.Value {
		if n.SVG {
			return js.Str("http://www.w3.org/2000/svg")
		}
		return js.Str("http://www.w3.org/1999/xhtml")
	}, nil)
	b.reflect(p, "id", "className=class", "slot", "role")
	b.prop(p, "attributes", func(n *dom.Node) js.Value {
		var l []js.Value
		arr := rt.NewArray(nil)
		for _, a := range n.Attrs {
			o := rt.Object()
			o.Set(rt, "name", js.Str(a.Name))
			o.Set(rt, "value", js.Str(a.Value))
			l = append(l, o.Value())
			if _, num := index(a.Name); !num && a.Name != "length" {
				arr.Define(rt, a.Name, o.Value())
			}
		}
		for i, v := range l {
			arr.Set(rt, rt.ToString(js.Int(i)), v)
		}
		return arr.Value()
	}, nil)
	b.method(p, "getAttribute", 1, func(n *dom.Node, a []js.Value) js.Value {
		if v, ok := n.Attr(attr(n, js.Arg(a, 0))); ok {
			return js.Str(v)
		}
		return js.Null
	})
	b.method(p, "getAttributeNames", 0, func(n *dom.Node, _ []js.Value) js.Value {
		var l []string
		for _, a := range n.Attrs {
			l = append(l, a.Name)
		}
		return rt.StringArray(l).Value()
	})
	b.method(p, "hasAttribute", 1, func(n *dom.Node, a []js.Value) js.Value { return js.Bool(n.Has(attr(n, js.Arg(a, 0)))) })
	b.method(p, "hasAttributes", 0, func(n *dom.Node, _ []js.Value) js.Value { return js.Bool(len(n.Attrs) > 0) })
	b.method(p, "setAttribute", 2, func(n *dom.Node, a []js.Value) js.Value {
		k := attr(n, js.Arg(a, 0))
		if !validName(k) {
			b.fail("InvalidCharacterError", "'"+k+"' is not a valid attribute name.")
		}
		n.SetAttr(k, rt.ToString(js.Arg(a, 1)))
		return js.Undefined
	})
	b.method(p, "removeAttribute", 1, func(n *dom.Node, a []js.Value) js.Value {
		n.RemoveAttr(attr(n, js.Arg(a, 0)))
		return js.Undefined
	})
	b.method(p, "toggleAttribute", 1, func(n *dom.Node, a []js.Value) js.Value {
		k := attr(n, js.Arg(a, 0))
		on := !n.Has(k)
		if len(a) > 1 {
			on = a[1].Truthy()
		}
		if on != n.Has(k) {
			setBool(n, k, on)
		}
		return js.Bool(on)
	})
	b.method(p, "getAttributeNS", 2, func(n *dom.Node, a []js.Value) js.Value {
		if v, ok := n.Attr(rt.ToString(js.Arg(a, 1))); ok {
			return js.Str(v)
		}
		return js.Null
	})
	b.method(p, "setAttributeNS", 3, func(n *dom.Node, a []js.Value) js.Value {
		n.SetAttr(rt.ToString(js.Arg(a, 1)), rt.ToString(js.Arg(a, 2)))
		return js.Undefined
	})
	matches := func(n *dom.Node, a []js.Value) js.Value {
		return js.Bool(css.MatchAny(b.selector(rt.ToString(js.Arg(a, 0))), n))
	}
	b.method(p, "matches", 1, matches)
	b.method(p, "webkitMatchesSelector", 1, matches)
	b.method(p, "closest", 1, func(n *dom.Node, a []js.Value) js.Value {
		sel := b.selector(rt.ToString(js.Arg(a, 0)))
		for ; n != nil && n.Type == dom.ElementNode; n = n.Parent {
			if css.MatchAny(sel, n) {
				return b.wrap(n)
			}
		}
		return js.Null
	})
	toStr := func(v js.Value) string {
		if v == js.Null {
			return ""
		}
		return rt.ToString(v)
	}
	b.prop(p, "innerHTML", func(n *dom.Node) js.Value { return js.Str(n.InnerHTML()) }, func(n *dom.Node, v js.Value) { b.setInner(n, toStr(v)) })
	b.prop(p, "outerHTML", func(n *dom.Node) js.Value { return js.Str(n.OuterHTML()) }, func(n *dom.Node, v js.Value) {
		if n.Parent == nil || n.Parent.Type == dom.DocumentNode {
			return
		}
		f := b.fragment(n.Parent, toStr(v))
		n.Parent.InsertBefore(f, n)
		n.Remove()
	})
	adjacent := func(n *dom.Node, where string, c *dom.Node) {
		switch strings.ToLower(where) {
		case "beforebegin":
			if n.Parent != nil {
				b.insert(n.Parent, c, n)
			}
		case "afterbegin":
			b.insert(n, c, n.FirstChild)
		case "beforeend":
			b.insert(n, c, nil)
		case "afterend":
			if n.Parent != nil {
				b.insert(n.Parent, c, n.Next)
			}
		default:
			b.fail("SyntaxError", "'"+where+"' is not a valid position.")
		}
	}
	b.method(p, "insertAdjacentHTML", 2, func(n *dom.Node, a []js.Value) js.Value {
		where, ctx := strings.ToLower(rt.ToString(js.Arg(a, 0))), n
		if (where == "beforebegin" || where == "afterend") && n.Parent != nil {
			ctx = n.Parent
		}
		adjacent(n, where, b.fragment(ctx, rt.ToString(js.Arg(a, 1))))
		return js.Undefined
	})
	b.method(p, "insertAdjacentElement", 2, func(n *dom.Node, a []js.Value) js.Value {
		adjacent(n, rt.ToString(js.Arg(a, 0)), b.needNode(a, 1, "insertAdjacentElement"))
		return a[1]
	})
	b.method(p, "insertAdjacentText", 2, func(n *dom.Node, a []js.Value) js.Value {
		adjacent(n, rt.ToString(js.Arg(a, 0)), n.Doc.NewText(rt.ToString(js.Arg(a, 1))))
		return js.Undefined
	})
	b.geometry(p)
	b.method(p, "setPointerCapture", 1, func(n *dom.Node, _ []js.Value) js.Value { b.Captured = n; return js.Undefined })
	b.method(p, "releasePointerCapture", 1, func(n *dom.Node, _ []js.Value) js.Value {
		if b.Captured == n {
			b.Captured = nil
		}
		return js.Undefined
	})
	b.method(p, "hasPointerCapture", 1, func(n *dom.Node, _ []js.Value) js.Value { return js.Bool(b.Captured == n) })
}

func (b *Bindings) create(doc *dom.Document, tag string) *dom.Node {
	if !validName(tag) {
		b.fail("InvalidCharacterError", "'"+tag+"' is not a valid element name.")
	}
	return doc.NewElement(tag)
}

func (b *Bindings) document(p *js.Object) {
	rt := b.RT
	d := func(f func(d *dom.Document) js.Value) getter { return func(n *dom.Node) js.Value { return f(n.Doc) } }
	b.prop(p, "documentElement", d(func(d *dom.Document) js.Value { return b.wrap(d.DocumentElement()) }), nil)
	b.prop(p, "head", d(func(d *dom.Document) js.Value { return b.wrap(d.Head()) }), nil)
	b.prop(p, "body", d(func(d *dom.Document) js.Value { return b.wrap(d.Body()) }), nil)
	b.prop(p, "doctype", d(func(d *dom.Document) js.Value {
		for c := d.FirstChild; c != nil; c = c.Next {
			if c.Type == dom.DoctypeNode {
				return b.wrap(c)
			}
		}
		return js.Null
	}), nil)
	b.prop(p, "title", d(func(d *dom.Document) js.Value { return js.Str(d.Title()) }), func(n *dom.Node, v js.Value) {
		t := n.Find(func(c *dom.Node) bool { return c.Tag == "title" && !c.SVG })
		if t == nil {
			h := n.Doc.Head()
			if h == nil {
				return
			}
			t = n.Doc.NewElement("title")
			h.Append(t)
		}
		t.SetText(rt.ToString(v))
	})
	url := d(func(d *dom.Document) js.Value { return js.Str(d.URL) })
	b.prop(p, "URL", url, nil)
	b.prop(p, "documentURI", url, nil)
	fixed := map[string]js.Value{"characterSet": js.Str("UTF-8"), "charset": js.Str("UTF-8"), "contentType": js.Str("text/html"), "referrer": js.Str(""),
		"hidden": js.Bool(false), "visibilityState": js.Str("visible"), "fullscreenElement": js.Null, "designMode": js.Str("off")}
	for k, v := range fixed {
		b.prop(p, k, func(*dom.Node) js.Value { return v }, nil)
	}
	b.prop(p, "compatMode", d(func(d *dom.Document) js.Value {
		if d.Quirks {
			return js.Str("BackCompat")
		}
		return js.Str("CSS1Compat")
	}), nil)
	b.prop(p, "readyState", d(func(d *dom.Document) js.Value {
		if d != b.Doc {
			return js.Str("complete")
		}
		return js.Str(b.Host.Loading())
	}), nil)
	b.prop(p, "defaultView", d(func(d *dom.Document) js.Value {
		if d != b.Doc {
			return js.Null
		}
		return rt.Global.Value()
	}), nil)
	b.prop(p, "activeElement", d(func(d *dom.Document) js.Value {
		if n := b.Host.Active(); n != nil && d == b.Doc {
			return b.wrap(n)
		}
		return b.wrap(d.Body())
	}), nil)
	b.prop(p, "scrollingElement", d(func(d *dom.Document) js.Value { return b.wrap(d.DocumentElement()) }), nil)
	b.prop(p, "currentScript", func(*dom.Node) js.Value { return b.wrap(b.Host.Script()) }, nil)
	b.prop(p, "cookie", func(*dom.Node) js.Value { return js.Str(b.Host.Cookie()) }, func(_ *dom.Node, v js.Value) { b.Host.SetCookie(rt.ToString(v)) })
	for name, ok := range map[string]func(*dom.Node) bool{
		"forms": func(n *dom.Node) bool { return n.Tag == "form" }, "images": func(n *dom.Node) bool { return n.Tag == "img" },
		"links": func(n *dom.Node) bool { return n.Tag == "a" && n.Has("href") }, "scripts": func(n *dom.Node) bool { return n.Tag == "script" },
	} {
		b.prop(p, name, func(n *dom.Node) js.Value {
			return b.live(n, "HTMLCollection", name, func() []*dom.Node { return descendants(n, ok) })
		}, nil)
	}
	b.method(p, "createElement", 1, func(n *dom.Node, a []js.Value) js.Value {
		return b.wrap(b.create(n.Doc, strings.ToLower(rt.ToString(js.Arg(a, 0)))))
	})
	b.method(p, "createElementNS", 2, func(n *dom.Node, a []js.Value) js.Value {
		e := b.create(n.Doc, rt.ToString(js.Arg(a, 1)))
		e.SVG = js.Arg(a, 0).IsString() && strings.HasSuffix(rt.ToString(a[0]), "/svg")
		return b.wrap(e)
	})
	b.method(p, "createTextNode", 1, func(n *dom.Node, a []js.Value) js.Value { return b.wrap(n.Doc.NewText(rt.ToString(js.Arg(a, 0)))) })
	b.method(p, "createComment", 1, func(n *dom.Node, a []js.Value) js.Value { return b.wrap(n.Doc.NewComment(rt.ToString(js.Arg(a, 0)))) })
	b.method(p, "createDocumentFragment", 0, func(n *dom.Node, _ []js.Value) js.Value { return b.wrap(n.Doc.NewFragment()) })
	b.method(p, "createEvent", 1, func(_ *dom.Node, a []js.Value) js.Value {
		c := strings.TrimSuffix(rt.ToString(js.Arg(a, 0)), "s")
		for _, k := range append(slices.Clone(eventClasses), eventClass{name: "Event"}) {
			if strings.EqualFold(k.name, c) {
				e := b.NewEvent(k.name, "", nil)
				e.Trusted = false
				return e.obj.Value()
			}
		}
		b.fail("NotSupportedError", "The event class '"+c+"' is not supported.")
		return js.Null
	})
	take := func(n *dom.Node, c *dom.Node) js.Value {
		c.Remove()
		f := n.Doc.NewFragment()
		f.Append(c)
		c.Remove()
		return b.wrap(c)
	}
	b.method(p, "importNode", 2, func(n *dom.Node, a []js.Value) js.Value {
		return take(n, b.needNode(a, 0, "importNode").Clone(js.Arg(a, 1).Truthy()))
	})
	b.method(p, "adoptNode", 1, func(n *dom.Node, a []js.Value) js.Value { return take(n, b.needNode(a, 0, "adoptNode")) })
	b.method(p, "getElementsByName", 1, func(n *dom.Node, a []js.Value) js.Value {
		s := rt.ToString(js.Arg(a, 0))
		return b.static(descendants(n, func(c *dom.Node) bool { return c.Get("name") == s }))
	})
	write := func(nl string) func(n *dom.Node, a []js.Value) js.Value {
		return func(_ *dom.Node, a []js.Value) js.Value {
			var s strings.Builder
			for _, v := range a {
				s.WriteString(rt.ToString(v))
			}
			b.Host.Write(s.String() + nl)
			return js.Undefined
		}
	}
	b.method(p, "write", 1, write(""))
	b.method(p, "writeln", 1, write("\n"))
	b.method(p, "open", 0, func(n *dom.Node, _ []js.Value) js.Value { return b.wrap(n) })
	b.method(p, "close", 0, func(*dom.Node, []js.Value) js.Value { return js.Undefined })
	b.method(p, "hasFocus", 0, func(*dom.Node, []js.Value) js.Value { return js.Bool(true) })
	b.method(p, "execCommand", 1, func(*dom.Node, []js.Value) js.Value { return js.Bool(false) })
	b.method(p, "elementFromPoint", 2, func(_ *dom.Node, a []js.Value) js.Value {
		return b.wrap(b.Host.HitTest(rt.ToNumber(js.Arg(a, 0)), rt.ToNumber(js.Arg(a, 1))))
	})
	b.handlers(p, globalHandlers...)
	b.handlers(p, "readystatechange", "visibilitychange")
}
