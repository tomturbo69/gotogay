// Package dom implements the document tree shared by the parser, the style
// engine, layout and the scripting bindings.
package dom

import (
	"net/url"
	"strings"
)

type NodeType int

// Values match the DOM standard's nodeType constants.
const (
	ElementNode  NodeType = 1
	TextNode     NodeType = 3
	CommentNode  NodeType = 8
	DocumentNode NodeType = 9
	DoctypeNode  NodeType = 10
	FragmentNode NodeType = 11
)

type Attr struct{ Name, Value string }

// Node is any node in the tree. Tag is lower-case for HTML elements.
type Node struct {
	Type  NodeType
	Tag   string
	Data  string // text, comment or doctype content
	Attrs []Attr
	SVG   bool // element is inside an <svg> subtree

	Parent, FirstChild, LastChild, Prev, Next *Node

	Doc *Document

	// State that is not reflected in attributes.
	Hover, Active, Focus bool
	KeyFocus             bool     // focused with the keyboard, so show it
	Modal                bool     // <dialog> opened with showModal()
	Control              *Control // form control state, nil for other elements
	ScrollX, ScrollY     float64
	TemplateContent      *Node // <template> contents
	Started              bool  // <script> that has run or must not run

	// Slots owned by other packages, so that they need no side tables.
	Style   any // *css.Style, most recent computed style
	Wrapper any // *js.Object
	Aux     any // engine data (decoded image, script flags)

	classSrc string
	classes  []string
}

// Control holds the live state of a form control.
type Control struct {
	Value            string
	Dirty            bool // Value was set by the user or script, so ignore attribute changes
	Checked          bool
	CheckedDirty     bool
	SelStart, SelEnd int // rune offsets, SelEnd is the caret
	ScrollX          float64
	Selected         *Node // <select>: chosen <option>
	Chosen           bool  // <select>: Selected was set by the user or a script
}

// Document is the root of a tree and receives change notifications.
type Document struct {
	*Node
	URL    string
	Quirks bool
	Target *Node // element matching the URL fragment

	// OnMutate runs after any change to structure, attributes or text. attr is
	// the changed attribute name, or "" for structure and text changes. It is
	// also called for disconnected <img> elements, which load images too.
	OnMutate func(n *Node, attr string)
	// OnInsert runs once for each subtree root connected to the document.
	OnInsert func(n *Node)
	// OnRemove runs after a subtree root is disconnected from the document.
	// before is the sibling that followed it.
	OnRemove func(n, parent, before *Node)

	// Version counts changes to structure and attributes, including those of
	// disconnected nodes. It serves to validate cached queries.
	Version uint64
}

func NewDocument() *Document {
	d := &Document{}
	d.Node = &Node{Type: DocumentNode, Doc: d}
	return d
}

func (d *Document) NewElement(tag string) *Node {
	n := &Node{Type: ElementNode, Tag: tag, Doc: d}
	switch tag {
	case "input", "textarea", "select", "option":
		n.Control = &Control{}
	case "template":
		n.TemplateContent = &Node{Type: FragmentNode, Doc: d}
	}
	return n
}
func (d *Document) NewText(s string) *Node    { return &Node{Type: TextNode, Data: s, Doc: d} }
func (d *Document) NewComment(s string) *Node { return &Node{Type: CommentNode, Data: s, Doc: d} }
func (d *Document) NewFragment() *Node        { return &Node{Type: FragmentNode, Doc: d} }

func (d *Document) childElement(tag string) *Node {
	root := d.DocumentElement()
	if root == nil {
		return nil
	}
	for c := root.FirstChild; c != nil; c = c.Next {
		if c.Tag == tag {
			return c
		}
	}
	return nil
}
func (d *Document) DocumentElement() *Node { return d.Node.FirstElement() }
func (d *Document) Head() *Node            { return d.childElement("head") }
func (d *Document) Body() *Node            { return d.childElement("body") }

// Base returns the URL that relative references are resolved against.
func (d *Document) Base() string {
	if h := d.Head(); h != nil {
		for c := h.FirstChild; c != nil; c = c.Next {
			if c.Tag == "base" && c.Has("href") {
				if u, err := url.Parse(d.URL); err == nil {
					if r, err := u.Parse(strings.TrimSpace(c.Get("href"))); err == nil {
						return r.String()
					}
				}
			}
		}
	}
	return d.URL
}

func (d *Document) Title() string {
	if t := d.Find(func(n *Node) bool { return n.Tag == "title" && !n.SVG }); t != nil {
		return strings.Join(strings.Fields(t.Text()), " ")
	}
	return ""
}

func (n *Node) IsElement() bool { return n != nil && n.Type == ElementNode }

// ---- attributes

func (n *Node) Attr(name string) (string, bool) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			return n.Attrs[i].Value, true
		}
	}
	return "", false
}
func (n *Node) Get(name string) string { v, _ := n.Attr(name); return v }
func (n *Node) Has(name string) bool   { _, ok := n.Attr(name); return ok }

func (n *Node) SetAttr(name, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			if n.Attrs[i].Value == value {
				return
			}
			n.Attrs[i].Value = value
			n.mutated(name)
			return
		}
	}
	n.Attrs = append(n.Attrs, Attr{name, value})
	n.mutated(name)
}

func (n *Node) RemoveAttr(name string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			n.Attrs = append(n.Attrs[:i:i], n.Attrs[i+1:]...)
			n.mutated(name)
			return
		}
	}
}

func (n *Node) ID() string { return n.Get("id") }

// Classes returns the parsed class list; callers must not modify it.
func (n *Node) Classes() []string {
	if src := n.Get("class"); src != n.classSrc {
		n.classSrc, n.classes = src, strings.Fields(src)
	}
	return n.classes
}

func (n *Node) HasClass(c string) bool {
	for _, x := range n.Classes() {
		if x == c {
			return true
		}
	}
	return false
}

func (n *Node) SetData(s string) {
	if n.Data != s {
		n.Data = s
		if n.Parent != nil {
			n.Parent.syncOwner()
		}
		n.mutated("")
	}
}

func (n *Node) mutated(attr string) {
	if n.Doc != nil {
		n.Doc.Version++
	}
	if attr != "" && n.Control != nil {
		n.SyncControl()
	}
	if n.Doc != nil && n.Doc.OnMutate != nil && (n.Tag == "img" || n.Connected()) {
		n.Doc.OnMutate(n, attr)
	}
}

// ---- traversal

func (n *Node) Root() *Node {
	for n.Parent != nil {
		n = n.Parent
	}
	return n
}
func (n *Node) Connected() bool { return n.Root().Type == DocumentNode }

// Contains reports whether o is n or a descendant of n.
func (n *Node) Contains(o *Node) bool {
	for ; o != nil; o = o.Parent {
		if o == n {
			return true
		}
	}
	return false
}

func (n *Node) FirstElement() *Node {
	c := n.FirstChild
	for c != nil && c.Type != ElementNode {
		c = c.Next
	}
	return c
}
func (n *Node) LastElement() *Node {
	c := n.LastChild
	for c != nil && c.Type != ElementNode {
		c = c.Prev
	}
	return c
}
func (n *Node) NextElement() *Node {
	c := n.Next
	for c != nil && c.Type != ElementNode {
		c = c.Next
	}
	return c
}
func (n *Node) PrevElement() *Node {
	c := n.Prev
	for c != nil && c.Type != ElementNode {
		c = c.Prev
	}
	return c
}
func (n *Node) ParentElement() *Node {
	if n.Parent.IsElement() {
		return n.Parent
	}
	return nil
}

func (n *Node) Children() []*Node {
	var out []*Node
	for c := n.FirstChild; c != nil; c = c.Next {
		out = append(out, c)
	}
	return out
}

// Walk visits n and its descendants in tree order. Returning false from f
// skips the node's children.
func (n *Node) Walk(f func(*Node) bool) {
	if !f(n) {
		return
	}
	for c := n.FirstChild; c != nil; {
		next := c.Next
		c.Walk(f)
		c = next
	}
}

// Find returns the first descendant element for which f is true.
func (n *Node) Find(f func(*Node) bool) *Node {
	for c := n.FirstChild; c != nil; c = c.Next {
		if c.Type != ElementNode {
			continue
		}
		if f(c) {
			return c
		}
		if r := c.Find(f); r != nil {
			return r
		}
	}
	return nil
}

func (n *Node) FindAll(f func(*Node) bool) []*Node {
	var out []*Node
	n.Walk(func(c *Node) bool {
		if c != n && c.Type == ElementNode && f(c) {
			out = append(out, c)
		}
		return true
	})
	return out
}

func (n *Node) ByID(id string) *Node {
	return n.Find(func(c *Node) bool { return c.ID() == id })
}

// Closest returns the nearest inclusive ancestor element with one of the tags.
func (n *Node) Closest(tags ...string) *Node {
	for ; n != nil; n = n.Parent {
		for _, t := range tags {
			if n.Tag == t {
				return n
			}
		}
	}
	return nil
}

// Text returns the concatenated text of all descendants.
func (n *Node) Text() string {
	if n.Type == TextNode || n.Type == CommentNode {
		return n.Data
	}
	var b strings.Builder
	n.Walk(func(c *Node) bool {
		if c.Type == TextNode {
			b.WriteString(c.Data)
		}
		return true
	})
	return b.String()
}

func (n *Node) SetText(s string) {
	if n.Type == TextNode || n.Type == CommentNode {
		n.SetData(s)
		return
	}
	n.RemoveChildren()
	if s != "" {
		n.Append(n.Doc.NewText(s))
	}
}

// ---- mutation

// Append adds c as the last child of n.
func (n *Node) Append(c *Node) { n.InsertBefore(c, nil) }

// InsertBefore inserts c (or, for a fragment, its children) before ref; a nil
// ref appends. The caller must ensure that c does not contain n.
func (n *Node) InsertBefore(c, ref *Node) {
	if c == ref {
		ref = c.Next
	}
	if c.Type == FragmentNode {
		for k := c.FirstChild; k != nil; {
			next := k.Next
			n.InsertBefore(k, ref)
			k = next
		}
		return
	}
	c.Remove()
	c.Parent = n
	if ref == nil {
		c.Prev = n.LastChild
		if n.LastChild != nil {
			n.LastChild.Next = c
		} else {
			n.FirstChild = c
		}
		n.LastChild = c
	} else {
		c.Prev, c.Next = ref.Prev, ref
		if ref.Prev != nil {
			ref.Prev.Next = c
		} else {
			n.FirstChild = c
		}
		ref.Prev = c
	}
	if c.Doc != n.Doc {
		c.adopt(n.Doc)
	}
	if n.Doc != nil {
		n.Doc.Version++
	}
	n.syncOwner()
	if n.Doc != nil && (n.Doc.OnInsert != nil || n.Doc.OnMutate != nil) && n.Connected() {
		if n.Doc.OnMutate != nil {
			n.Doc.OnMutate(n, "")
		}
		if n.Doc.OnInsert != nil {
			n.Doc.OnInsert(c)
		}
	}
}

func (n *Node) adopt(d *Document) {
	n.Walk(func(c *Node) bool { c.Doc = d; return true })
}

// Remove detaches n from its parent.
func (n *Node) Remove() {
	p := n.Parent
	if p == nil {
		return
	}
	notify := n.Doc != nil && (n.Doc.OnRemove != nil || n.Doc.OnMutate != nil) && n.Connected()
	if n.Prev != nil {
		n.Prev.Next = n.Next
	} else {
		p.FirstChild = n.Next
	}
	if n.Next != nil {
		n.Next.Prev = n.Prev
	} else {
		p.LastChild = n.Prev
	}
	before := n.Next
	n.Parent, n.Prev, n.Next = nil, nil, nil
	p.syncOwner()
	if n.Doc != nil {
		n.Doc.Version++
	}
	if notify {
		if n.Doc.OnMutate != nil {
			n.Doc.OnMutate(p, "")
		}
		if n.Doc.OnRemove != nil {
			n.Doc.OnRemove(n, p, before)
		}
	}
}

func (n *Node) RemoveChildren() {
	for n.FirstChild != nil {
		n.FirstChild.Remove()
	}
}

func (n *Node) Clone(deep bool) *Node {
	c := &Node{Type: n.Type, Tag: n.Tag, Data: n.Data, SVG: n.SVG, Doc: n.Doc, Started: n.Started}
	c.Attrs = append([]Attr(nil), n.Attrs...)
	if n.Control != nil {
		k := *n.Control
		k.Selected = nil
		c.Control = &k
	}
	if n.TemplateContent != nil {
		c.TemplateContent = n.TemplateContent.Clone(deep)
	}
	if deep {
		for k := n.FirstChild; k != nil; k = k.Next {
			c.Append(k.Clone(true))
		}
	}
	return c
}

// ---- serialisation

var voidTags = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}

// IsVoid reports whether an HTML element never has content.
func IsVoid(tag string) bool { return voidTags[tag] }

var textEsc = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\u00a0", "&nbsp;")
var attrEsc = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "\u00a0", "&nbsp;")

func (n *Node) OuterHTML() string {
	var b strings.Builder
	n.write(&b)
	return b.String()
}

func (n *Node) InnerHTML() string {
	var b strings.Builder
	src := n
	if n.TemplateContent != nil {
		src = n.TemplateContent
	}
	for c := src.FirstChild; c != nil; c = c.Next {
		c.write(&b)
	}
	return b.String()
}

func (n *Node) write(b *strings.Builder) {
	switch n.Type {
	case TextNode:
		if n.Parent != nil && (n.Parent.Tag == "script" || n.Parent.Tag == "style") {
			b.WriteString(n.Data)
		} else {
			textEsc.WriteString(b, n.Data)
		}
	case CommentNode:
		b.WriteString("<!--" + n.Data + "-->")
	case DoctypeNode:
		b.WriteString("<!DOCTYPE " + n.Data + ">")
	case ElementNode:
		b.WriteString("<" + n.Tag)
		for _, a := range n.Attrs {
			b.WriteString(" " + a.Name + `="`)
			attrEsc.WriteString(b, a.Value)
			b.WriteByte('"')
		}
		b.WriteByte('>')
		if voidTags[n.Tag] {
			return
		}
		b.WriteString(n.InnerHTML())
		b.WriteString("</" + n.Tag + ">")
	default:
		b.WriteString(n.InnerHTML())
	}
}
