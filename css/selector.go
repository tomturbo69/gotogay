package css

import (
	"errors"
	"strconv"
	"strings"

	"gotogay/dom"
)

// Selector is one complex selector, stored right to left: Parts[0] is the
// subject and Parts[i].Comb relates Parts[i] to Parts[i-1].
type Selector struct {
	Parts  []compound
	Pseudo string // pseudo-element without colons
	Spec   Specificity
}

type Specificity [3]int

func (a Specificity) less(b Specificity) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

type compound struct {
	comb    byte // ' ', '>', '+', '~'
	tag     string
	id      string
	classes []string
	attrs   []attrSel
	pseudos []pseudoSel
}

type attrSel struct {
	name, val string
	op        byte // 0 presence, '=', '~', '|', '^', '$', '*'
	ci        bool
}

type pseudoSel struct {
	name string
	a, b int // An+B
	list []Selector
	arg  string
}

var errSelector = errors.New("invalid selector")

// ParseSelectors parses a selector list.
func ParseSelectors(s string) ([]Selector, error) {
	return parseSelectorList(Tokenize(s), nil, false)
}

// parseSelectorList parses ts. For nested rules parent is the enclosing
// selector list, referred to by "&"; relative makes a missing "&" implicit.
func parseSelectorList(ts []Token, parent []Selector, relative bool) ([]Selector, error) {
	var out []Selector
	for _, part := range split(ts, Comma) {
		s, err := parseSelector(part, parent, relative)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func parentSel(parent []Selector) pseudoSel { return pseudoSel{name: "is", list: parent} }

func parseSelector(ts []Token, parent []Selector, relative bool) (Selector, error) {
	var sel Selector
	if len(ts) == 0 {
		return sel, errSelector
	}
	var parts []compound // left to right; comb is the one preceding the part
	if relative && parent != nil {
		amp := false
		for _, t := range ts {
			amp = amp || t.delim("&")
		}
		if !amp {
			parts = append(parts, compound{pseudos: []pseudoSel{parentSel(parent)}})
		}
	}
	comb := byte(' ')
	i := 0
	for i < len(ts) {
		// Combinator.
		for i < len(ts) && ts[i].Kind == Space {
			i++
		}
		if i < len(ts) && (ts[i].delim(">") || ts[i].delim("+") || ts[i].delim("~")) {
			if len(parts) == 0 && !relative {
				return sel, errSelector
			}
			comb = ts[i].Text[0]
			i++
			for i < len(ts) && ts[i].Kind == Space {
				i++
			}
		}
		if i >= len(ts) {
			return sel, errSelector
		}
		c := compound{comb: comb}
		comb = ' '
		start := i
	loop:
		for i < len(ts) {
			t := ts[i]
			switch {
			case t.Kind == Space, t.delim(">"), t.delim("+"), t.delim("~"):
				break loop
			case t.delim("&"):
				if parent != nil {
					c.pseudos = append(c.pseudos, parentSel(parent))
				} else {
					c.pseudos = append(c.pseudos, pseudoSel{name: "root"})
				}
			case t.delim("*") && i == start:
			case t.Kind == Ident && i == start:
				c.tag = strings.ToLower(t.Text)
			case t.Kind == Hash:
				if c.id != "" && c.id != t.Text {
					c.pseudos = append(c.pseudos, pseudoSel{name: "never"})
				}
				c.id = t.Text
			case t.delim(".") && i+1 < len(ts) && ts[i+1].Kind == Ident:
				i++
				c.classes = append(c.classes, ts[i].Text)
			case t.Kind == Brack:
				a, err := parseAttr(words(t.Args))
				if err != nil {
					return sel, err
				}
				c.attrs = append(c.attrs, a)
			case t.Kind == Colon && i+1 < len(ts):
				i++
				t = ts[i]
				double := t.Kind == Colon
				if double {
					i++
					if i >= len(ts) {
						return sel, errSelector
					}
					t = ts[i]
				}
				name := strings.ToLower(t.Text)
				if t.Kind != Ident && t.Kind != Func {
					return sel, errSelector
				}
				if double || name == "before" || name == "after" || name == "first-line" || name == "first-letter" {
					sel.Pseudo = name
					break
				}
				ps, err := parsePseudo(name, t, parent)
				if err != nil {
					return sel, err
				}
				c.pseudos = append(c.pseudos, ps)
			default:
				return sel, errSelector
			}
			i++
		}
		parts = append(parts, c)
	}
	for k := len(parts) - 1; k >= 0; k-- {
		sel.Parts = append(sel.Parts, parts[k])
	}
	// Shift combinators so that each names the relation to the part on its right.
	for k := len(sel.Parts) - 1; k > 0; k-- {
		sel.Parts[k].comb = sel.Parts[k-1].comb
	}
	sel.Parts[0].comb = 0
	for k := range sel.Parts {
		sel.Spec = sel.Spec.add(sel.Parts[k].specificity())
	}
	if sel.Pseudo != "" {
		sel.Spec[2]++
	}
	return sel, nil
}

func (a Specificity) add(b Specificity) Specificity {
	return Specificity{a[0] + b[0], a[1] + b[1], a[2] + b[2]}
}

func (c *compound) specificity() Specificity {
	var s Specificity
	if c.id != "" {
		s[0]++
	}
	s[1] += len(c.classes) + len(c.attrs)
	if c.tag != "" {
		s[2]++
	}
	for _, p := range c.pseudos {
		switch p.name {
		case "where":
		case "is", "not", "has":
			s = s.add(maxSpec(p.list))
		default:
			s[1]++
			s = s.add(maxSpec(p.list))
		}
	}
	return s
}

func maxSpec(l []Selector) (m Specificity) {
	for i := range l {
		if m.less(l[i].Spec) {
			m = l[i].Spec
		}
	}
	return
}

func parseAttr(ts []Token) (attrSel, error) {
	var a attrSel
	if len(ts) == 0 || ts[0].Kind != Ident {
		return a, errSelector
	}
	a.name = strings.ToLower(ts[0].Text)
	ts = ts[1:]
	if len(ts) == 0 {
		return a, nil
	}
	if ts[0].Kind != Delim {
		return a, errSelector
	}
	a.op = ts[0].Text[0]
	if a.op != '=' {
		ts = ts[1:]
		if len(ts) == 0 || !ts[0].delim("=") || strings.IndexByte("~|^$*", a.op) < 0 {
			return a, errSelector
		}
	}
	if len(ts) < 2 || ts[1].Kind != Ident && ts[1].Kind != String {
		return a, errSelector
	}
	a.val = ts[1].Text
	a.ci = len(ts) > 2 && ts[2].is("i")
	return a, nil
}

var simplePseudos = newSet(`hover active focus focus-visible focus-within link any-link visited target
	first-child last-child only-child first-of-type last-of-type only-of-type empty root scope checked
	disabled enabled required optional read-only read-write placeholder-shown indeterminate default valid
	invalid defined never fullscreen in-range out-of-range autofill playing paused host modal popover-open
	open user-invalid user-valid`)

func newSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

func parsePseudo(name string, t Token, parent []Selector) (pseudoSel, error) {
	p := pseudoSel{name: name}
	if t.Kind == Ident {
		if !simplePseudos[name] {
			return p, errSelector
		}
		return p, nil
	}
	switch name {
	case "is", "where", "matches", "-webkit-any":
		if name != "where" {
			p.name = "is"
		}
		// Forgiving: invalid members are dropped.
		for _, part := range split(t.Args, Comma) {
			if s, err := parseSelector(part, parent, false); err == nil {
				p.list = append(p.list, s)
			}
		}
		return p, nil
	case "not", "has":
		var err error
		if name == "has" {
			for _, part := range split(t.Args, Comma) {
				// A leading marker stands for the element being tested.
				s, e := parseSelector(append([]Token{{Kind: Colon}, {Kind: Ident, Text: "scope"}, {Kind: Space}}, part...), parent, false)
				if e != nil {
					return p, e
				}
				s.Spec[1]-- // do not count the marker
				p.list = append(p.list, s)
			}
			return p, nil
		}
		p.list, err = parseSelectorList(t.Args, parent, false)
		return p, err
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		args := t.Args
		for i := range args {
			if args[i].is("of") {
				var err error
				if p.list, err = parseSelectorList(args[i+1:], parent, false); err != nil {
					return p, err
				}
				args = args[:i]
				break
			}
		}
		var ok bool
		p.a, p.b, ok = parseAnB(Serialize(args))
		if !ok {
			return p, errSelector
		}
		return p, nil
	case "lang", "dir":
		p.arg = strings.ToLower(strings.Trim(Serialize(t.Args), `"`))
		return p, nil
	}
	return p, errSelector
}

func parseAnB(s string) (a, b int, ok bool) {
	s = strings.ToLower(strings.ReplaceAll(s, " ", ""))
	switch s {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	}
	n := strings.IndexByte(s, 'n')
	if n < 0 {
		b, err := strconv.Atoi(s)
		return 0, b, err == nil
	}
	switch s[:n] {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		v, err := strconv.Atoi(s[:n])
		if err != nil {
			return 0, 0, false
		}
		a = v
	}
	if rest := s[n+1:]; rest != "" {
		v, err := strconv.Atoi(rest)
		if err != nil {
			return 0, 0, false
		}
		b = v
	}
	return a, b, true
}

// ---- matching

// MatchAny reports whether n matches any selector in the list.
func MatchAny(l []Selector, n *dom.Node) bool { return matchAny(l, n, nil) }

func matchAny(l []Selector, n, scope *dom.Node) bool {
	for i := range l {
		if l[i].Pseudo == "" && l[i].match(n, scope) {
			return true
		}
	}
	return false
}

// QueryAll returns descendants of root that match, in tree order. If first is
// set it stops after one match.
func QueryAll(root *dom.Node, l []Selector, first bool) []*dom.Node {
	var out []*dom.Node
	var walk func(p *dom.Node) bool
	walk = func(p *dom.Node) bool {
		for c := p.FirstElement(); c != nil; c = c.NextElement() {
			if matchAny(l, c, root) {
				out = append(out, c)
				if first {
					return true
				}
			}
			if walk(c) {
				return true
			}
		}
		return false
	}
	walk(root)
	return out
}

func (s *Selector) match(n, scope *dom.Node) bool {
	return s.Parts[0].match(n, scope) && s.matchFrom(1, n, scope)
}

func (s *Selector) matchFrom(i int, n, scope *dom.Node) bool {
	if i == len(s.Parts) {
		return true
	}
	c := &s.Parts[i]
	switch c.comb {
	case '>':
		p := n.ParentElement()
		return p != nil && c.match(p, scope) && s.matchFrom(i+1, p, scope)
	case '+':
		p := n.PrevElement()
		return p != nil && c.match(p, scope) && s.matchFrom(i+1, p, scope)
	case '~':
		for p := n.PrevElement(); p != nil; p = p.PrevElement() {
			if c.match(p, scope) && s.matchFrom(i+1, p, scope) {
				return true
			}
		}
	default:
		for p := n.ParentElement(); p != nil; p = p.ParentElement() {
			if c.match(p, scope) && s.matchFrom(i+1, p, scope) {
				return true
			}
		}
	}
	return false
}

func (c *compound) match(n, scope *dom.Node) bool {
	if c.tag != "" && c.tag != n.Tag {
		return false
	}
	if c.id != "" && n.ID() != c.id {
		return false
	}
	for _, k := range c.classes {
		if !n.HasClass(k) {
			return false
		}
	}
	for i := range c.attrs {
		if !c.attrs[i].match(n) {
			return false
		}
	}
	for i := range c.pseudos {
		if !c.pseudos[i].match(n, scope) {
			return false
		}
	}
	return true
}

func (a *attrSel) match(n *dom.Node) bool {
	v, ok := n.Attr(a.name)
	if !ok || a.op == 0 {
		return ok
	}
	w := a.val
	if a.ci || a.name == "type" {
		v, w = strings.ToLower(v), strings.ToLower(w)
	}
	switch a.op {
	case '=':
		return v == w
	case '~':
		for _, f := range strings.Fields(v) {
			if f == w {
				return true
			}
		}
		return false
	case '|':
		return v == w || strings.HasPrefix(v, w+"-")
	case '^':
		return w != "" && strings.HasPrefix(v, w)
	case '$':
		return w != "" && strings.HasSuffix(v, w)
	case '*':
		return w != "" && strings.Contains(v, w)
	}
	return false
}

func isLink(n *dom.Node) bool { return (n.Tag == "a" || n.Tag == "area") && n.Has("href") }

// Disabled reports whether a form control is disabled, directly or by an
// enclosing fieldset.
func Disabled(n *dom.Node) bool {
	switch n.Tag {
	case "input", "button", "select", "textarea", "fieldset":
	case "option", "optgroup":
		return n.Has("disabled") || n.Parent != nil && n.Parent.Tag == "optgroup" && n.Parent.Has("disabled")
	default:
		return false
	}
	if n.Has("disabled") {
		return true
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Tag == "fieldset" && p.Has("disabled") {
			return true
		}
	}
	return false
}

func isControl(n *dom.Node) bool {
	switch n.Tag {
	case "input", "button", "select", "textarea", "fieldset", "option", "optgroup":
		return true
	}
	return false
}

func editable(n *dom.Node) bool {
	return (n.Tag == "textarea" || n.Tag == "input") && !n.Has("readonly") && !Disabled(n)
}

// Valid performs the constraint checks that the engine supports.
func Valid(n *dom.Node) bool {
	if n.Control == nil || Disabled(n) {
		return true
	}
	v := n.Control.Value
	if n.Has("required") {
		switch t := n.Get("type"); {
		case t == "checkbox" || t == "radio":
			if !n.Control.Checked {
				return false
			}
		case n.Tag == "select":
			if n.Control.Selected == nil || n.Control.Selected.Has("value") && n.Control.Selected.Get("value") == "" {
				return false
			}
		case v == "":
			return false
		}
	}
	if v == "" {
		return true
	}
	if m, err := strconv.Atoi(n.Get("minlength")); err == nil && len([]rune(v)) < m {
		return false
	}
	switch n.Get("type") {
	case "email":
		at := strings.IndexByte(v, '@')
		return at > 0 && at < len(v)-1 && !strings.ContainsAny(v, " \t")
	case "url":
		return strings.Contains(v, ":")
	case "number", "range":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return false
		}
		if m, err := strconv.ParseFloat(n.Get("min"), 64); err == nil && f < m {
			return false
		}
		if m, err := strconv.ParseFloat(n.Get("max"), 64); err == nil && f > m {
			return false
		}
	}
	return true
}

func (p *pseudoSel) match(n, scope *dom.Node) bool {
	switch p.name {
	case "is", "where":
		return matchAny(p.list, n, scope)
	case "not":
		return !matchAny(p.list, n, scope)
	case "has":
		return p.has(n)
	case "scope":
		if scope != nil && scope.Type == dom.ElementNode {
			return n == scope
		}
		return n.Parent != nil && n.Parent.Type == dom.DocumentNode
	case "root":
		return n.Parent != nil && n.Parent.Type == dom.DocumentNode
	case "modal":
		return n.Modal
	case "hover":
		return n.Hover
	case "active":
		return n.Active
	case "focus-visible":
		return n.Focus && (n.KeyFocus || n.TextControl())
	case "focus":
		return n.Focus
	case "focus-within":
		return n.Focus || n.Find(func(c *dom.Node) bool { return c.Focus }) != nil
	case "link", "any-link":
		return isLink(n)
	case "target":
		return n.Doc != nil && n.Doc.Target == n
	case "first-child":
		return n.PrevElement() == nil
	case "last-child":
		return n.NextElement() == nil
	case "only-child":
		return n.PrevElement() == nil && n.NextElement() == nil
	case "first-of-type":
		return typeIndex(n, false) == 1
	case "last-of-type":
		return typeIndex(n, true) == 1
	case "only-of-type":
		return typeIndex(n, false) == 1 && typeIndex(n, true) == 1
	case "nth-child", "nth-last-child":
		if p.list != nil && !matchAny(p.list, n, scope) {
			return false
		}
		i := 1
		step := (*dom.Node).PrevElement
		if p.name == "nth-last-child" {
			step = (*dom.Node).NextElement
		}
		for s := step(n); s != nil; s = step(s) {
			if p.list == nil || matchAny(p.list, s, scope) {
				i++
			}
		}
		return nth(p.a, p.b, i)
	case "nth-of-type":
		return nth(p.a, p.b, typeIndex(n, false))
	case "nth-last-of-type":
		return nth(p.a, p.b, typeIndex(n, true))
	case "empty":
		for c := n.FirstChild; c != nil; c = c.Next {
			if c.Type == dom.ElementNode || c.Type == dom.TextNode && c.Data != "" {
				return false
			}
		}
		return true
	case "checked":
		if n.Tag == "option" {
			sel := n.Closest("select")
			return sel != nil && sel.Control.Selected == n
		}
		return n.Control != nil && n.Control.Checked
	case "disabled":
		return isControl(n) && Disabled(n)
	case "enabled":
		return isControl(n) && !Disabled(n)
	case "required":
		return n.Control != nil && n.Has("required")
	case "optional":
		return n.Control != nil && !n.Has("required")
	case "read-write":
		return editable(n)
	case "read-only":
		return !editable(n)
	case "placeholder-shown":
		return n.Control != nil && n.Has("placeholder") && n.Control.Value == ""
	case "valid":
		return n.Control != nil && Valid(n)
	case "invalid":
		return n.Control != nil && !Valid(n)
	case "defined":
		return true
	case "open":
		return n.Has("open")
	case "lang":
		for a := n; a != nil; a = a.Parent {
			if l, ok := a.Attr("lang"); ok {
				l = strings.ToLower(l)
				return l == p.arg || strings.HasPrefix(l, p.arg+"-")
			}
		}
	case "dir":
		for a := n; a != nil; a = a.Parent {
			if d, ok := a.Attr("dir"); ok {
				return strings.ToLower(d) == p.arg
			}
		}
		return p.arg == "ltr"
	}
	return false
}

func (p *pseudoSel) has(n *dom.Node) bool {
	for i := range p.list {
		s := &p.list[i]
		root := n
		// Sibling combinators next to the scope look outside the subtree.
		if c := s.Parts[len(s.Parts)-1].comb; (c == '+' || c == '~') && n.Parent != nil {
			root = n.Parent
		}
		if root.Find(func(c *dom.Node) bool { return s.match(c, n) }) != nil {
			return true
		}
	}
	return false
}

func nth(a, b, i int) bool {
	if a == 0 {
		return i == b
	}
	return (i-b)%a == 0 && (i-b)/a >= 0
}

func typeIndex(n *dom.Node, last bool) int {
	step := (*dom.Node).PrevElement
	if last {
		step = (*dom.Node).NextElement
	}
	i := 1
	for s := step(n); s != nil; s = step(s) {
		if s.Tag == n.Tag {
			i++
		}
	}
	return i
}
