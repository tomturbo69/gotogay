package js

// The resolver runs between parsing and compilation. It declares every
// binding, connects identifiers to bindings, and decides which variables are
// captured by closures. Captured variables live in heap scopes; all others
// get a register in the function's frame.

type bindKind uint8

const (
	bVar bindKind = iota
	bLet
	bConst
	bClass
	bFunc
	bSelf // a function expression's own name: assignment is ignored
)

type binding struct {
	name     string
	kind     bindKind
	scope    *cscope
	pos      int // end of the declaration; later references need no check
	captured bool
	checked  bool // some reference may run before initialisation
	idx      int
}

type cscope struct {
	parent *cscope
	fs     *funcState
	vars   map[string]*binding
	order  []*binding
	heapN  int  // number of captured variables; a runtime scope exists if > 0
	always bool // initialisation order is not textual (switch)
}

type funcState struct {
	parent *funcState
	fn     *function
	top    *cscope
	nregs  int
	class  *classEnv
}

type classEnv struct {
	parent *classEnv
	names  map[string]*Symbol
}

// ref is a resolved use of a variable. b is nil for globals.
type ref struct {
	name  string
	b     *binding
	scope *cscope // scope of use
	check bool
	pos   int
	slot  int // cached position in the global object
	cell  *globalCell
}

type resolver struct {
	p      *parser // for error positions
	fs     *funcState
	scope  *cscope
	class  *classEnv
	scopes []*cscope
	// initDecl is set while resolving a name that its declaration initialises.
	initDecl bool
	// Program-level declarations.
	globalVars []string
	globalLex  []*binding
}

func resolveProgram(file, src string, fn *function) (r *resolver, err error) {
	r = &resolver{p: &parser{lexer: lexer{file: file, src: src}}}
	defer func() {
		if e := recover(); e != nil {
			se, ok := e.(*SyntaxError)
			if !ok {
				panic(e)
			}
			err = se
		}
	}()
	r.fs = &funcState{fn: fn}
	fn.fs = r.fs
	r.push()
	r.fs.top, fn.scope = r.scope, r.scope
	seen := map[string]bool{}
	r.collectVars(fn.body, func(n string) {
		if !seen[n] {
			seen[n] = true
			r.globalVars = append(r.globalVars, n)
		}
	})
	lex := map[string]bool{}
	for _, s := range fn.body {
		r.lexicals(s, func(name string, k bindKind, pos int) {
			if lex[name] || seen[name] {
				r.p.fail(s.position(), "Identifier '%s' has already been declared", name)
			}
			lex[name] = true
			r.globalLex = append(r.globalLex, &binding{name: name, kind: k})
		})
		if f, ok := s.(*funcDecl); ok {
			f.ref = &ref{name: f.fn.name}
			fn.hoisted = append(fn.hoisted, f)
			if !seen[f.fn.name] {
				seen[f.fn.name] = true
				r.globalVars = append(r.globalVars, f.fn.name)
			}
		}
	}
	r.stmts(fn.body)
	for _, s := range r.scopes {
		for _, b := range s.order {
			if b.captured {
				b.idx = s.heapN
				s.heapN++
			} else {
				b.idx = s.fs.nregs
				s.fs.nregs++
			}
		}
	}
	return r, nil
}

func (r *resolver) push() *cscope {
	s := &cscope{parent: r.scope, fs: r.fs, vars: map[string]*binding{}}
	r.scope = s
	r.scopes = append(r.scopes, s)
	return s
}
func (r *resolver) pop() { r.scope = r.scope.parent }

func (s *cscope) declare(name string, k bindKind, pos int) *binding {
	b := &binding{name: name, kind: k, scope: s, pos: pos}
	s.vars[name] = b
	s.order = append(s.order, b)
	return b
}

func (r *resolver) lexical(s *cscope, name string, k bindKind, pos int) {
	if old := s.vars[name]; old != nil {
		if !(old.kind == bFunc && k == bFunc) && !(old.kind == bSelf) {
			r.p.fail(pos, "Identifier '%s' has already been declared", name)
		}
	}
	s.declare(name, k, pos)
}

// lookup finds or creates the reference for name at the current scope.
func (r *resolver) lookup(name string, pos int) *ref {
	u := &ref{name: name, scope: r.scope, pos: pos}
	for s := r.scope; s != nil; s = s.parent {
		b := s.vars[name]
		if b == nil && name == "arguments" && s == s.fs.top && s.fs.parent != nil && !s.fs.fn.arrow {
			b = s.declare(name, bVar, 0)
			s.fs.fn.argsRef = &ref{name: name, b: b, scope: s}
		}
		if b == nil {
			continue
		}
		u.b = b
		if s.fs != r.fs {
			b.captured = true
		}
		if !r.initDecl && (b.kind == bLet || b.kind == bConst || b.kind == bClass) {
			u.check = s.fs != r.fs || pos < b.pos || s.always
			b.checked = b.checked || u.check
		}
		return u
	}
	return u
}

// receiver returns the reference through which code in the current function
// reaches a per-call value of the nearest non-arrow function: "%this",
// "%new.target" or "%callee". It is nil when the frame holds it directly.
func (r *resolver) receiver(name string, pos int) (u *ref, program bool) {
	fs := r.fs
	for fs.fn.arrow && fs.parent != nil {
		fs = fs.parent
	}
	if fs.parent == nil {
		return nil, true
	}
	derivedThis := name == "%this" && fs.fn.derived
	if fs == r.fs && !derivedThis {
		return nil, false
	}
	b := fs.top.vars[name]
	if b == nil {
		k := bVar
		if derivedThis {
			k = bLet
		}
		b = fs.top.declare(name, k, 1<<60)
		x := &ref{name: name, b: b, scope: fs.top}
		switch name {
		case "%this":
			fs.fn.thisRef = x
		case "%new.target":
			fs.fn.ntRef = x
		case "%callee":
			fs.fn.fnRef = x
		}
	}
	if fs != r.fs {
		b.captured = true
	}
	b.checked = b.checked || derivedThis
	return &ref{name: name, b: b, scope: r.scope, check: derivedThis, pos: pos}, false
}

// ---- declarations

func patternNames(p pattern, f func(*ident)) {
	switch p := p.(type) {
	case *ident:
		f(p)
	case *defaultPat:
		patternNames(p.to, f)
	case *arrayPat:
		for _, e := range p.elems {
			if e != nil {
				patternNames(e, f)
			}
		}
		if p.rest != nil {
			patternNames(p.rest, f)
		}
	case *objectPat:
		for _, e := range p.props {
			patternNames(e.to, f)
		}
		if p.rest != nil {
			patternNames(p.rest, f)
		}
	}
}

// collectVars reports names declared with var anywhere in the statements,
// not entering nested functions.
func (r *resolver) collectVars(list []stmt, f func(string)) {
	for _, s := range list {
		r.collectVar(s, f)
	}
}

func (r *resolver) collectVar(s stmt, f func(string)) {
	switch s := s.(type) {
	case *varDecl:
		if s.kind == "var" {
			for _, d := range s.decls {
				patternNames(d.to, func(id *ident) { f(id.name) })
			}
		}
	case *ifStmt:
		r.collectVar(s.a, f)
		if s.b != nil {
			r.collectVar(s.b, f)
		}
	case *forStmt:
		if d, ok := s.init.(*varDecl); ok {
			r.collectVar(d, f)
		}
		r.collectVar(s.body, f)
	case *forIn:
		if s.decl != nil {
			r.collectVar(s.decl, f)
		}
		r.collectVar(s.body, f)
	case *whileStmt:
		r.collectVar(s.body, f)
	case *labeled:
		r.collectVar(s.body, f)
	case *block:
		r.collectVars(s.list, f)
		r.annexB(s.list, f)
	case *tryStmt:
		r.collectVar(s.body, f)
		if s.catch != nil {
			r.collectVar(s.catch, f)
		}
		if s.finally != nil {
			r.collectVar(s.finally, f)
		}
	case *switchStmt:
		for _, c := range s.cases {
			r.collectVars(c.body, f)
			r.annexB(c.body, f)
		}
	}
}

// annexB hoists functions declared in blocks of sloppy code.
func (r *resolver) annexB(list []stmt, f func(string)) {
	for _, s := range list {
		if d, ok := s.(*funcDecl); ok && !d.fn.strict && !d.fn.async && !d.fn.gen {
			d.annexB = &ref{}
			f(d.fn.name)
		}
	}
}

func (r *resolver) lexicals(s stmt, f func(name string, k bindKind, pos int)) {
	switch s := s.(type) {
	case *varDecl:
		if s.kind == "var" {
			return
		}
		k := bLet
		if s.kind == "const" {
			k = bConst
		}
		for _, d := range s.decls {
			end := d.to.position() + 1
			if d.init != nil {
				end = maxPos(d.init) + 1
			}
			patternNames(d.to, func(id *ident) { f(id.name, k, end) })
		}
	case *classDecl:
		f(s.cls.name, bClass, 1<<60)
	}
}

// maxPos returns a position not before any identifier evaluated inside x.
// The initialiser's own references must keep their checks, so scan it.
func maxPos(x expr) int {
	m := x.position()
	var walk func(n any)
	up := func(n node) {
		if n != nil && n.position() > m {
			m = n.position()
		}
	}
	walk = func(n any) {
		switch n := n.(type) {
		case nil:
		case *ident:
			up(n)
		case *unary:
			walk(n.x)
		case *binary:
			walk(n.a)
			walk(n.b)
		case *logical:
			walk(n.a)
			walk(n.b)
		case *cond:
			walk(n.test)
			walk(n.a)
			walk(n.b)
		case *paren:
			walk(n.x)
		case *member:
			walk(n.obj)
			if n.key != nil {
				walk(n.key)
			}
		case *call:
			walk(n.fn)
			for _, a := range n.args {
				walk(a)
			}
		case *numLit, *strLit, *constLit, *funcExpr, *thisExpr, *regexLit:
			// Functions compare across frames, which always checks.
		default:
			m = 1 << 60 // anything else: check every reference
		}
	}
	walk(x)
	return m
}

func (r *resolver) enterBlock(list []stmt) (s *cscope, funcs []*funcDecl) {
	s = r.push()
	for _, st := range list {
		r.lexicals(st, func(n string, k bindKind, pos int) { r.lexical(s, n, k, pos) })
		if d, ok := st.(*funcDecl); ok {
			r.lexical(s, d.fn.name, bFunc, 0)
			funcs = append(funcs, d)
		}
	}
	return
}

// blockFuncs resolves hoisted functions after the scope is populated.
func (r *resolver) blockFuncs(funcs []*funcDecl) {
	for _, d := range funcs {
		d.ref = r.lookup(d.fn.name, 1<<60)
		if d.annexB != nil {
			// Resolve from outside the block to find the var.
			inner := r.scope
			r.scope = r.fs.top
			d.annexB = r.lookup(d.fn.name, 1<<60)
			r.scope = inner
			if b := d.annexB.b; b != nil && b.kind != bVar && b.kind != bFunc || b == nil && r.fs.parent != nil {
				d.annexB = nil
			}
		}
	}
}

// ---- functions

func (r *resolver) function(fn *function) {
	outer, outerScope := r.fs, r.scope
	r.fs = &funcState{parent: outer, fn: fn}
	fn.fs = r.fs
	top := r.push()
	r.fs.top, fn.scope = top, top
	if fn.selfName {
		top.declare(fn.name, bSelf, 0)
	}
	declVar := func(n string) {
		if b := top.vars[n]; b == nil || b.kind == bSelf {
			top.declare(n, bVar, 0)
		}
	}
	for _, p := range fn.params {
		patternNames(p, func(id *ident) { declVar(id.name) })
	}
	if fn.rest != nil {
		patternNames(fn.rest, func(id *ident) { declVar(id.name) })
	}
	r.collectVars(fn.body, declVar)
	for _, s := range fn.body {
		if d, ok := s.(*funcDecl); ok {
			declVar(d.fn.name)
			fn.hoisted = append(fn.hoisted, d)
		}
	}
	for _, s := range fn.body {
		r.lexicals(s, func(n string, k bindKind, pos int) { r.lexical(top, n, k, pos) })
	}
	if fn.selfName && top.vars[fn.name].kind == bSelf {
		fn.self = r.lookup(fn.name, 0)
	}
	for _, p := range fn.params {
		r.pattern(p)
	}
	if fn.rest != nil {
		r.pattern(fn.rest)
	}
	for _, d := range fn.hoisted {
		d.ref = r.lookup(d.fn.name, 1<<60)
	}
	if fn.expr != nil {
		r.expr(fn.expr)
	}
	r.stmts(fn.body)
	r.fs, r.scope = outer, outerScope
}

func (r *resolver) classExpr(c *classExpr) {
	env := &classEnv{parent: r.class, names: map[string]*Symbol{}}
	kinds := map[string]propKind{}
	for _, m := range c.members {
		if m.private {
			k, dup := kinds[m.name]
			if dup && !(k == pGet && m.kind == pSet || k == pSet && m.kind == pGet) {
				r.p.fail(int(m.at), "Identifier '%s' has already been declared", m.name)
			}
			kinds[m.name] = m.kind
			if !dup {
				env.names[m.name] = &Symbol{desc: m.name, private: true}
			}
		}
	}
	c.privates = env.names
	c.scope = r.push()
	if c.name != "" {
		c.scope.declare(c.name, bConst, 1<<60)
		c.ref = r.lookup(c.name, 0)
	}
	if c.super != nil {
		r.expr(c.super)
	}
	r.class = env
	r.function(c.ctor)
	for _, m := range c.members {
		if m.key != nil {
			r.expr(m.key)
		}
		if m.fn != nil {
			r.function(m.fn)
		}
	}
	r.class = env.parent
	r.pop()
}

func (r *resolver) private(name string, pos int) *Symbol {
	for e := r.class; e != nil; e = e.parent {
		if s := e.names[name]; s != nil {
			return s
		}
	}
	r.p.fail(pos, "Private field '%s' must be declared in an enclosing class", name)
	return nil
}

// ---- traversal

func (r *resolver) pattern(p pattern) {
	switch p := p.(type) {
	case nil:
	case *defaultPat:
		r.pattern(p.to)
		r.expr(p.def)
	case *arrayPat:
		for _, e := range p.elems {
			if e != nil {
				r.pattern(e)
			}
		}
		if p.rest != nil {
			r.pattern(p.rest)
		}
	case *objectPat:
		for _, e := range p.props {
			if e.key != nil {
				r.expr(e.key)
			}
			r.pattern(e.to)
		}
		if p.rest != nil {
			r.pattern(p.rest)
		}
	default:
		r.expr(p)
	}
}

func (r *resolver) stmts(l []stmt) {
	for _, s := range l {
		r.stmt(s)
	}
}

func (r *resolver) decl(d *varDecl) {
	for _, v := range d.decls {
		if v.init != nil {
			r.expr(v.init)
		}
		r.declPattern(v.to)
	}
}

// declPattern resolves the target of a declaration. Names are initialised
// there, so they need no check, unlike default values and computed keys.
func (r *resolver) declPattern(p pattern) {
	patternNames(p, func(id *ident) {
		r.initDecl = true
		id.ref = r.lookup(id.name, int(id.at))
		r.initDecl = false
	})
	r.pattern(p)
}

func (r *resolver) stmt(s stmt) {
	switch s := s.(type) {
	case nil:
	case *varDecl:
		r.decl(s)
	case *funcDecl:
		r.function(s.fn)
	case *classDecl:
		r.classExpr(s.cls)
		s.ref = r.lookup(s.cls.name, 1<<60)
	case *returnStmt:
		if r.fs.parent == nil {
			r.p.fail(int(s.at), "Illegal return statement")
		}
		r.maybe(s.x)
	case *ifStmt:
		r.expr(s.test)
		r.sub(&s.a)
		if s.b != nil {
			r.sub(&s.b)
		}
	case *forStmt:
		s.scope = r.push()
		if d, ok := s.init.(*varDecl); ok {
			r.lexicals(d, func(n string, k bindKind, pos int) { r.lexical(s.scope, n, k, pos) })
			r.decl(d)
		} else if s.init != nil {
			r.expr(s.init)
		}
		r.maybe(s.test)
		r.maybe(s.update)
		r.sub(&s.body)
		r.pop()
	case *forIn:
		s.scope = r.push()
		if s.decl != nil {
			r.lexicals(s.decl, func(n string, k bindKind, _ int) { r.lexical(s.scope, n, k, s.x.position()) })
		}
		r.expr(s.x)
		if s.decl != nil {
			r.declPattern(s.to)
		} else {
			r.pattern(s.to)
		}
		r.sub(&s.body)
		r.pop()
	case *whileStmt:
		r.expr(s.test)
		r.sub(&s.body)
	case *throwStmt:
		r.expr(s.x)
	case *tryStmt:
		r.stmt(s.body)
		if s.catch != nil {
			s.scope = r.push()
			if s.param != nil {
				patternNames(s.param, func(id *ident) { r.lexical(s.scope, id.name, bVar, 0) })
				r.pattern(s.param)
			}
			r.stmt(s.catch)
			r.pop()
		}
		if s.finally != nil {
			r.stmt(s.finally)
		}
	case *switchStmt:
		r.expr(s.x)
		var all []stmt
		for _, c := range s.cases {
			all = append(all, c.body...)
		}
		s.scope, s.funcs = r.enterBlock(all)
		s.scope.always = true
		r.blockFuncs(s.funcs)
		for _, c := range s.cases {
			r.maybe(c.test)
			r.stmts(c.body)
		}
		r.pop()
	case *block:
		s.scope, s.funcs = r.enterBlock(s.list)
		r.blockFuncs(s.funcs)
		r.stmts(s.list)
		r.pop()
	case *exprStmt:
		r.expr(s.x)
	case *labeled:
		r.sub(&s.body)
	}
}

// sub resolves a statement in a position without its own block; a function
// declaration there gets one.
func (r *resolver) sub(s *stmt) {
	if d, ok := (*s).(*funcDecl); ok {
		*s = &block{at: d.at, list: []stmt{d}}
	}
	r.stmt(*s)
}

func (r *resolver) maybe(x expr) {
	if x != nil {
		r.expr(x)
	}
}

func (r *resolver) exprs(l []expr) {
	for _, x := range l {
		r.maybe(x)
	}
}

func (r *resolver) expr(x expr) {
	switch x := x.(type) {
	case *ident:
		if x.ref == nil {
			x.ref = r.lookup(x.name, int(x.at))
		}
	case *thisExpr:
		x.ref, _ = r.receiver("%this", int(x.at))
	case *newTarget:
		var prog bool
		if x.ref, prog = r.receiver("%new.target", int(x.at)); prog {
			r.p.fail(int(x.at), "new.target expression is not allowed here")
		}
	case *superRef:
		var prog bool
		if x.fn, prog = r.receiver("%callee", int(x.at)); prog {
			r.p.fail(int(x.at), "'super' keyword unexpected here")
		}
		x.this, _ = r.receiver("%this", int(x.at))
		x.nt, _ = r.receiver("%new.target", int(x.at))
	case *templateLit:
		if x.tag != nil {
			r.expr(x.tag)
		}
		r.exprs(x.exprs)
	case *arrayLit:
		r.exprs(x.elems)
	case *objectLit:
		for _, d := range x.props {
			if d.cover != nil {
				r.p.fail(int(d.at), "Invalid shorthand property initializer")
			}
			r.maybe(d.key)
			r.maybe(d.value)
			if d.fn != nil {
				r.function(d.fn)
			}
		}
	case *funcExpr:
		r.function(x.fn)
	case *classExpr:
		r.classExpr(x)
	case *unary:
		if m, ok := x.x.(*member); ok && x.op == "delete" && m.private {
			r.p.fail(int(x.at), "Private fields can not be deleted")
		}
		r.expr(x.x)
	case *update:
		r.expr(x.x)
	case *binary:
		r.expr(x.a)
		r.expr(x.b)
	case *logical:
		r.expr(x.a)
		r.expr(x.b)
	case *assign:
		r.pattern(x.to)
		r.expr(x.v)
	case *cond:
		r.expr(x.test)
		r.expr(x.a)
		r.expr(x.b)
	case *call:
		r.expr(x.fn)
		r.exprs(x.args)
	case *newExpr:
		r.expr(x.fn)
		r.exprs(x.args)
	case *member:
		r.expr(x.obj)
		r.maybe(x.key)
		if x.private {
			x.key = &constLit{x.at, symValue(r.private(x.name, int(x.at)))}
		}
	case *privateIn:
		r.expr(x.x)
		x.name = x.name[1:]
		s := r.private("#"+x.name, int(x.at))
		x.x = &binary{x.at, "in", &constLit{x.at, symValue(s)}, x.x}
	case *optChain:
		r.expr(x.x)
	case *seq:
		r.exprs(x.list)
	case *spread:
		r.expr(x.x)
	case *yield:
		r.maybe(x.x)
	case *await:
		r.expr(x.x)
	case *paren:
		if x.comma || x.rest != nil {
			r.p.fail(int(x.at), "Unexpected token ')'")
		}
		r.expr(x.x)
	}
}
