package js

import "strings"

type parser struct {
	lexer
	t       tok // current token
	prevEnd int

	fn     *function
	noIn   bool
	labels []string
	depth  int
}

type parserState struct {
	pos     int
	t       tok
	prevEnd int
}

func (p *parser) save() parserState     { return parserState{p.pos, p.t, p.prevEnd} }
func (p *parser) restore(s parserState) { p.pos, p.t, p.prevEnd = s.pos, s.t, s.prevEnd }

// parseProgram parses a script.
func parseProgram(file, src string) (fn *function, err error) {
	p := &parser{lexer: lexer{file: file, src: src}}
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*SyntaxError)
			if !ok {
				panic(r)
			}
			err = se
		}
	}()
	fn = &function{name: "", src: src}
	p.fn = fn
	p.advance()
	fn.strict = p.directives()
	for p.t.kind != tEOF {
		fn.body = append(fn.body, p.statement(true))
	}
	return fn, nil
}

// ---- token helpers

// regexAllowed decides from the current token whether a following '/' begins
// a regular expression.
func (p *parser) advance() {
	p.prevEnd = p.t.end
	re := true
	switch p.t.kind {
	case tIdent, tNumber, tString, tRegExp, tPrivate:
		re = false
	case tTemplate:
		re = !p.t.tail
	case tKeyword:
		re = p.t.text != "this" && p.t.text != "super" && p.t.text != "null" && p.t.text != "true" && p.t.text != "false"
	case tPunct:
		// ")" and "}" are resolved by primary(), which rescans.
		re = p.t.text != ")" && p.t.text != "]" && p.t.text != "}" && p.t.text != "++" && p.t.text != "--"
	}
	p.t = p.next(re)
}

func (p *parser) unexpected() {
	switch p.t.kind {
	case tEOF:
		p.fail(p.t.pos, "Unexpected end of input")
	case tString:
		p.fail(p.t.pos, "Unexpected string")
	case tNumber:
		p.fail(p.t.pos, "Unexpected number")
	case tIdent:
		p.fail(p.t.pos, "Unexpected identifier '%s'", p.t.text)
	}
	p.fail(p.t.pos, "Unexpected token '%s'", p.t.text)
}

func (p *parser) is(s string) bool {
	return (p.t.kind == tPunct || p.t.kind == tKeyword) && p.t.text == s
}
func (p *parser) isWord(s string) bool { return p.t.kind == tIdent && p.t.text == s && !p.t.escaped }
func (p *parser) eat(s string) bool {
	if p.is(s) {
		p.advance()
		return true
	}
	return false
}
func (p *parser) expect(s string) {
	if !p.eat(s) {
		p.unexpected()
	}
}

func (p *parser) semicolon() {
	if p.eat(";") || p.is("}") || p.t.kind == tEOF || p.t.nl {
		return
	}
	p.unexpected()
}

// lookahead returns the token after the current one.
func (p *parser) lookahead() tok {
	s := p.save()
	p.advance()
	t := p.t
	p.restore(s)
	return t
}

func (p *parser) enter() {
	if p.depth++; p.depth > 1500 {
		p.fail(p.t.pos, "Source is nested too deeply")
	}
}

func (p *parser) directives() bool {
	strict := p.fn.strict
	s := p.save()
	for p.t.kind == tString {
		raw := p.src[p.t.pos+1 : p.t.end-1]
		p.advance()
		if raw == "use strict" && (p.is(";") || p.is("}") || p.t.nl || p.t.kind == tEOF) {
			strict = true
		}
		if !p.eat(";") && !p.t.nl {
			break
		}
	}
	p.restore(s)
	return strict
}

// identName accepts an identifier usable as a binding or reference.
func (p *parser) identName() string {
	if p.t.kind != tIdent {
		p.unexpected()
	}
	n := p.t.text
	if keywords[n] || n == "await" && p.fn.async || n == "yield" && (p.fn.gen || p.fn.strict) ||
		p.fn.strict && (n == "let" || n == "static" || n == "interface" || n == "package" || n == "private" || n == "protected" || n == "public" || n == "implements") {
		p.unexpected()
	}
	p.advance()
	return n
}

// ---- statements

func (p *parser) statement(decl bool) stmt {
	p.enter()
	defer func() { p.depth-- }()
	pos := at(p.t.pos)
	labels := p.labels
	p.labels = nil
	switch p.t.kind {
	case tPunct:
		switch p.t.text {
		case "{":
			return p.block()
		case ";":
			p.advance()
			return &emptyStmt{pos}
		}
	case tKeyword:
		switch p.t.text {
		case "var", "const":
			if p.t.text == "const" && !decl {
				p.unexpected()
			}
			d := p.varDecl()
			p.semicolon()
			return d
		case "function":
			return &funcDecl{at: pos, fn: p.function(false)}
		case "class":
			c := p.class()
			if c.name == "" {
				p.unexpected()
			}
			return &classDecl{at: pos, cls: c}
		case "if":
			p.advance()
			p.expect("(")
			s := &ifStmt{at: pos, test: p.expression()}
			p.expect(")")
			s.a = p.statement(false)
			if p.eat("else") {
				s.b = p.statement(false)
			}
			return s
		case "for":
			return p.forStatement()
		case "while":
			p.advance()
			p.expect("(")
			s := &whileStmt{at: pos, test: p.expression()}
			p.expect(")")
			s.body = p.statement(false)
			return s
		case "do":
			p.advance()
			s := &whileStmt{at: pos, do: true, body: p.statement(false)}
			p.expect("while")
			p.expect("(")
			s.test = p.expression()
			p.expect(")")
			p.eat(";")
			return s
		case "break", "continue":
			s := &jumpStmt{at: pos, cont: p.t.text == "continue"}
			p.advance()
			if p.t.kind == tIdent && !p.t.nl {
				s.label = p.identName()
			}
			p.semicolon()
			return s
		case "return":
			p.advance()
			s := &returnStmt{at: pos}
			if !p.is(";") && !p.is("}") && p.t.kind != tEOF && !p.t.nl {
				s.x = p.expression()
			}
			p.semicolon()
			return s
		case "throw":
			p.advance()
			if p.t.nl {
				p.fail(p.t.pos, "Illegal newline after throw")
			}
			s := &throwStmt{at: pos, x: p.expression()}
			p.semicolon()
			return s
		case "try":
			p.advance()
			s := &tryStmt{at: pos, body: p.block()}
			if p.eat("catch") {
				if p.eat("(") {
					s.param = p.bindingTarget()
					p.expect(")")
				}
				s.catch = p.block()
			}
			if p.eat("finally") {
				s.finally = p.block()
			}
			if s.catch == nil && s.finally == nil {
				p.fail(p.t.pos, "Missing catch or finally after try")
			}
			return s
		case "switch":
			return p.switchStatement()
		case "debugger":
			p.advance()
			p.semicolon()
			return &emptyStmt{pos}
		case "import":
			if la := p.lookahead(); la.text != "(" {
				p.fail(p.t.pos, "Cannot use import statement: ES modules are not supported")
			}
		case "export":
			p.fail(p.t.pos, "Cannot use export: ES modules are not supported")
		case "with":
			p.fail(p.t.pos, "'with' statements are not supported")
		}
	case tIdent:
		if p.isWord("let") {
			la := p.lookahead()
			if la.kind == tIdent || la.kind == tPunct && (la.text == "[" || la.text == "{") {
				if !decl {
					p.unexpected()
				}
				d := p.varDecl()
				p.semicolon()
				return d
			}
		}
		if p.isWord("async") {
			if la := p.lookahead(); la.kind == tKeyword && la.text == "function" && !la.nl {
				return &funcDecl{at: pos, fn: p.function(false)}
			}
		}
		if la := p.lookahead(); la.kind == tPunct && la.text == ":" {
			name := p.identName()
			p.advance()
			p.labels = append(labels, name)
			all := p.labels
			body := p.statement(false)
			if l, ok := body.(*labeled); ok { // "a: b: for" shares one loop
				l.labels = append(l.labels, all...)
				return l
			}
			return &labeled{at: pos, labels: all, body: body}
		}
	}
	x := p.expression()
	p.semicolon()
	return &exprStmt{pos, x}
}

func (p *parser) block() *block {
	b := &block{at: at(p.t.pos)}
	p.expect("{")
	for !p.is("}") {
		if p.t.kind == tEOF {
			p.unexpected()
		}
		b.list = append(b.list, p.statement(true))
	}
	p.closeBrace()
	return b
}

// closeBrace consumes a "}" that ends a statement, after which a slash
// starts a regular expression.
func (p *parser) closeBrace() {
	if !p.is("}") {
		p.unexpected()
	}
	p.prevEnd = p.t.end
	p.pos = p.t.end
	p.t = p.next(true)
}

func (p *parser) varDecl() *varDecl {
	d := &varDecl{at: at(p.t.pos), kind: p.t.text}
	p.advance()
	for {
		v := declarator{to: p.bindingTarget()}
		if p.eat("=") {
			v.init = p.assignment()
			nameFunc(v.to, v.init)
		} else if _, simple := v.to.(*ident); !p.noIn && (!simple || d.kind == "const") {
			p.fail(p.t.pos, "Missing initializer in declaration")
		}
		d.decls = append(d.decls, v)
		if !p.eat(",") {
			return d
		}
	}
}

// nameFunc gives an anonymous function or class the name of its target.
func nameFunc(to node, v expr) {
	if id, ok := to.(*ident); ok {
		setName(v, id.name)
	}
}

func setName(v expr, name string) {
	switch f := v.(type) {
	case *funcExpr:
		if f.fn.name == "" {
			f.fn.name = name
		}
	case *classExpr:
		if f.name == "" && f.ctor.name == "" {
			f.ctor.name = name
		}
	}
}

func (p *parser) forStatement() stmt {
	pos := at(p.t.pos)
	p.advance()
	isAwait := false
	if p.fn.async && p.isWord("await") {
		p.advance()
		isAwait = true
	}
	p.expect("(")
	var init node
	var decl *varDecl
	p.noIn = true
	if p.is("var") || p.is("const") {
		decl = p.varDecl()
		init = decl
	} else if p.isWord("let") {
		if la := p.lookahead(); la.kind == tIdent && la.text != "of" && la.text != "in" || la.text == "[" || la.text == "{" {
			decl = p.varDecl()
			init = decl
		}
	}
	if init == nil && !p.is(";") {
		init = p.expression()
	}
	p.noIn = false
	if of := p.isWord("of"); (of || p.is("in")) && init != nil {
		p.advance()
		s := &forIn{at: pos, of: of, await: isAwait}
		if decl != nil {
			if len(decl.decls) != 1 {
				p.fail(int(pos), "Invalid left-hand side in for loop: must have a single binding")
			}
			s.decl, s.to = decl, decl.decls[0].to
		} else {
			s.to = p.toPattern(init)
		}
		if of {
			s.x = p.assignment()
		} else {
			s.x = p.expression()
		}
		p.expect(")")
		s.body = p.statement(false)
		return s
	}
	if decl != nil {
		for _, d := range decl.decls {
			if _, simple := d.to.(*ident); d.init == nil && (!simple || decl.kind == "const") {
				p.fail(p.t.pos, "Missing initializer in declaration")
			}
		}
	}
	s := &forStmt{at: pos, init: init}
	p.expect(";")
	if !p.is(";") {
		s.test = p.expression()
	}
	p.expect(";")
	if !p.is(")") {
		s.update = p.expression()
	}
	p.expect(")")
	s.body = p.statement(false)
	return s
}

func (p *parser) switchStatement() stmt {
	s := &switchStmt{at: at(p.t.pos)}
	p.advance()
	p.expect("(")
	s.x = p.expression()
	p.expect(")")
	p.expect("{")
	for !p.is("}") {
		var c switchCase
		if p.eat("case") {
			c.test = p.expression()
		} else {
			p.expect("default")
		}
		p.expect(":")
		for !p.is("case") && !p.is("default") && !p.is("}") {
			if p.t.kind == tEOF {
				p.unexpected()
			}
			c.body = append(c.body, p.statement(true))
		}
		s.cases = append(s.cases, c)
	}
	p.closeBrace()
	return s
}

// ---- binding patterns

func (p *parser) bindingTarget() pattern {
	p.enter()
	defer func() { p.depth-- }()
	pos := at(p.t.pos)
	switch {
	case p.eat("["):
		a := &arrayPat{at: pos}
		for !p.is("]") {
			if p.eat(",") {
				a.elems = append(a.elems, nil)
				continue
			}
			if p.eat("...") {
				a.rest = p.bindingTarget()
				break
			}
			a.elems = append(a.elems, p.bindingElement())
			if !p.is("]") {
				p.expect(",")
			}
		}
		p.expect("]")
		return a
	case p.eat("{"):
		o := &objectPat{at: pos}
		for !p.is("}") {
			if p.eat("...") {
				o.rest = p.bindingTarget()
				break
			}
			var pp patProp
			if p.t.kind == tIdent {
				if la := p.lookahead(); la.text != ":" || la.kind != tPunct {
					id := &ident{at: at(p.t.pos)}
					id.name = p.identName()
					pp.name, pp.to = id.name, id
					if p.eat("=") {
						def := p.withIn()
						nameFunc(id, def)
						pp.to = &defaultPat{id.at, id, def}
					}
					goto next
				}
			}
			pp.name, pp.key = p.propName()
			p.expect(":")
			pp.to = p.bindingElement()
		next:
			o.props = append(o.props, pp)
			if !p.is("}") {
				p.expect(",")
			}
		}
		p.expect("}")
		return o
	}
	id := &ident{at: pos}
	id.name = p.identName()
	return id
}

// withIn parses an assignment expression with "in" allowed.
func (p *parser) withIn() expr {
	old := p.noIn
	p.noIn = false
	x := p.assignment()
	p.noIn = old
	return x
}

func (p *parser) bindingElement() pattern {
	t := p.bindingTarget()
	if p.eat("=") {
		def := p.withIn()
		nameFunc(t, def)
		return &defaultPat{at(t.position()), t, def}
	}
	return t
}

// toPattern reinterprets an expression as an assignment target.
func (p *parser) toPattern(x node) pattern {
	bad := func() { p.fail(x.position(), "Invalid destructuring assignment target") }
	switch x := x.(type) {
	case *ident, *member, *arrayPat, *objectPat, *defaultPat:
		return x
	case *paren:
		switch in := x.x.(type) {
		case *ident, *member:
			return in
		case *paren:
			return p.toPattern(in)
		}
		bad()
	case *assign:
		if x.op == "=" {
			return &defaultPat{x.at, x.to, x.v}
		}
	case *arrayLit:
		a := &arrayPat{at: x.at}
		for i, e := range x.elems {
			if e == nil {
				a.elems = append(a.elems, nil)
			} else if s, ok := e.(*spread); ok {
				if i != len(x.elems)-1 {
					p.fail(e.position(), "Rest element must be last element")
				}
				a.rest = p.toPattern(s.x)
			} else {
				a.elems = append(a.elems, p.toPattern(e))
			}
		}
		return a
	case *objectLit:
		o := &objectPat{at: x.at}
		for i, d := range x.props {
			switch {
			case d.kind == pSpread:
				if i != len(x.props)-1 {
					p.fail(int(d.at), "Rest element must be last element")
				}
				o.rest = p.toPattern(d.value)
			case d.kind != pInit:
				bad()
			default:
				t := p.toPattern(d.value)
				if d.cover != nil {
					t = &defaultPat{d.at, t, d.cover}
				}
				o.props = append(o.props, patProp{d.name, d.key, t})
			}
		}
		p.coverUsed(x)
		return o
	}
	p.fail(x.position(), "Invalid left-hand side in assignment")
	return nil
}

// coverUsed clears "{a = 1}" markers so that they are not reported as errors.
func (p *parser) coverUsed(o *objectLit) {
	for _, d := range o.props {
		d.cover = nil
	}
}

func (p *parser) checkCover(x expr) {
	switch x := x.(type) {
	case *objectLit:
		for _, d := range x.props {
			if d.cover != nil {
				p.fail(int(d.at), "Invalid shorthand property initializer")
			}
			if d.kind == pInit && d.value != nil {
				p.checkCover(d.value)
			}
		}
	case *arrayLit:
		for _, e := range x.elems {
			if e != nil {
				p.checkCover(e)
			}
		}
	}
}

// ---- functions and classes

func (p *parser) function(expression bool) *function {
	fn := &function{at: at(p.t.pos), strict: p.fn.strict}
	if p.isWord("async") {
		fn.async = true
		p.advance()
	}
	p.expect("function")
	fn.gen = p.eat("*")
	if p.t.kind == tIdent {
		if expression {
			// A function expression's own name follows its own await/yield rules.
			outer := p.fn
			p.fn = fn
			fn.name = p.identName()
			p.fn = outer
			fn.selfName = true
		} else {
			fn.name = p.identName()
		}
	} else if !expression {
		p.unexpected()
	}
	p.functionRest(fn)
	return fn
}

func (p *parser) functionRest(fn *function) {
	outer, noIn, labels := p.fn, p.noIn, p.labels
	p.fn, p.noIn, p.labels = fn, false, nil
	p.expect("(")
	for !p.is(")") {
		if p.eat("...") {
			fn.rest = p.bindingTarget()
			break
		}
		fn.params = append(fn.params, p.bindingElement())
		if !p.is(")") {
			p.expect(",")
		}
	}
	p.expect(")")
	p.functionBody(fn)
	p.fn, p.noIn, p.labels = outer, noIn, labels
}

// functionBody parses "{ ... }" with p.fn already set to fn.
func (p *parser) functionBody(fn *function) {
	for _, q := range fn.params {
		if _, ok := q.(*defaultPat); ok {
			break
		}
		fn.nparams++
	}
	p.expect("{")
	fn.strict = p.directives()
	for !p.is("}") {
		if p.t.kind == tEOF {
			p.unexpected()
		}
		fn.body = append(fn.body, p.statement(true))
	}
	fn.src = p.src[fn.at:p.t.end]
	p.advance()
}

func (p *parser) arrow(pos at, params []pattern, rest pattern, async bool) expr {
	if p.t.nl {
		p.unexpected()
	}
	outer, noIn, labels := p.fn, p.noIn, p.labels
	fn := &function{at: pos, arrow: true, async: async, strict: outer.strict, params: params, rest: rest}
	p.fn, p.labels = fn, nil
	p.expect("=>")
	if p.is("{") {
		p.noIn = false
		p.functionBody(fn)
	} else {
		for _, q := range fn.params {
			if _, ok := q.(*defaultPat); ok {
				break
			}
			fn.nparams++
		}
		fn.expr = p.assignment()
		fn.src = p.src[pos:p.prevEnd]
	}
	p.fn, p.noIn, p.labels = outer, noIn, labels
	return &funcExpr{pos, fn}
}

func (p *parser) class() *classExpr {
	c := &classExpr{at: at(p.t.pos)}
	outer := p.fn
	// Class bodies are strict.
	env := *p.fn
	env.strict = true
	p.fn = &env
	defer func() { p.fn = outer }()
	p.advance()
	if p.t.kind == tIdent {
		c.name = p.identName()
	}
	if p.eat("extends") {
		c.super = p.unaryPostfix()
	}
	p.expect("{")
	for !p.is("}") {
		if p.eat(";") {
			continue
		}
		m := p.classMember()
		if m.kind == pMethod && !m.static && !m.private && m.key == nil && m.name == "constructor" {
			if c.ctor != nil {
				p.fail(int(m.at), "A class may only have one constructor")
			}
			c.ctor = m.fn
			continue
		}
		c.members = append(c.members, m)
	}
	if c.ctor == nil {
		c.ctor = &function{at: c.at, strict: true}
		if c.super != nil {
			// constructor(...args) { super(...args) }
			args := &ident{at: c.at, name: "args"}
			c.ctor.rest = args
			c.ctor.body = []stmt{&exprStmt{c.at, &call{at: c.at, fn: &superRef{at: c.at}, args: []expr{&spread{c.at, &ident{at: c.at, name: "args"}}}}}}
		}
	}
	c.ctor.name, c.ctor.class, c.ctor.derived, c.ctor.method = c.name, true, c.super != nil, false
	c.ctor.src = p.src[c.at:p.t.end]
	p.advance()
	return c
}

func (p *parser) classMember() *propDef {
	m := &propDef{at: at(p.t.pos)}
	notName := func(t tok) bool {
		return t.kind == tPunct && (t.text == "(" || t.text == "=" || t.text == ";" || t.text == "}" || t.text == ",")
	}
	if p.isWord("static") && !notName(p.lookahead()) {
		p.advance()
		m.static = true
		if p.is("{") {
			fn := &function{at: m.at, strict: true, method: true}
			outer := p.fn
			p.fn = fn
			p.functionBody(fn)
			p.fn = outer
			m.kind, m.fn = pStaticBlock, fn
			return m
		}
	}
	p.methodOrField(m, notName, true)
	return m
}

// methodOrField parses modifiers, a property name and either a method body or,
// in classes, a field initialiser.
func (p *parser) methodOrField(m *propDef, notName func(tok) bool, inClass bool) {
	fn := &function{at: at(p.t.pos), strict: p.fn.strict, method: true}
	m.kind = pMethod
	if p.isWord("async") {
		if la := p.lookahead(); !notName(la) && !la.nl && la.text != ":" {
			p.advance()
			fn.async = true
		}
	}
	if p.eat("*") {
		fn.gen = true
	}
	if (p.isWord("get") || p.isWord("set")) && !fn.async && !fn.gen {
		if la := p.lookahead(); !notName(la) && la.text != ":" {
			m.kind = pGet
			if p.t.text == "set" {
				m.kind = pSet
			}
			p.advance()
		}
	}
	if p.t.kind == tPrivate {
		m.private, m.name = true, p.t.text
		p.advance()
	} else {
		m.name, m.key = p.propName()
	}
	if p.is("(") {
		fn.name = m.name
		if m.kind == pGet {
			fn.name = "get " + m.name
		} else if m.kind == pSet {
			fn.name = "set " + m.name
		}
		p.functionRest(fn)
		m.fn = fn
		return
	}
	if !inClass || m.kind != pMethod || fn.async || fn.gen {
		p.unexpected()
	}
	m.kind = pField
	// The initialiser runs as a method so that "this" is the instance.
	fn.at = at(p.t.pos)
	outer := p.fn
	p.fn = fn
	if p.eat("=") {
		x := p.assignment()
		setName(x, m.name)
		fn.expr = x
		m.fn = fn
	}
	p.fn = outer
	p.semicolon()
}

// propName parses a property name, returning a computed key as key.
func (p *parser) propName() (name string, key expr) {
	t := p.t
	switch t.kind {
	case tIdent, tKeyword, tString:
		p.advance()
		return t.text, nil
	case tNumber:
		p.advance()
		return numberToString(t.num), nil
	case tPunct:
		if t.text == "[" {
			p.advance()
			key = p.withIn()
			p.expect("]")
			return "", key
		}
	}
	p.unexpected()
	return
}

// ---- expressions

func (p *parser) expression() expr {
	x := p.assignment()
	if !p.is(",") {
		return x
	}
	s := &seq{at: at(x.position()), list: []expr{x}}
	for p.eat(",") {
		s.list = append(s.list, p.assignment())
	}
	return s
}

var assignOps = map[string]bool{"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "**=": true, "<<=": true,
	">>=": true, ">>>=": true, "&=": true, "|=": true, "^=": true, "&&=": true, "||=": true, "??=": true}

func (p *parser) assignment() expr {
	p.enter()
	defer func() { p.depth-- }()
	pos := at(p.t.pos)
	if p.t.kind == tIdent && !p.t.escaped {
		switch {
		case p.t.text == "yield" && p.fn.gen:
			p.advance()
			y := &yield{at: pos}
			if p.t.nl || p.is(")") || p.is("]") || p.is("}") || p.is(",") || p.is(";") || p.is(":") || p.is("in") || p.t.kind == tEOF {
				return y
			}
			y.delegate = p.eat("*")
			y.x = p.assignment()
			return y
		case p.t.text == "async":
			la := p.lookahead()
			if la.kind == tIdent && !la.nl {
				s := p.save()
				p.advance()
				id := &ident{at: at(p.t.pos), name: p.t.text}
				p.advance()
				if p.is("=>") {
					return p.arrow(pos, []pattern{id}, nil, true)
				}
				p.restore(s)
			}
		}
	}
	x := p.conditional()
	if p.is("=>") && !p.t.nl {
		switch h := x.(type) {
		case *ident:
			return p.arrow(pos, []pattern{h}, nil, false)
		case *paren:
			var ps []pattern
			for _, a := range h.arrow {
				ps = append(ps, p.toPattern(a))
			}
			return p.arrow(pos, ps, h.rest, false)
		case *call: // async (a, b) => ...
			if id, ok := h.fn.(*ident); ok && id.name == "async" {
				var ps []pattern
				var rest pattern
				for _, a := range h.args {
					if s, ok := a.(*spread); ok {
						rest = p.toPattern(s.x)
					} else {
						ps = append(ps, p.toPattern(a))
					}
				}
				return p.arrow(pos, ps, rest, true)
			}
		}
		p.unexpected()
	}
	if h, ok := x.(*paren); ok {
		if h.comma || h.rest != nil {
			p.unexpected()
		}
	}
	if p.t.kind == tPunct && assignOps[p.t.text] {
		op := p.t.text
		var to pattern
		if op == "=" {
			to = p.toPattern(x)
		} else {
			if h, ok := x.(*paren); ok {
				x = h.x
			}
			switch x.(type) {
			case *ident, *member:
				to = x
			default:
				p.fail(int(pos), "Invalid left-hand side in assignment")
			}
		}
		p.advance()
		v := p.assignment()
		if len(op) == 1 || op == "&&=" || op == "||=" || op == "??=" {
			nameFunc(to, v)
		}
		return &assign{pos, op, to, v}
	}
	return x
}

func (p *parser) conditional() expr {
	pos := at(p.t.pos)
	x := p.binary(0)
	if !p.is("?") {
		return x
	}
	p.advance()
	c := &cond{at: pos, test: x, a: p.withIn()}
	p.expect(":")
	c.b = p.assignment()
	return c
}

var precedence = map[string]int{"??": 1, "||": 2, "&&": 3, "|": 4, "^": 5, "&": 6, "==": 7, "!=": 7, "===": 7, "!==": 7,
	"<": 8, ">": 8, "<=": 8, ">=": 8, "instanceof": 8, "in": 8, "<<": 9, ">>": 9, ">>>": 9, "+": 10, "-": 10, "*": 11, "/": 11, "%": 11, "**": 12}

func (p *parser) binary(minPrec int) expr {
	pos := at(p.t.pos)
	var x expr
	if p.t.kind == tPrivate {
		name := p.t.text
		p.advance()
		if !p.is("in") {
			p.unexpected()
		}
		p.advance()
		x = &privateIn{pos, name, p.binary(9)}
	} else {
		x = p.unary()
	}
	for p.t.kind == tPunct || p.t.kind == tKeyword {
		op := p.t.text
		prec := precedence[op]
		if prec == 0 || prec <= minPrec || op == "in" && p.noIn {
			break
		}
		p.advance()
		next := prec
		if op == "**" {
			if u, ok := x.(*unary); ok {
				p.fail(int(u.at), "Unary operator used immediately before exponentiation expression")
			}
			next-- // right associative
		}
		y := p.binary(next)
		if op == "&&" || op == "||" || op == "??" {
			x = &logical{pos, op, x, y}
		} else {
			x = &binary{pos, op, x, y}
		}
	}
	return x
}

func (p *parser) unary() expr {
	p.enter()
	defer func() { p.depth-- }()
	pos := at(p.t.pos)
	switch p.t.kind {
	case tPunct:
		switch op := p.t.text; op {
		case "!", "~", "+", "-":
			p.advance()
			x := p.unary()
			if n, ok := x.(*numLit); ok && op == "-" {
				return &numLit{pos, -n.v}
			}
			return &unary{pos, op, x}
		case "++", "--":
			p.advance()
			x := p.unary()
			return &update{pos, op, true, p.simpleTarget(x)}
		}
	case tKeyword:
		switch op := p.t.text; op {
		case "typeof", "void", "delete":
			p.advance()
			return &unary{pos, op, p.unary()}
		}
	case tIdent:
		if p.t.text == "await" && p.fn.async && !p.t.escaped {
			p.advance()
			return &await{pos, p.unary()}
		}
	}
	x := p.unaryPostfix()
	if (p.is("++") || p.is("--")) && !p.t.nl {
		op := p.t.text
		p.advance()
		return &update{pos, op, false, p.simpleTarget(x)}
	}
	return x
}

func (p *parser) simpleTarget(x expr) expr {
	pos := x.position()
	if h, ok := x.(*paren); ok {
		x = h.x // nil for "()"
	}
	switch x.(type) {
	case *ident, *member:
		return x
	}
	p.fail(pos, "Invalid left-hand side expression in postfix operation")
	return nil
}

// unaryPostfix parses a left-hand-side expression: member access and calls.
func (p *parser) unaryPostfix() expr {
	pos := at(p.t.pos)
	var x expr
	if p.is("new") {
		x = p.newExpression()
	} else {
		x = p.primary()
	}
	chain := false
	for {
		switch {
		case p.eat("."):
			x = p.memberName(x, pos)
		case p.is("?."):
			p.advance()
			chain = true
			switch {
			case p.is("("):
				x = &call{at: pos, fn: x, args: p.arguments(), optional: true}
			case p.eat("["):
				x = &member{at: pos, obj: x, key: p.indexExpr(), optional: true}
			default:
				m := p.memberName(x, pos).(*member)
				m.optional = true
				x = m
			}
		case p.eat("["):
			x = &member{at: pos, obj: x, key: p.indexExpr()}
		case p.is("("):
			if h, ok := x.(*paren); ok && h.comma {
				p.unexpected()
			}
			x = &call{at: at(p.t.pos), fn: x, args: p.arguments()}
		case p.t.kind == tTemplate:
			t := p.templateLiteral(true)
			t.tag = x
			x = t
		default:
			if chain {
				return &optChain{pos, x}
			}
			return x
		}
	}
}

func (p *parser) indexExpr() expr {
	old := p.noIn
	p.noIn = false
	x := p.expression()
	p.noIn = old
	p.expect("]")
	return x
}

func (p *parser) memberName(x expr, pos at) expr {
	m := &member{at: at(p.t.pos), obj: x, name: p.t.text}
	switch p.t.kind {
	case tIdent, tKeyword:
	case tPrivate:
		m.private = true
	default:
		p.unexpected()
	}
	// A slash after a property name is division even if it reads as a keyword.
	p.prevEnd = p.t.end
	p.t = p.next(false)
	return m
}

func (p *parser) newExpression() expr {
	pos := at(p.t.pos)
	p.advance()
	if p.eat(".") {
		if !p.isWord("target") {
			p.unexpected()
		}
		p.advance()
		return &newTarget{at: pos}
	}
	var fn expr
	if p.is("new") {
		fn = p.newExpression()
	} else {
		fn = p.primary()
	}
	for {
		switch {
		case p.eat("."):
			fn = p.memberName(fn, pos)
		case p.eat("["):
			fn = &member{at: pos, obj: fn, key: p.indexExpr()}
		case p.t.kind == tTemplate:
			t := p.templateLiteral(true)
			t.tag = fn
			fn = t
		default:
			n := &newExpr{at: pos, fn: fn}
			if p.is("(") {
				n.args = p.arguments()
			}
			return n
		}
	}
}

func (p *parser) arguments() []expr {
	p.expect("(")
	old := p.noIn
	p.noIn = false
	args := []expr{}
	for !p.is(")") {
		pos := at(p.t.pos)
		if p.eat("...") {
			args = append(args, &spread{pos, p.assignment()})
		} else {
			args = append(args, p.assignment())
		}
		if !p.is(")") {
			p.expect(",")
		}
	}
	p.noIn = old
	p.expect(")")
	return args
}

func (p *parser) templateLiteral(tagged bool) *templateLit {
	t := &templateLit{at: at(p.t.pos)}
	for {
		if p.t.badEsc && !tagged {
			p.fail(p.t.pos, "Invalid escape sequence in template")
		}
		t.cooked = append(t.cooked, p.t.text)
		t.bad = append(t.bad, p.t.badEsc)
		t.raw = append(t.raw, p.t.raw)
		if p.t.tail {
			p.advance()
			return t
		}
		p.advance()
		old := p.noIn
		p.noIn = false
		t.exprs = append(t.exprs, p.expression())
		p.noIn = old
		if !p.is("}") {
			p.unexpected()
		}
		// Rescan the text after "}" as template characters.
		p.pos = p.t.pos + 1
		nt := tok{pos: p.pos}
		p.template(&nt)
		p.t = nt
	}
}

func (p *parser) primary() expr {
	t := p.t
	pos := at(t.pos)
	switch t.kind {
	case tNumber:
		p.advance()
		return &numLit{pos, t.num}
	case tString:
		p.advance()
		return &strLit{pos, t.text}
	case tTemplate:
		return p.templateLiteral(false)
	case tRegExp:
		p.advance()
		if _, err := compileRegexp(t.text, t.raw); err != nil {
			p.fail(t.pos, "Invalid regular expression: /%s/: %s", t.text, err)
		}
		return &regexLit{pos, t.text, t.raw}
	case tIdent:
		if t.text == "async" && !t.escaped {
			if la := p.lookahead(); la.kind == tKeyword && la.text == "function" && !la.nl {
				return &funcExpr{pos, p.function(true)}
			}
		}
		return &ident{at: pos, name: p.identName()}
	case tKeyword:
		switch t.text {
		case "this":
			p.advance()
			return &thisExpr{at: pos}
		case "null":
			p.advance()
			return &constLit{pos, Null}
		case "true", "false":
			p.advance()
			return &constLit{pos, Bool(t.text == "true")}
		case "function":
			return &funcExpr{pos, p.function(true)}
		case "class":
			return p.class()
		case "super":
			p.advance()
			if !p.is("(") && !p.is(".") && !p.is("[") {
				p.fail(t.pos, "'super' keyword unexpected here")
			}
			return &superRef{at: pos}
		case "import":
			p.fail(t.pos, "import() is not supported")
		}
	case tPunct:
		switch t.text {
		case "(":
			return p.parenthesized()
		case "[":
			return p.arrayLiteral()
		case "{":
			return p.objectLiteral()
		case "/", "/=":
			p.pos = t.pos
			p.t = p.next(true)
			return p.primary()
		}
	}
	p.unexpected()
	return nil
}

func (p *parser) parenthesized() expr {
	h := &paren{at: at(p.t.pos)}
	p.advance()
	old := p.noIn
	p.noIn = false
	h.comma = p.is(")")
	for !p.is(")") {
		if p.eat("...") {
			h.rest = p.bindingTarget()
			break
		}
		h.arrow = append(h.arrow, p.assignment())
		if !p.eat(",") {
			break
		}
		h.comma = p.is(")")
	}
	p.noIn = old
	p.expect(")")
	switch len(h.arrow) {
	case 0:
	case 1:
		h.x = h.arrow[0]
	default:
		h.x = &seq{h.at, h.arrow}
	}
	return h
}

func (p *parser) arrayLiteral() expr {
	a := &arrayLit{at: at(p.t.pos)}
	p.advance()
	old := p.noIn
	p.noIn = false
	for !p.is("]") {
		pos := at(p.t.pos)
		switch {
		case p.eat(","):
			a.elems = append(a.elems, nil)
			continue
		case p.eat("..."):
			a.elems = append(a.elems, &spread{pos, p.assignment()})
		default:
			a.elems = append(a.elems, p.assignment())
		}
		if !p.is("]") {
			p.expect(",")
		}
	}
	p.noIn = old
	p.expect("]")
	return a
}

func (p *parser) objectLiteral() expr {
	o := &objectLit{at: at(p.t.pos)}
	p.advance()
	old := p.noIn
	p.noIn = false
	notName := func(t tok) bool {
		return t.kind == tPunct && strings.Contains("( , } = :", t.text)
	}
	for !p.is("}") {
		d := &propDef{at: at(p.t.pos)}
		if p.eat("...") {
			d.kind, d.value = pSpread, p.assignment()
		} else {
			la := p.lookahead()
			simple := p.t.kind != tPunct && (la.kind == tPunct && (la.text == ":" || la.text == "," || la.text == "}" || la.text == "="))
			switch {
			case simple && la.text == ":":
				d.name, _ = p.propName()
				p.advance()
				d.value = p.assignment()
				setName(d.value, d.name)
			case simple:
				d.short = true
				id := &ident{at: d.at, name: p.identName()}
				d.name, d.value = id.name, id
				if p.eat("=") {
					d.cover = p.assignment()
					nameFunc(id, d.cover)
				}
			case p.is("["):
				_, d.key = p.propName()
				if p.is("(") {
					fn := &function{at: d.at, strict: p.fn.strict, method: true}
					p.functionRest(fn)
					d.kind, d.fn = pMethod, fn
				} else {
					p.expect(":")
					d.value = p.assignment()
				}
			default:
				p.methodOrField(d, notName, false)
			}
		}
		o.props = append(o.props, d)
		if !p.is("}") {
			p.expect(",")
		}
	}
	p.noIn = old
	p.expect("}")
	return o
}
