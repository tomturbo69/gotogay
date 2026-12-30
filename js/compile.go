package js

import (
	"math"
	"sort"
	"strings"
)

// The compiler turns resolved AST nodes into closures. Expressions become ex,
// statements become st and report how they completed.

type ex func(f *frame) Value
type st func(f *frame) ctl

type ctl uint8

const (
	cNormal ctl = iota
	cBreak
	cContinue
	cReturn
)

type source struct {
	file, text string
	lines      []int
}

func (s *source) position(pos int) (line, col int) {
	if s.lines == nil {
		s.lines = []int{0}
		for i := 0; i < len(s.text); i++ {
			if s.text[i] == '\n' {
				s.lines = append(s.lines, i+1)
			}
		}
	}
	i := sort.SearchInts(s.lines, pos+1) - 1
	return i + 1, pos - s.lines[i] + 1
}

// code is a compiled function body.
type code struct {
	name    string
	src     *source
	text    string
	start   int
	nregs   int
	nparams int
	strict  bool
	arrow   bool
	async   bool
	gen     bool
	class   bool
	derived bool
	ctor    bool // usable with new
	method  bool

	exec func(f *frame) Value

	globalVars []string
	globalLex  []*binding
}

type compiler struct {
	src *source
	// top is set in script-level statements, whose expression values are kept
	// as the completion value of the script.
	top bool
}

func compileScript(src, file string) (*code, error) {
	fn, err := parseProgram(file, src)
	if err != nil {
		return nil, err
	}
	r, err := resolveProgram(file, src, fn)
	if err != nil {
		return nil, err
	}
	c := &compiler{src: &source{file: file, text: src}}
	cd := &code{src: c.src, strict: fn.strict, nregs: fn.fs.nregs, globalVars: r.globalVars, globalLex: r.globalLex}
	hoist := c.hoist(fn.hoisted)
	c.top = true
	body := make([]st, len(fn.body))
	for i, s := range fn.body {
		body[i] = c.stmt(s)
	}
	cd.exec = func(f *frame) Value {
		hoist(f)
		for _, s := range body {
			if s(f) != cNormal {
				break
			}
		}
		return f.ret
	}
	return cd, nil
}

// ---- variables

func (s *cscope) enter(f *frame) {
	if s.heapN > 0 {
		f.scope = &Scope{make([]Value, s.heapN), f.scope}
	}
}

// tdz returns a function that marks bindings needing a check as
// uninitialised, or nil if there are none.
func (s *cscope) tdz() func(f *frame) {
	var regs, heap []int
	for _, b := range s.order {
		if b.checked {
			if b.captured {
				heap = append(heap, b.idx)
			} else {
				regs = append(regs, b.idx)
			}
		}
	}
	if regs == nil && heap == nil {
		return nil
	}
	return func(f *frame) {
		for _, i := range regs {
			f.regs[i] = empty
		}
		for _, i := range heap {
			f.scope.vars[i] = empty
		}
	}
}

func (u *ref) depth() int {
	d := 0
	for s := u.scope; s != u.b.scope; s = s.parent {
		if s.heapN > 0 {
			d++
		}
	}
	return d
}

func (f *frame) up(d int) *Scope {
	s := f.scope
	for ; d > 0; d-- {
		s = s.parent
	}
	return s
}

func uninitialised(f *frame, name string) {
	if name == "%this" {
		f.rt.Throw("ReferenceError", "Must call super constructor in derived class before accessing 'this' or returning from derived constructor")
	}
	f.rt.Throw("ReferenceError", "Cannot access '"+name+"' before initialization")
}

func (c *compiler) load(u *ref) ex {
	if u.b == nil {
		return func(f *frame) Value {
			v, ok := f.rt.loadGlobal(u)
			if !ok {
				f.pos = u.pos
				f.rt.Throw("ReferenceError", u.name+" is not defined")
			}
			return v
		}
	}
	i := u.b.idx
	if !u.b.captured {
		if u.check {
			return func(f *frame) Value {
				v := f.regs[i]
				if v.k == kEmpty {
					f.pos = u.pos
					uninitialised(f, u.name)
				}
				return v
			}
		}
		return func(f *frame) Value { return f.regs[i] }
	}
	d := u.depth()
	if u.check {
		return func(f *frame) Value {
			v := f.up(d).vars[i]
			if v.k == kEmpty {
				f.pos = u.pos
				uninitialised(f, u.name)
			}
			return v
		}
	}
	switch d {
	case 0:
		return func(f *frame) Value { return f.scope.vars[i] }
	case 1:
		return func(f *frame) Value { return f.scope.parent.vars[i] }
	}
	return func(f *frame) Value { return f.up(d).vars[i] }
}

func (rt *Runtime) loadGlobal(u *ref) (Value, bool) {
	if u.cell != nil {
		if u.cell.v.k == kEmpty {
			rt.Throw("ReferenceError", "Cannot access '"+u.name+"' before initialization")
		}
		return u.cell.v, true
	}
	g := rt.Global
	if i := u.slot; i < len(g.keys) && g.keys[i].s == u.name && g.keys[i].sym == nil {
		if p := &g.vals[i]; p.flags&fAccessor == 0 {
			return p.v, true
		}
	}
	if cell := rt.lex[u.name]; cell != nil {
		u.cell = cell
		return rt.loadGlobal(u)
	}
	k := strKey(u.name)
	if i := g.find(k); i >= 0 {
		u.slot = i
		if p := &g.vals[i]; p.flags&fAccessor == 0 {
			return p.v, true
		}
		return rt.callGetter(&g.vals[i], objValue(g)), true
	}
	if rt.hasProp(g, k) {
		return rt.get(g, k, objValue(g)), true
	}
	return Undefined, false
}

// store returns a setter for a variable. init marks the initialisation of a
// declaration rather than an assignment.
func (c *compiler) store(u *ref, init bool) func(f *frame, v Value) {
	if u.b == nil {
		return func(f *frame, v Value) {
			rt := f.rt
			if cell := rt.lex[u.name]; cell != nil {
				if !init {
					if cell.v.k == kEmpty {
						uninitialised(f, u.name)
					}
					if cell.konst {
						f.pos = u.pos
						rt.Throw("TypeError", "Assignment to constant variable.")
					}
				}
				cell.v = v
				return
			}
			if g := rt.Global; u.slot < len(g.keys) && g.keys[u.slot].s == u.name && g.vals[u.slot].flags&(fAccessor|fWritable) == fWritable {
				g.vals[u.slot].v = v
				return
			}
			k := strKey(u.name)
			if f.code.strict && !rt.hasProp(rt.Global, k) {
				f.pos = u.pos
				rt.Throw("ReferenceError", u.name+" is not defined")
			}
			rt.set(rt.Global, k, v, objValue(rt.Global))
		}
	}
	i := u.b.idx
	if !init {
		switch u.b.kind {
		case bConst:
			return func(f *frame, v Value) {
				f.pos = u.pos
				f.rt.Throw("TypeError", "Assignment to constant variable.")
			}
		case bSelf:
			return func(f *frame, v Value) {}
		}
		if u.check {
			d := 0
			if u.b.captured {
				d = u.depth()
			}
			return func(f *frame, v Value) {
				p := f.regs
				if u.b.captured {
					p = f.up(d).vars
				}
				if p[i].k == kEmpty {
					f.pos = u.pos
					uninitialised(f, u.name)
				}
				p[i] = v
			}
		}
	}
	if !u.b.captured {
		return func(f *frame, v Value) { f.regs[i] = v }
	}
	d := u.depth()
	if d == 0 {
		return func(f *frame, v Value) { f.scope.vars[i] = v }
	}
	return func(f *frame, v Value) { f.up(d).vars[i] = v }
}

// ---- functions

func (c *compiler) hoist(decls []*funcDecl) func(f *frame) {
	type h struct {
		set func(*frame, Value)
		fn  ex
	}
	var hs []h
	for _, d := range decls {
		hs = append(hs, h{c.store(d.ref, true), c.function(d.fn)})
	}
	return func(f *frame) {
		for i := range hs {
			hs[i].set(f, hs[i].fn(f))
		}
	}
}

func (c *compiler) compileFunc(fn *function) *code {
	defer func(t bool) { c.top = t }(c.top)
	c.top = false
	cd := &code{name: fn.name, src: c.src, text: fn.src, start: int(fn.at), nregs: fn.fs.nregs, nparams: fn.nparams, strict: fn.strict,
		arrow: fn.arrow, async: fn.async, gen: fn.gen, class: fn.class, derived: fn.derived, method: fn.method}
	cd.ctor = fn.class || !fn.arrow && !fn.method && !fn.async && !fn.gen
	top := fn.scope
	tdz := top.tdz()
	var pre []func(f *frame)
	if fn.self != nil {
		set := c.store(fn.self, true)
		pre = append(pre, func(f *frame) { set(f, objValue(f.callee)) })
	}
	if fn.thisRef != nil && !fn.derived {
		set := c.store(fn.thisRef, true)
		pre = append(pre, func(f *frame) { set(f, f.this) })
	}
	if fn.ntRef != nil {
		set := c.store(fn.ntRef, true)
		pre = append(pre, func(f *frame) {
			if f.newTarget != nil {
				set(f, objValue(f.newTarget))
			}
		})
	}
	if fn.fnRef != nil {
		set := c.store(fn.fnRef, true)
		pre = append(pre, func(f *frame) { set(f, objValue(f.callee)) })
	}
	if fn.argsRef != nil {
		set := c.store(fn.argsRef, true)
		pre = append(pre, func(f *frame) { set(f, objValue(f.rt.newArguments(f))) })
	}
	// Parameters: plain names in registers are copied directly.
	simple := 0
	for simple < len(fn.params) {
		id, ok := fn.params[simple].(*ident)
		if !ok || id.ref.b.captured || id.ref.b.idx != simple {
			break
		}
		simple++
	}
	for i := simple; i < len(fn.params); i++ {
		set := c.bind(fn.params[i], true)
		pre = append(pre, func(f *frame) { set(f, Arg(f.args, i)) })
	}
	if fn.rest != nil {
		set, n := c.bind(fn.rest, true), len(fn.params)
		pre = append(pre, func(f *frame) {
			var r []Value
			if len(f.args) > n {
				r = append(r, f.args[n:]...)
			}
			set(f, objValue(f.rt.NewArray(r)))
		})
	}
	if len(fn.hoisted) > 0 {
		pre = append(pre, c.hoist(fn.hoisted))
	}
	heap := top.heapN > 0
	enter := func(f *frame) {
		if heap {
			f.scope = &Scope{make([]Value, top.heapN), f.scope}
		}
		if tdz != nil {
			tdz(f)
		}
		copy(f.regs[:simple], f.args)
		for _, p := range pre {
			p(f)
		}
	}
	if fn.expr != nil {
		x := c.expr(fn.expr)
		cd.exec = func(f *frame) Value { enter(f); return x(f) }
		return cd
	}
	body := c.stmts(fn.body)
	if fn.derived {
		var this ex
		if fn.thisRef != nil {
			u := *fn.thisRef
			u.check = true
			this = c.load(&u)
		} else {
			this = func(f *frame) Value { uninitialised(f, "%this"); return Undefined }
		}
		cd.exec = func(f *frame) Value {
			enter(f)
			if body(f) == cReturn && f.ret.k == KObject {
				return f.ret
			}
			return this(f)
		}
		return cd
	}
	cd.exec = func(f *frame) Value {
		enter(f)
		if body(f) == cReturn {
			return f.ret
		}
		return Undefined
	}
	return cd
}

func (rt *Runtime) newArguments(f *frame) *Object {
	o := rt.NewObject(rt.protos.Object)
	o.class = "Arguments"
	o.arr = append(make([]Value, 0, len(f.args)), f.args...)
	o.add(strKey("length"), Int(len(f.args)), fHidden)
	o.add(symKey(symIterator), objValue(rt.arrayValues), fHidden)
	if !f.code.strict {
		o.add(strKey("callee"), objValue(f.callee), fHidden)
	}
	return o
}

func (rt *Runtime) closure(cd *code, env *Scope) *Object {
	return &Object{proto: rt.protos.Function, class: "Function", lazy: true,
		fn: &funcData{name: cd.name, n: cd.nparams, code: cd, env: env}}
}

func (c *compiler) function(fn *function) ex {
	cd := c.compileFunc(fn)
	return func(f *frame) Value { return objValue(f.rt.closure(cd, f.scope)) }
}

// ---- statements

func (c *compiler) stmts(l []stmt) st {
	list := make([]st, 0, len(l))
	for _, s := range l {
		switch s := s.(type) {
		case *emptyStmt:
			continue
		case *funcDecl:
			if s.annexB == nil {
				continue
			}
		}
		list = append(list, c.stmt(s))
	}
	switch len(list) {
	case 0:
		return func(*frame) ctl { return cNormal }
	case 1:
		return list[0]
	case 2:
		a, b := list[0], list[1]
		return func(f *frame) ctl {
			if r := a(f); r != cNormal {
				return r
			}
			return b(f)
		}
	}
	return func(f *frame) ctl {
		for _, s := range list {
			if r := s(f); r != cNormal {
				return r
			}
		}
		return cNormal
	}
}

// scoped wraps a body with creation of its runtime scope.
func (c *compiler) scoped(s *cscope, funcs []*funcDecl, body st) st {
	tdz := s.tdz()
	var hoist func(*frame)
	if len(funcs) > 0 {
		hoist = c.hoist(funcs)
	}
	if s.heapN == 0 && tdz == nil && hoist == nil {
		return body
	}
	return func(f *frame) ctl {
		saved := f.scope
		s.enter(f)
		if tdz != nil {
			tdz(f)
		}
		if hoist != nil {
			hoist(f)
		}
		r := body(f)
		f.scope = saved
		return r
	}
}

// caught reports whether a jump that completed a loop body targets this loop.
func caught(f *frame, labels []string) bool {
	if f.label == "" {
		return true
	}
	for _, l := range labels {
		if l == f.label {
			f.label = ""
			return true
		}
	}
	return false
}

func (c *compiler) stmt(s stmt) st { return c.stmtL(s, nil) }

func (c *compiler) stmtL(s stmt, labels []string) st {
	pos := s.position()
	switch s := s.(type) {
	case *exprStmt:
		x := c.expr(s.x)
		if c.top {
			return func(f *frame) ctl { f.pos = pos; f.ret = x(f); return cNormal }
		}
		return func(f *frame) ctl { f.pos = pos; x(f); return cNormal }
	case *varDecl:
		return c.varDecl(s)
	case *funcDecl:
		if s.annexB == nil {
			return func(*frame) ctl { return cNormal }
		}
		get, set := c.load(s.ref), c.store(s.annexB, true)
		return func(f *frame) ctl { set(f, get(f)); return cNormal }
	case *classDecl:
		cls, set := c.class(s.cls), c.store(s.ref, true)
		return func(f *frame) ctl { set(f, cls(f)); return cNormal }
	case *returnStmt:
		if s.x == nil {
			return func(f *frame) ctl { f.ret = Undefined; return cReturn }
		}
		x := c.expr(s.x)
		return func(f *frame) ctl { f.ret = x(f); return cReturn }
	case *ifStmt:
		t, a := c.test(s.test), c.stmt(s.a)
		if s.b == nil {
			return func(f *frame) ctl {
				if t(f) {
					return a(f)
				}
				return cNormal
			}
		}
		b := c.stmt(s.b)
		return func(f *frame) ctl {
			if t(f) {
				return a(f)
			}
			return b(f)
		}
	case *block:
		return c.scoped(s.scope, s.funcs, c.stmts(s.list))
	case *forStmt:
		return c.forStmt(s, labels)
	case *forIn:
		return c.forIn(s, labels)
	case *whileStmt:
		t, body := c.test(s.test), c.stmt(s.body)
		return func(f *frame) ctl {
			for first := s.do; first || t(f); first = false {
				if f.rt.interrupt.Load() != 0 {
					f.rt.checkInterrupt()
				}
				if r := body(f); r != cNormal {
					if r == cReturn {
						return r
					}
					if !caught(f, labels) {
						return r
					}
					if r == cBreak {
						break
					}
				}
			}
			return cNormal
		}
	case *jumpStmt:
		r := cBreak
		if s.cont {
			r = cContinue
		}
		return func(f *frame) ctl { f.label = s.label; return r }
	case *throwStmt:
		x := c.expr(s.x)
		return func(f *frame) ctl { f.pos = pos; panic(&Throw{x(f)}) }
	case *tryStmt:
		return c.try(s)
	case *switchStmt:
		return c.switchStmt(s)
	case *labeled:
		body := c.stmtL(s.body, s.labels)
		return func(f *frame) ctl {
			r := body(f)
			if r == cBreak && f.label != "" && caught(f, s.labels) {
				return cNormal
			}
			return r
		}
	}
	return func(*frame) ctl { return cNormal }
}

func (c *compiler) varDecl(s *varDecl) st {
	var list []st
	for _, d := range s.decls {
		if d.init == nil {
			if s.kind == "var" {
				continue
			}
			set := c.store(d.to.(*ident).ref, true)
			list = append(list, func(f *frame) ctl { set(f, Undefined); return cNormal })
			continue
		}
		set, x, pos := c.bind(d.to, true), c.expr(d.init), d.to.position()
		if id, ok := d.to.(*ident); ok && id.ref.b != nil && !id.ref.b.captured {
			i := id.ref.b.idx
			list = append(list, func(f *frame) ctl { f.pos = pos; f.regs[i] = x(f); return cNormal })
			continue
		}
		list = append(list, func(f *frame) ctl { f.pos = pos; set(f, x(f)); return cNormal })
	}
	if len(list) == 1 {
		return list[0]
	}
	return func(f *frame) ctl {
		for _, s := range list {
			s(f)
		}
		return cNormal
	}
}

func (c *compiler) forStmt(s *forStmt, labels []string) st {
	var init st
	switch d := s.init.(type) {
	case nil:
	case *varDecl:
		init = c.varDecl(d)
	default:
		x := c.expr(d)
		init = func(f *frame) ctl { x(f); return cNormal }
	}
	var test func(*frame) bool
	if s.test != nil {
		test = c.test(s.test)
	}
	var update ex
	if s.update != nil {
		update = c.expr(s.update)
	}
	body := c.stmt(s.body)
	perIter := s.scope.heapN > 0
	return c.scoped(s.scope, nil, func(f *frame) ctl {
		if init != nil {
			init(f)
		}
		for {
			if perIter { // closures capture this iteration's variables
				f.scope = &Scope{append([]Value(nil), f.scope.vars...), f.scope.parent}
			}
			if test != nil && !test(f) {
				return cNormal
			}
			if f.rt.interrupt.Load() != 0 {
				f.rt.checkInterrupt()
			}
			if r := body(f); r != cNormal {
				if r == cReturn || !caught(f, labels) {
					return r
				}
				if r == cBreak {
					return cNormal
				}
			}
			if perIter {
				f.scope = &Scope{append([]Value(nil), f.scope.vars...), f.scope.parent}
			}
			if update != nil {
				update(f)
			}
		}
	})
}

func (c *compiler) forIn(s *forIn, labels []string) st {
	x := c.expr(s.x)
	set := c.bind(s.to, s.decl != nil)
	body := c.stmt(s.body)
	tdz := s.scope.tdz()
	pos := int(s.at)
	return func(f *frame) ctl {
		rt := f.rt
		saved := f.scope
		s.scope.enter(f)
		if tdz != nil {
			tdz(f)
		}
		v := x(f)
		f.scope = saved
		result := cNormal
		each := func(v Value) bool {
			if rt.interrupt.Load() != 0 {
				rt.checkInterrupt()
			}
			s.scope.enter(f)
			set(f, v)
			r := body(f)
			f.scope = saved
			switch {
			case r == cNormal:
				return true
			case r == cReturn || !caught(f, labels):
				result = r
				return false
			}
			return r == cContinue
		}
		f.pos = pos
		switch {
		case !s.of:
			if !v.IsNullish() {
				rt.forInKeys(rt.ToObject(v), each)
			}
		case s.await:
			rt.iterateAsync(f, v, each)
		default:
			rt.iterate(v, each)
		}
		return result
	}
}

// forInKeys visits enumerable string keys along the prototype chain.
func (rt *Runtime) forInKeys(o *Object, each func(Value) bool) {
	seen := map[string]bool{}
	for p := o; p != nil; p = p.proto {
		for _, k := range rt.ownKeys(p) {
			if k.sym != nil || seen[k.s] {
				continue
			}
			d, ok := rt.getOwn(p, k)
			if !ok { // deleted during iteration
				continue
			}
			seen[k.s] = true
			if d.flags&fEnumerable != 0 && !each(Str(k.s)) {
				return
			}
		}
	}
}

type genReturn struct{ v Value } // unwinds a generator resumed with return()

func (c *compiler) try(s *tryStmt) st {
	body := c.stmt(s.body)
	var handler func(f *frame, v Value) ctl
	if s.catch != nil {
		block := c.stmt(s.catch)
		var set func(*frame, Value)
		if s.param != nil {
			set = c.bind(s.param, true)
		}
		handler = func(f *frame, v Value) ctl {
			saved := f.scope
			s.scope.enter(f)
			if set != nil {
				set(f, v)
			}
			r := block(f)
			f.scope = saved
			return r
		}
	}
	// guard runs g, turning an exception into a result.
	guard := func(f *frame, g func() ctl) (r ctl, t *Throw) {
		m, scope := f.rt.mark(), f.scope
		defer func() {
			switch e := recover().(type) {
			case nil:
			case *Throw:
				f.rt.unwind(m)
				f.scope = scope
				t = e
			case *genReturn:
				f.rt.unwind(m)
				f.scope = scope
				f.ret, r = e.v, cReturn
			default:
				panic(e)
			}
		}()
		return g(), nil
	}
	inner := func(f *frame) ctl {
		r, t := guard(f, func() ctl { return body(f) })
		if t != nil {
			return handler(f, t.Value)
		}
		return r
	}
	if s.finally == nil {
		return inner
	}
	if handler == nil {
		inner = body
	}
	fin := c.stmt(s.finally)
	return func(f *frame) ctl {
		r, t := guard(f, func() ctl { return inner(f) })
		ret, label := f.ret, f.label
		f.label = ""
		if q := fin(f); q != cNormal {
			return q
		}
		if t != nil {
			panic(t)
		}
		f.ret, f.label = ret, label
		return r
	}
}

func (c *compiler) switchStmt(s *switchStmt) st {
	x := c.expr(s.x)
	n := len(s.cases)
	tests, bodies, def := make([]ex, n), make([]st, n), -1
	for i, k := range s.cases {
		if k.test == nil {
			def = i
		} else {
			tests[i] = c.expr(k.test)
		}
		bodies[i] = c.stmts(k.body)
	}
	inner := func(f *frame) ctl {
		v := f.ret // passed through the frame to stay re-entrant
		start := def
		for i, t := range tests {
			if t != nil && strictEquals(v, t(f)) {
				start = i
				break
			}
		}
		if start < 0 {
			return cNormal
		}
		for _, b := range bodies[start:] {
			if r := b(f); r != cNormal {
				if r == cBreak && f.label == "" {
					return cNormal
				}
				return r
			}
		}
		return cNormal
	}
	body := c.scoped(s.scope, s.funcs, inner)
	return func(f *frame) ctl { f.ret = x(f); return body(f) }
}

// ---- patterns

// bind compiles storing into a pattern.
func (c *compiler) bind(p pattern, init bool) func(f *frame, v Value) {
	switch p := p.(type) {
	case *ident:
		return c.store(p.ref, init)
	case *member:
		return c.storeMember(p)
	case *defaultPat:
		set, def := c.bind(p.to, init), c.expr(p.def)
		return func(f *frame, v Value) {
			if v.k == KUndefined {
				v = def(f)
			}
			set(f, v)
		}
	case *arrayPat:
		sets := make([]func(*frame, Value), len(p.elems))
		for i, e := range p.elems {
			if e != nil {
				sets[i] = c.bind(e, init)
			}
		}
		var rest func(*frame, Value)
		if p.rest != nil {
			rest = c.bind(p.rest, init)
		}
		pos := int(p.at)
		return func(f *frame, v Value) {
			f.pos = pos
			it := f.rt.newIterator(v)
			for _, set := range sets {
				x, _ := it.step()
				if set != nil {
					set(f, x)
				}
			}
			if rest != nil {
				var r []Value
				for x, ok := it.step(); ok; x, ok = it.step() {
					r = append(r, x)
				}
				rest(f, objValue(f.rt.NewArray(r)))
			}
			it.close()
		}
	case *objectPat:
		type item struct {
			name PropKey
			key  ex
			set  func(*frame, Value)
		}
		var items []item
		for _, e := range p.props {
			it := item{name: strKey(e.name), set: c.bind(e.to, init)}
			if e.key != nil {
				it.key = c.expr(e.key)
			}
			items = append(items, it)
		}
		var rest func(*frame, Value)
		if p.rest != nil {
			rest = c.bind(p.rest, init)
		}
		pos := int(p.at)
		return func(f *frame, v Value) {
			rt := f.rt
			if v.IsNullish() {
				f.pos = pos
				rt.Throw("TypeError", "Cannot destructure '"+rt.ToString(v)+"' as it is "+rt.ToString(v)+".")
			}
			var used map[PropKey]bool
			if rest != nil {
				used = map[PropKey]bool{}
			}
			for _, it := range items {
				k := it.name
				if it.key != nil {
					k = rt.toKey(it.key(f))
				}
				if used != nil {
					used[k] = true
				}
				it.set(f, rt.getV(v, k))
			}
			if rest != nil {
				o := rt.Object()
				rt.copyProps(o, v, used)
				rest(f, objValue(o))
			}
		}
	}
	panic("js: unknown pattern")
}

// copyProps copies own enumerable properties, as for object spread.
func (rt *Runtime) copyProps(dst *Object, v Value, skip map[PropKey]bool) {
	if v.IsNullish() {
		return
	}
	src := rt.ToObject(v)
	for _, k := range rt.ownKeys(src) {
		if skip[k] {
			continue
		}
		if p, ok := rt.getOwn(src, k); ok && p.flags&fEnumerable != 0 {
			x := p.v
			if p.flags&fAccessor != 0 {
				x = rt.callGetter(&p, v)
			}
			rt.defineOwn(dst, k, prop{x, fAll})
		}
	}
}

func (c *compiler) storeMember(m *member) func(f *frame, v Value) {
	target := c.reference(m)
	return func(f *frame, v Value) {
		o, k := target(f)
		f.putRef(m, o, k, v)
	}
}

// reference evaluates the object and key of a member expression.
func (c *compiler) reference(m *member) func(f *frame) (Value, PropKey) {
	if s, ok := m.obj.(*superRef); ok {
		// Reads start at the home object's prototype but keep "this".
		this := c.receiverLoad(s.this, func(f *frame) Value { return f.this })
		key := c.key(m)
		return func(f *frame) (Value, PropKey) { return this(f), key(f) }
	}
	obj := c.expr(m.obj)
	if m.key == nil {
		k := strKey(m.name)
		return func(f *frame) (Value, PropKey) { return obj(f), k }
	}
	key := c.expr(m.key)
	return func(f *frame) (Value, PropKey) {
		o := obj(f)
		k := key(f)
		if o.IsNullish() {
			f.nullish(m, o, "set")
		}
		return o, f.rt.toKey(k)
	}
}

func (c *compiler) key(m *member) func(f *frame) PropKey {
	if m.key == nil {
		k := strKey(m.name)
		return func(*frame) PropKey { return k }
	}
	x := c.expr(m.key)
	return func(f *frame) PropKey { return f.rt.toKey(x(f)) }
}

func (f *frame) nullish(m *member, o Value, verb string) {
	f.pos = int(m.at)
	name := m.name
	if name == "" {
		name = describe(m.key)
	}
	f.rt.Throw("TypeError", "Cannot "+map[string]string{"set": "set", "get": "read"}[verb]+" properties of "+f.rt.ToString(o)+
		" ("+map[string]string{"set": "setting", "get": "reading"}[verb]+" '"+name+"')")
}

func (f *frame) putRef(m *member, o Value, k PropKey, v Value) {
	rt := f.rt
	obj := o.Object()
	if obj == nil {
		if o.IsNullish() {
			f.nullish(m, o, "set")
		}
		rt.set(rt.protoOf(o), k, v, o)
		return
	}
	if m.private {
		i := obj.find(k)
		if i < 0 {
			f.pos = int(m.at)
			rt.Throw("TypeError", "Cannot write private member "+k.String()+" to an object whose class did not declare it")
		}
		if p := &obj.vals[i]; p.flags&fAccessor != 0 {
			if p.acc().set == nil {
				rt.Throw("TypeError", "'"+k.String()+"' was defined without a setter")
			}
			rt.call(p.acc().set, o, []Value{v})
		} else if p.flags&fWritable == 0 {
			rt.Throw("TypeError", "Private method '"+k.String()+"' is not writable")
		} else {
			p.v = v
		}
		return
	}
	if !rt.set(obj, k, v, o) && f.code.strict {
		f.pos = int(m.at)
		rt.Throw("TypeError", "Cannot assign to read only property '"+k.String()+"' of object")
	}
}

// describe renders simple expressions for error messages.
func describe(x expr) string {
	switch x := x.(type) {
	case *ident:
		return x.name
	case *thisExpr:
		return "this"
	case *superRef:
		return "(intermediate value)"
	case *paren:
		return describe(x.x)
	case *optChain:
		return describe(x.x)
	case *strLit:
		return x.v
	case *numLit:
		return numberToString(x.v)
	case *member:
		if x.key == nil || x.private {
			return describe(x.obj) + "." + x.name
		}
		return describe(x.obj) + "[...]"
	case *call:
		return describe(x.fn) + "(...)"
	}
	return "(intermediate value)"
}

// ---- expressions

func constant(v Value) ex { return func(*frame) Value { return v } }

func (c *compiler) receiverLoad(u *ref, direct ex) ex {
	if u == nil {
		return direct
	}
	return c.load(u)
}

func (c *compiler) expr(x expr) ex {
	switch x := x.(type) {
	case *numLit:
		return constant(Number(x.v))
	case *strLit:
		return constant(Str(x.v))
	case *constLit:
		return constant(x.v)
	case *paren:
		return c.expr(x.x)
	case *ident:
		if x.name == "undefined" && x.ref.b == nil {
			return constant(Undefined)
		}
		return c.load(x.ref)
	case *thisExpr:
		return c.receiverLoad(x.ref, func(f *frame) Value {
			if f.code.arrow { // an arrow at program level
				return objValue(f.rt.Global)
			}
			return f.this
		})
	case *newTarget:
		return c.receiverLoad(x.ref, func(f *frame) Value {
			if f.newTarget == nil {
				return Undefined
			}
			return objValue(f.newTarget)
		})
	case *regexLit:
		return func(f *frame) Value { return objValue(f.rt.newRegExp(x.src, x.flags)) }
	case *templateLit:
		return c.template(x)
	case *arrayLit:
		return c.array(x)
	case *objectLit:
		return c.object(x)
	case *funcExpr:
		return c.function(x.fn)
	case *classExpr:
		return c.class(x)
	case *unary:
		return c.unary(x)
	case *update:
		return c.update(x)
	case *binary:
		return c.binary(x)
	case *logical:
		a, b := c.expr(x.a), c.expr(x.b)
		switch x.op {
		case "&&":
			return func(f *frame) Value {
				if v := a(f); !v.Truthy() {
					return v
				}
				return b(f)
			}
		case "||":
			return func(f *frame) Value {
				if v := a(f); v.Truthy() {
					return v
				}
				return b(f)
			}
		}
		return func(f *frame) Value {
			if v := a(f); !v.IsNullish() {
				return v
			}
			return b(f)
		}
	case *assign:
		return c.assign(x)
	case *cond:
		t, a, b := c.test(x.test), c.expr(x.a), c.expr(x.b)
		return func(f *frame) Value {
			if t(f) {
				return a(f)
			}
			return b(f)
		}
	case *call:
		return c.call(x)
	case *newExpr:
		return c.new(x)
	case *member:
		return c.member(x)
	case *privateIn:
		return c.expr(x.x)
	case *optChain:
		inner := c.expr(x.x)
		// A short-circuited chain leaves the empty value.
		return func(f *frame) Value {
			if v := inner(f); v.k != kEmpty {
				return v
			}
			return Undefined
		}
	case *seq:
		var list []ex
		for _, e := range x.list {
			list = append(list, c.expr(e))
		}
		return func(f *frame) (v Value) {
			for _, e := range list {
				v = e(f)
			}
			return
		}
	case *yield:
		return c.yield(x)
	case *await:
		v, pos := c.expr(x.x), int(x.at)
		return func(f *frame) Value { p := v(f); f.pos = pos; return f.await(p) }
	}
	panic("js: unknown expression")
}

func (c *compiler) template(x *templateLit) ex {
	var parts []ex
	for _, e := range x.exprs {
		parts = append(parts, c.expr(e))
	}
	if x.tag == nil {
		return func(f *frame) Value {
			var b strBuf
			b.str(x.cooked[0])
			for i, p := range parts {
				b.str(f.rt.ToString(p(f)))
				b.str(x.cooked[i+1])
			}
			return Str(b.String())
		}
	}
	var strs Value // one frozen array per call site
	fn, this := c.callee(x.tag)
	pos := int(x.at)
	return func(f *frame) Value {
		rt := f.rt
		if strs.k == KUndefined {
			var cooked, raw []Value
			for i := range x.cooked {
				v := Str(x.cooked[i])
				if x.bad[i] {
					v = Undefined
				}
				cooked, raw = append(cooked, v), append(raw, Str(x.raw[i]))
			}
			a, r := rt.NewArray(cooked), rt.NewArray(raw)
			a.define(strKey("raw"), prop{objValue(r), 0})
			a.frozen, a.noExt, r.frozen, r.noExt = true, true, true, true
			strs = objValue(a)
		}
		t := Undefined
		if this != nil {
			t = this(f)
		}
		callee := fn(f, t)
		args := []Value{strs}
		for _, p := range parts {
			args = append(args, p(f))
		}
		f.pos = pos
		return f.invoke(callee, t, args, x.tag)
	}
}

func (c *compiler) array(x *arrayLit) ex {
	var items []ex
	spreads := make([]bool, len(x.elems))
	for i, e := range x.elems {
		switch e := e.(type) {
		case nil:
			items = append(items, constant(empty))
		case *spread:
			spreads[i] = true
			items = append(items, c.expr(e.x))
		default:
			items = append(items, c.expr(e))
		}
	}
	return func(f *frame) Value {
		out := make([]Value, 0, len(items))
		for i, it := range items {
			v := it(f)
			if spreads[i] {
				f.rt.iterate(v, func(v Value) bool { out = append(out, v); return true })
			} else {
				out = append(out, v)
			}
		}
		return objValue(f.rt.NewArray(out))
	}
}

func (c *compiler) object(x *objectLit) ex {
	type item struct {
		kind propKind
		k    PropKey
		key  ex
		val  ex
	}
	items := make([]item, len(x.props))
	plain := true
	seen := map[string]bool{}
	for i, d := range x.props {
		it := item{kind: d.kind, k: strKey(d.name)}
		if d.key != nil {
			it.key = c.expr(d.key)
		}
		if d.fn != nil {
			it.val = c.function(d.fn)
		} else {
			it.val = c.expr(d.value)
		}
		_, isIndex := arrayIndex(d.name)
		if d.kind != pInit || d.key != nil || seen[d.name] || isIndex || d.name == "__proto__" {
			plain = false
		}
		seen[d.name] = true
		items[i] = it
	}
	if plain && len(items) < mapThreshold {
		// Share the key list between objects from the same literal.
		keys := make([]PropKey, len(items))
		for i := range items {
			keys[i] = items[i].k
		}
		return func(f *frame) Value {
			o := f.rt.Object()
			o.vals = make([]prop, len(items))
			for i := range items {
				o.vals[i] = prop{items[i].val(f), fAll}
			}
			o.keys = keys[:len(keys):len(keys)]
			return objValue(o)
		}
	}
	return func(f *frame) Value {
		rt := f.rt
		o := rt.Object()
		for i := range items {
			it := &items[i]
			k := it.k
			if it.key != nil {
				k = rt.toKey(it.key(f))
			}
			v := it.val(f)
			switch it.kind {
			case pSpread:
				rt.copyProps(o, v, nil)
			case pInit:
				if k.s == "__proto__" && k.sym == nil && it.key == nil && !x.props[i].short {
					if v.k == KObject || v.k == KNull {
						o.proto = v.Object()
					}
					continue
				}
				rt.defineOwn(o, k, prop{v, fAll})
			default:
				rt.defineMethod(o, k, v.Object(), it.kind, fAll)
			}
		}
		return objValue(o)
	}
}

// defineMethod installs a method or accessor and gives it its home object.
func (rt *Runtime) defineMethod(o *Object, k PropKey, fn *Object, kind propKind, flags propFlags) {
	fn.fn.home = o
	if fn.fn.name == "" || fn.fn.name == "get " || fn.fn.name == "set " {
		n := k.s
		if k.sym != nil {
			n = "[" + k.sym.desc + "]"
		}
		fn.fn.name += n
	}
	rt.defineOwn(o, k, methodProp(o, k, fn, kind, flags))
}

func methodProp(o *Object, k PropKey, fn *Object, kind propKind, flags propFlags) prop {
	if kind == pMethod {
		return prop{objValue(fn), flags}
	}
	a := &accessor{}
	if i := o.find(k); i >= 0 && o.vals[i].flags&fAccessor != 0 {
		*a = *o.vals[i].acc()
	}
	if kind == pGet {
		a.get = fn
	} else {
		a.set = fn
	}
	return prop{accValue(a), flags&^fWritable | fAccessor}
}

func (c *compiler) class(x *classExpr) ex {
	var super ex
	if x.super != nil {
		super = c.expr(x.super)
	}
	ctor := c.compileFunc(x.ctor)
	type item struct {
		*propDef
		k   PropKey
		key ex
		fn  *code
	}
	var items []item
	private := map[string]PropKey{}
	for _, m := range x.members {
		it := item{propDef: m, k: strKey(m.name)}
		if m.private {
			k, ok := private[m.name]
			if !ok {
				k = x.privateKey(m.name)
				private[m.name] = k
			}
			it.k = k
		}
		if m.key != nil {
			it.key = c.expr(m.key)
		}
		if m.fn != nil {
			it.fn = c.compileFunc(m.fn)
		}
		items = append(items, it)
	}
	var setName func(*frame, Value)
	if x.ref != nil {
		setName = c.store(x.ref, true)
	}
	tdz := x.scope.tdz()
	return func(f *frame) Value {
		rt := f.rt
		saved := f.scope
		x.scope.enter(f)
		if tdz != nil {
			tdz(f)
		}
		protoParent, ctorParent := rt.protos.Object, rt.protos.Function
		if super != nil {
			s := super(f)
			f.pos = int(x.at)
			switch o := s.Object(); {
			case s.k == KNull:
				protoParent = nil
			case o == nil || !o.constructor():
				rt.Throw("TypeError", "Class extends value "+rt.inspectShort(s)+" is not a constructor or null")
			default:
				ctorParent = o
				pp := rt.get(o, strKey("prototype"), s)
				if pp.k != KObject && pp.k != KNull {
					rt.Throw("TypeError", "Class extends value does not have valid prototype property")
				}
				protoParent = pp.Object()
			}
		}
		cls := rt.closure(ctor, f.scope)
		cls.proto = ctorParent
		proto := rt.NewObject(protoParent)
		cls.fn.home = proto
		rt.materialize(cls)
		cls.define(strKey("prototype"), prop{objValue(proto), 0})
		proto.define(strKey("constructor"), prop{objValue(cls), fHidden})
		type static struct {
			field
			block bool
		}
		var statics []static
		methods := rt.NewObject(nil) // collects private accessor pairs
		for i := range items {
			it := &items[i]
			k := it.k
			if it.key != nil {
				k = rt.toKey(it.key(f))
			}
			home := proto
			if it.static {
				home = cls
			}
			var fn *Object
			if it.fn != nil {
				fn = rt.closure(it.fn, f.scope)
				fn.fn.home = home
			}
			switch it.kind {
			case pField:
				if it.static {
					statics = append(statics, static{field: field{key: k, init: fn}})
				} else {
					cls.fn.fields = append(cls.fn.fields, field{key: k, init: fn})
				}
			case pStaticBlock:
				statics = append(statics, static{field{init: fn}, true})
			default:
				if !it.private {
					rt.defineMethod(home, k, fn, it.kind, fHidden)
					break
				}
				if it.static {
					cls.define(k, methodProp(cls, k, fn, it.kind, 0))
					break
				}
				p := methodProp(methods, k, fn, it.kind, 0)
				first := methods.find(k) < 0
				methods.define(k, p)
				if first { // private methods exist before any field runs
					cls.fn.fields = append([]field{{key: k}}, cls.fn.fields...)
				}
			}
		}
		for i := range cls.fn.fields {
			fd := &cls.fn.fields[i]
			if j := methods.find(fd.key); j >= 0 {
				fd.method = &methods.vals[j]
			}
		}
		if setName != nil {
			setName(f, objValue(cls))
		}
		this := objValue(cls)
		for _, s := range statics {
			v := Undefined
			if s.init != nil {
				v = rt.call(s.init, this, nil)
			}
			if !s.block {
				cls.define(s.key, prop{v, fAll})
			}
		}
		f.scope = saved
		return this
	}
}

func (x *classExpr) privateKey(name string) PropKey { return symKey(x.privates[name]) }

func (c *compiler) unary(x *unary) ex {
	switch x.op {
	case "typeof":
		if id, ok := x.x.(*ident); ok && id.ref.b == nil {
			return func(f *frame) Value {
				v, _ := f.rt.loadGlobal(id.ref)
				return Str(typeOf(v))
			}
		}
		v := c.expr(x.x)
		return func(f *frame) Value { return Str(typeOf(v(f))) }
	case "delete":
		t := x.x
		if h, ok := t.(*paren); ok {
			t = h.x
		}
		chain := false
		if o, ok := t.(*optChain); ok {
			t, chain = o.x, true
		}
		m, ok := t.(*member)
		if !ok {
			v := c.expr(x.x)
			_, isIdent := t.(*ident)
			return func(f *frame) Value { v(f); return Bool(!isIdent) }
		}
		obj, key := c.expr(m.obj), c.key(m)
		return func(f *frame) Value {
			o := obj(f)
			if o.k == kEmpty || (chain || m.optional) && o.IsNullish() {
				return True
			}
			k := key(f)
			if o.IsNullish() {
				f.nullish(m, o, "get")
			}
			ok := f.rt.deleteProp(f.rt.ToObject(o), k)
			if !ok && f.code.strict {
				f.pos = int(x.at)
				f.rt.Throw("TypeError", "Cannot delete property '"+k.String()+"'")
			}
			return Bool(ok)
		}
	case "!":
		t := c.test(x.x)
		return func(f *frame) Value { return Bool(!t(f)) }
	}
	v := c.expr(x.x)
	switch x.op {
	case "-":
		return func(f *frame) Value { return Number(-f.rt.ToNumber(v(f))) }
	case "+":
		return func(f *frame) Value { return Number(f.rt.ToNumber(v(f))) }
	case "~":
		return func(f *frame) Value { return Number(float64(^f.rt.toInt32(v(f)))) }
	}
	return func(f *frame) Value { v(f); return Undefined } // void
}

func (c *compiler) update(x *update) ex {
	d := 1.0
	if x.op == "--" {
		d = -1
	}
	if id, ok := x.x.(*ident); ok {
		if b := id.ref.b; b != nil && !b.captured && !id.ref.check && b.kind != bConst && b.kind != bSelf {
			i := b.idx
			return func(f *frame) Value {
				p := &f.regs[i]
				if p.k != KNumber {
					n := f.rt.ToNumber(*p)
					*p = Number(n)
				}
				old := *p
				p.n += d
				if x.prefix {
					return *p
				}
				return old
			}
		}
		get, set := c.load(id.ref), c.store(id.ref, false)
		return func(f *frame) Value {
			old := f.rt.ToNumber(get(f))
			set(f, Number(old+d))
			if x.prefix {
				return Number(old + d)
			}
			return Number(old)
		}
	}
	m := x.x.(*member)
	target, load := c.reference(m), c.loadRef(m)
	return func(f *frame) Value {
		o, k := target(f)
		old := f.rt.ToNumber(load(f, o, k))
		f.putRef(m, o, k, Number(old+d))
		if x.prefix {
			return Number(old + d)
		}
		return Number(old)
	}
}

// loadRef reads through an already evaluated reference.
func (c *compiler) loadRef(m *member) func(f *frame, o Value, k PropKey) Value {
	if s, ok := m.obj.(*superRef); ok {
		home := c.superHome(s)
		return func(f *frame, o Value, k PropKey) Value { return f.rt.get(home(f), k, o) }
	}
	if m.private {
		return func(f *frame, o Value, k PropKey) Value { return f.getPrivate(m, o, k) }
	}
	return func(f *frame, o Value, k PropKey) Value {
		if o.IsNullish() {
			f.nullish(m, o, "get")
		}
		return f.rt.getV(o, k)
	}
}

func (f *frame) getPrivate(m *member, v Value, k PropKey) Value {
	if o := v.Object(); o != nil {
		if i := o.find(k); i >= 0 {
			p := &o.vals[i]
			if p.flags&fAccessor == 0 {
				return p.v
			}
			if p.acc().get == nil {
				f.rt.Throw("TypeError", "'"+k.String()+"' was defined without a getter")
			}
			return f.rt.call(p.acc().get, v, nil)
		}
	}
	f.pos = int(m.at)
	f.rt.Throw("TypeError", "Cannot read private member "+k.String()+" from an object whose class did not declare it")
	return Undefined
}

// superHome returns the object at which super property lookup starts.
func (c *compiler) superHome(s *superRef) func(f *frame) *Object {
	fn := c.receiverLoad(s.fn, func(f *frame) Value { return objValue(f.callee) })
	return func(f *frame) *Object {
		h := fn(f).Object().fn.home
		if h == nil {
			f.rt.Throw("SyntaxError", "'super' keyword unexpected here")
		}
		return h.proto
	}
}

func (c *compiler) assign(x *assign) ex {
	if x.op == "=" {
		v := c.expr(x.v)
		switch t := x.to.(type) {
		case *ident:
			if b := t.ref.b; b != nil && !b.captured && !t.ref.check && b.kind != bConst && b.kind != bSelf {
				i := b.idx
				return func(f *frame) Value { r := v(f); f.regs[i] = r; return r }
			}
		case *member:
			if _, sup := t.obj.(*superRef); !sup && !t.private {
				return c.assignMember(t, v)
			}
			target := c.reference(t)
			return func(f *frame) Value {
				o, k := target(f)
				r := v(f)
				f.putRef(t, o, k, r)
				return r
			}
		}
		set := c.bind(x.to, false)
		return func(f *frame) Value { r := v(f); set(f, r); return r }
	}
	v := c.expr(x.v)
	op := x.op[:len(x.op)-1]
	var get ex
	var set func(*frame, Value)
	if id, ok := x.to.(*ident); ok {
		get, set = c.load(id.ref), c.store(id.ref, false)
	} else {
		m := x.to.(*member)
		target, load := c.reference(m), c.loadRef(m)
		pos := int(x.at)
		if op == "&&" || op == "||" || op == "??" {
			return func(f *frame) Value {
				o, k := target(f)
				old := load(f, o, k)
				if skipLogical(op, old) {
					return old
				}
				r := v(f)
				f.putRef(m, o, k, r)
				return r
			}
		}
		fn := binaryOp(op)
		return func(f *frame) Value {
			o, k := target(f)
			old := load(f, o, k)
			r := v(f)
			f.pos = pos
			r = fn(f.rt, old, r)
			f.putRef(m, o, k, r)
			return r
		}
	}
	if op == "&&" || op == "||" || op == "??" {
		return func(f *frame) Value {
			old := get(f)
			if skipLogical(op, old) {
				return old
			}
			r := v(f)
			set(f, r)
			return r
		}
	}
	fn := binaryOp(op)
	return func(f *frame) Value {
		old := get(f)
		r := fn(f.rt, old, v(f))
		set(f, r)
		return r
	}
}

func skipLogical(op string, v Value) bool {
	switch op {
	case "&&":
		return !v.Truthy()
	case "||":
		return v.Truthy()
	}
	return !v.IsNullish()
}

func (c *compiler) assignMember(m *member, v ex) ex {
	obj := c.expr(m.obj)
	if m.key == nil {
		k := strKey(m.name)
		slot := 0
		return func(f *frame) Value {
			o := obj(f)
			r := v(f)
			if t := o.Object(); t != nil {
				if i := slot; i < len(t.keys) && t.keys[i].s == k.s && t.keys[i].sym == nil && t.ex == nil && t.proxy == nil {
					if p := &t.vals[i]; p.flags&(fAccessor|fWritable) == fWritable {
						p.v = r
						return r
					}
				}
				f.putRef(m, o, k, r)
				if t.idx == nil || len(t.keys) < 64 {
					if i := t.find(k); i >= 0 {
						slot = i
					}
				}
				return r
			}
			f.putRef(m, o, k, r)
			return r
		}
	}
	key := c.expr(m.key)
	return func(f *frame) Value {
		o := obj(f)
		k := key(f)
		r := v(f)
		if t := o.Object(); t != nil && k.k == KNumber && k.n >= 0 {
			if i := int(k.n); float64(i) == k.n {
				if t.isArr {
					if i < len(t.arr) && !t.frozen && !t.noExt {
						t.arr[i] = r
						return r
					}
					if f.rt.setIndex(t, i, r) || !f.code.strict {
						return r
					}
				} else if ta, ok := t.data.(*typedArray); ok {
					ta.set(f.rt, i, r)
					return r
				}
			}
		}
		if o.IsNullish() {
			f.nullish(m, o, "set")
		}
		f.putRef(m, o, f.rt.toKey(k), r)
		return r
	}
}

func (c *compiler) member(m *member) ex {
	if s, ok := m.obj.(*superRef); ok {
		home, key := c.superHome(s), c.key(m)
		this := c.receiverLoad(s.this, func(f *frame) Value { return f.this })
		return func(f *frame) Value { return f.rt.get(home(f), key(f), this(f)) }
	}
	obj := c.expr(m.obj)
	get := c.getter(m)
	return func(f *frame) Value {
		o := obj(f)
		if o.k == kEmpty || m.optional && o.IsNullish() {
			return empty
		}
		return get(f, o)
	}
}

// getter reads the member from an evaluated object.
func (c *compiler) getter(m *member) func(f *frame, o Value) Value {
	if m.private {
		k := symKey(m.key.(*constLit).v.sym())
		return func(f *frame, o Value) Value { return f.getPrivate(m, o, k) }
	}
	if m.key == nil {
		k := strKey(m.name)
		slot := 0
		return func(f *frame, o Value) Value {
			if t := o.Object(); t != nil {
				if i := slot; i < len(t.keys) && t.keys[i].s == k.s && t.keys[i].sym == nil && t.ex == nil {
					if p := &t.vals[i]; p.flags&fAccessor == 0 {
						return p.v
					}
				} else if t.isArr && k.s == "length" {
					return Int(len(t.arr))
				} else if t.ex == nil && t.proxy == nil && !t.lazy {
					if i := t.find(k); i >= 0 {
						slot = i
					}
				}
			} else if o.IsNullish() {
				f.nullish(m, o, "get")
			}
			return f.rt.getV(o, k)
		}
	}
	key := c.expr(m.key)
	return func(f *frame, o Value) Value {
		k := key(f)
		if k.k == KNumber && k.n >= 0 {
			if i := int(k.n); float64(i) == k.n {
				if t := o.Object(); t != nil {
					if i < len(t.arr) {
						if v := t.arr[i]; v.k != kEmpty {
							return v
						}
					} else if ta, ok := t.data.(*typedArray); ok {
						return ta.get(i)
					}
				} else if o.k == KString {
					if u, ok := f.rt.unitAt(o.str(), i); ok {
						return unitStr(u)
					}
					return Undefined
				}
			}
		}
		if o.IsNullish() {
			f.nullish(m, o, "get")
		}
		return f.rt.getV(o, f.rt.toKey(k))
	}
}

// callee compiles the function part of a call. this is nil for plain calls;
// otherwise it is evaluated first and its result passed to fn.
func (c *compiler) callee(x expr) (fn func(f *frame, this Value) Value, this ex) {
	inner := x
	chain := false
	if h, ok := inner.(*paren); ok {
		inner = h.x
		if o, ok := inner.(*optChain); ok { // (a?.b)() keeps its receiver
			inner, chain = o.x, true
		}
	}
	m, ok := inner.(*member)
	if !ok {
		e := c.expr(x)
		return func(f *frame, _ Value) Value { return e(f) }, nil
	}
	if s, ok := m.obj.(*superRef); ok {
		home, key := c.superHome(s), c.key(m)
		return func(f *frame, t Value) Value { return f.rt.get(home(f), key(f), t) },
			c.receiverLoad(s.this, func(f *frame) Value { return f.this })
	}
	get := c.getter(m)
	return func(f *frame, o Value) Value {
		if o.k == kEmpty || m.optional && o.IsNullish() {
			if chain {
				return Undefined
			}
			return empty
		}
		return get(f, o)
	}, c.expr(m.obj)
}

func (f *frame) invoke(fn, this Value, args []Value, x expr) Value {
	if o := fn.Object(); o != nil && (o.fn != nil || o.callable()) {
		return f.rt.call(o, this, args)
	}
	f.rt.Throw("TypeError", describe(x)+" is not a function")
	return Undefined
}

// args compiles an argument list. The returned function evaluates into the
// value stack; the caller releases it with free(mark).
func (c *compiler) args(list []expr) func(f *frame) (args []Value, mark int) {
	xs := make([]ex, len(list))
	spreads := make([]bool, len(list))
	any := false
	for i, a := range list {
		if s, ok := a.(*spread); ok {
			spreads[i], any = true, true
			xs[i] = c.expr(s.x)
		} else {
			xs[i] = c.expr(a)
		}
	}
	if any {
		return func(f *frame) ([]Value, int) {
			var out []Value
			for i, x := range xs {
				v := x(f)
				if spreads[i] {
					f.rt.iterate(v, func(v Value) bool { out = append(out, v); return true })
				} else {
					out = append(out, v)
				}
			}
			return out, f.rt.sp
		}
	}
	n := len(xs)
	return func(f *frame) ([]Value, int) {
		var a []Value
		mark := f.rt.sp
		if f.co == nil {
			a, mark = f.rt.alloc(n)
		} else {
			// The stack is shared, so nothing may live there across a yield.
			a = make([]Value, n)
		}
		for i, x := range xs {
			a[i] = x(f)
		}
		return a, mark
	}
}

func (c *compiler) call(x *call) ex {
	args := c.args(x.args)
	pos := int(x.at)
	if s, ok := x.fn.(*superRef); ok {
		callee := c.receiverLoad(s.fn, func(f *frame) Value { return objValue(f.callee) })
		nt := c.receiverLoad(s.nt, func(f *frame) Value { return objValue(f.newTarget) })
		if s.this == nil {
			return func(f *frame) Value {
				f.rt.Throw("SyntaxError", "'super' keyword unexpected here")
				return Undefined
			}
		}
		get, set := c.load(&ref{name: "%this", b: s.this.b, scope: s.this.scope}), c.store(s.this, true)
		return func(f *frame) Value {
			rt := f.rt
			cls := callee(f).Object()
			parent := cls.proto
			if parent == nil || !parent.constructor() {
				rt.Throw("TypeError", "Super constructor is not a constructor")
			}
			a, mark := args(f)
			f.pos = pos
			v := rt.construct(parent, a, nt(f).Object())
			rt.free(mark)
			if get(f).k != kEmpty {
				rt.Throw("ReferenceError", "Super constructor may only be called once")
			}
			set(f, v)
			if cls.fn.fields != nil {
				rt.initFields(cls, v)
			}
			return v
		}
	}
	fn, this := c.callee(x.fn)
	return func(f *frame) Value {
		t := Undefined
		if this != nil {
			t = this(f)
		}
		callee := fn(f, t)
		if callee.k == kEmpty || x.optional && callee.IsNullish() {
			return empty
		}
		a, mark := args(f)
		f.pos = pos
		v := f.invoke(callee, t, a, x.fn)
		f.rt.free(mark)
		return v
	}
}

func (c *compiler) new(x *newExpr) ex {
	fn, args, pos := c.expr(x.fn), c.args(x.args), int(x.at)
	return func(f *frame) Value {
		callee := fn(f)
		a, mark := args(f)
		f.pos = pos
		o := callee.Object()
		if o == nil || !o.constructor() {
			f.rt.Throw("TypeError", describe(x.fn)+" is not a constructor")
		}
		v := f.rt.construct(o, a, o)
		f.rt.free(mark)
		return v
	}
}

// ---- operators

func (c *compiler) test(x expr) func(f *frame) bool {
	switch x := x.(type) {
	case *paren:
		return c.test(x.x)
	case *unary:
		if x.op == "!" {
			t := c.test(x.x)
			return func(f *frame) bool { return !t(f) }
		}
	case *logical:
		if x.op != "??" {
			a, b := c.test(x.a), c.test(x.b)
			if x.op == "&&" {
				return func(f *frame) bool { return a(f) && b(f) }
			}
			return func(f *frame) bool { return a(f) || b(f) }
		}
	case *binary:
		switch x.op {
		case "<", ">", "<=", ">=", "===", "!==", "==", "!=":
			return c.compare(x)
		}
	}
	v := c.expr(x)
	return func(f *frame) bool { return v(f).Truthy() }
}

func (c *compiler) compare(x *binary) func(f *frame) bool {
	a, b := c.expr(x.a), c.expr(x.b)
	switch x.op {
	case "<":
		return func(f *frame) bool {
			l, r := a(f), b(f)
			if l.k == KNumber && r.k == KNumber {
				return l.n < r.n
			}
			return f.rt.less(l, r, false, false)
		}
	case ">":
		return func(f *frame) bool {
			l, r := a(f), b(f)
			if l.k == KNumber && r.k == KNumber {
				return l.n > r.n
			}
			return f.rt.less(r, l, true, false)
		}
	case "<=":
		return func(f *frame) bool {
			l, r := a(f), b(f)
			if l.k == KNumber && r.k == KNumber {
				return l.n <= r.n
			}
			return f.rt.less(r, l, true, true)
		}
	case ">=":
		return func(f *frame) bool {
			l, r := a(f), b(f)
			if l.k == KNumber && r.k == KNumber {
				return l.n >= r.n
			}
			return f.rt.less(l, r, false, true)
		}
	case "===":
		return func(f *frame) bool { l := a(f); return strictEquals(l, b(f)) }
	case "!==":
		return func(f *frame) bool { l := a(f); return !strictEquals(l, b(f)) }
	case "==":
		return func(f *frame) bool { l := a(f); return f.rt.looseEquals(l, b(f)) }
	}
	return func(f *frame) bool { l := a(f); return !f.rt.looseEquals(l, b(f)) }
}

// less computes a < b. swapped says that b was evaluated first in source
// order; negate returns !(a < b), with NaN still giving false.
func (rt *Runtime) less(a, b Value, swapped, negate bool) bool {
	if swapped {
		b = rt.toPrimitive(b, "number")
		a = rt.toPrimitive(a, "number")
	} else {
		a = rt.toPrimitive(a, "number")
		b = rt.toPrimitive(b, "number")
	}
	if a.k == KString && b.k == KString {
		return compareStrings(a.str(), b.str()) < 0 != negate
	}
	x, y := rt.ToNumber(a), rt.ToNumber(b)
	if x != x || y != y {
		return false
	}
	return x < y != negate
}

// compareStrings orders by UTF-16 code units.
func compareStrings(a, b string) int {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	if i == len(a) || i == len(b) || a[i] < 0xee && b[i] < 0xee {
		return strings.Compare(a, b)
	}
	// UTF-8 order differs from UTF-16 order above the surrogate range.
	u, v := toUTF16(a), toUTF16(b)
	for i := 0; i < len(u) && i < len(v); i++ {
		if u[i] != v[i] {
			return int(u[i]) - int(v[i])
		}
	}
	return len(u) - len(v)
}

func (c *compiler) binary(x *binary) ex {
	switch x.op {
	case "<", ">", "<=", ">=", "===", "!==", "==", "!=":
		t := c.compare(x)
		return func(f *frame) Value { return Bool(t(f)) }
	}
	a, b := c.expr(x.a), c.expr(x.b)
	if n, ok := x.b.(*numLit); ok {
		k := n.v
		switch x.op {
		case "+":
			kv := Number(k)
			return func(f *frame) Value {
				l := a(f)
				if l.k == KNumber {
					return Number(l.n + k)
				}
				return f.rt.add(l, kv)
			}
		case "-":
			return func(f *frame) Value {
				l := a(f)
				if l.k == KNumber {
					return Number(l.n - k)
				}
				return Number(f.rt.ToNumber(l) - k)
			}
		}
	}
	switch x.op {
	case "+":
		return func(f *frame) Value {
			l, r := a(f), b(f)
			if l.k == KNumber && r.k == KNumber {
				return Number(l.n + r.n)
			}
			return f.rt.add(l, r)
		}
	case "-":
		return func(f *frame) Value {
			l, r := a(f), b(f)
			if l.k == KNumber && r.k == KNumber {
				return Number(l.n - r.n)
			}
			n := f.rt.ToNumber(l)
			return Number(n - f.rt.ToNumber(r))
		}
	case "*":
		return func(f *frame) Value {
			l, r := a(f), b(f)
			if l.k == KNumber && r.k == KNumber {
				return Number(l.n * r.n)
			}
			n := f.rt.ToNumber(l)
			return Number(n * f.rt.ToNumber(r))
		}
	}
	op, pos := binaryOp(x.op), int(x.at)
	return func(f *frame) Value {
		l := a(f)
		r := b(f)
		f.pos = pos
		return op(f.rt, l, r)
	}
}

func (rt *Runtime) add(a, b Value) Value {
	if a.k == KString && b.k == KString {
		return Str(concat(a.str(), b.str()))
	}
	a, b = rt.toPrimitive(a, "default"), rt.toPrimitive(b, "default")
	if a.k == KString || b.k == KString {
		return Str(concat(rt.ToString(a), rt.ToString(b)))
	}
	x := rt.ToNumber(a)
	return Number(x + rt.ToNumber(b))
}

func binaryOp(op string) func(rt *Runtime, a, b Value) Value {
	num := func(g func(x, y float64) float64) func(rt *Runtime, a, b Value) Value {
		return func(rt *Runtime, a, b Value) Value {
			x := rt.ToNumber(a)
			return Number(g(x, rt.ToNumber(b)))
		}
	}
	i32 := func(g func(x, y int32) int32) func(rt *Runtime, a, b Value) Value {
		return func(rt *Runtime, a, b Value) Value {
			x := rt.toInt32(a)
			return Number(float64(g(x, rt.toInt32(b))))
		}
	}
	switch op {
	case "+":
		return (*Runtime).add
	case "-":
		return num(func(x, y float64) float64 { return x - y })
	case "*":
		return num(func(x, y float64) float64 { return x * y })
	case "/":
		return num(func(x, y float64) float64 { return x / y })
	case "%":
		return num(jsMod)
	case "**":
		return num(jsPow)
	case "&":
		return i32(func(x, y int32) int32 { return x & y })
	case "|":
		return i32(func(x, y int32) int32 { return x | y })
	case "^":
		return i32(func(x, y int32) int32 { return x ^ y })
	case "<<":
		return i32(func(x, y int32) int32 { return x << (uint32(y) & 31) })
	case ">>":
		return i32(func(x, y int32) int32 { return x >> (uint32(y) & 31) })
	case ">>>":
		return func(rt *Runtime, a, b Value) Value {
			x := uint32(rt.toInt32(a))
			return Number(float64(x >> (uint32(rt.toInt32(b)) & 31)))
		}
	case "in":
		return func(rt *Runtime, a, b Value) Value {
			o := b.Object()
			if o == nil {
				rt.Throw("TypeError", "Cannot use 'in' operator to search for a key in "+rt.ToString(b))
			}
			k := rt.toKey(a)
			if k.sym != nil && k.sym.private {
				return Bool(o.find(k) >= 0)
			}
			return Bool(rt.hasProp(o, k))
		}
	case "instanceof":
		return func(rt *Runtime, a, b Value) Value { return Bool(rt.InstanceOf(a, b)) }
	}
	panic("js: unknown operator " + op)
}

func jsMod(x, y float64) float64 {
	if x >= 0 && y > 0 && x <= 1<<53 && y <= 1<<53 {
		if a, b := int64(x), int64(y); float64(a) == x && float64(b) == y {
			return float64(a % b)
		}
	}
	return math.Mod(x, y)
}

func jsPow(x, y float64) float64 {
	if y != y || (x == 1 || x == -1) && math.IsInf(y, 0) {
		return math.NaN()
	}
	return math.Pow(x, y)
}

// InstanceOf implements the instanceof operator.
func (rt *Runtime) InstanceOf(v, cls Value) bool {
	c := cls.Object()
	if c == nil {
		rt.Throw("TypeError", "Right-hand side of 'instanceof' is not callable")
	}
	if h := rt.get(c, symKey(symHasInstance), cls); !h.IsNullish() && h.Object() != rt.hasInstance {
		return rt.Call(h, cls, v).Truthy()
	}
	if !c.callable() {
		rt.Throw("TypeError", "Right-hand side of 'instanceof' is not callable")
	}
	for c.fn != nil && c.fn.bound != nil {
		c = c.fn.bound.target
	}
	o := v.Object()
	if o == nil {
		return false
	}
	p := rt.get(c, strKey("prototype"), cls).Object()
	for o = rt.getProto(o); o != nil; o = rt.getProto(o) {
		if o == p {
			return true
		}
	}
	return false
}
