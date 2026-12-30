package js

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

func ptr(o *Object) unsafe.Pointer { return unsafe.Pointer(o) }
func accValue(a *accessor) Value   { return Value{p: unsafe.Pointer(a)} }
func isSameData(a, b string) bool {
	return len(a) == len(b) && unsafe.StringData(a) == unsafe.StringData(b)
}

// NativeFunc implements a function in Go. args is only valid during the call.
type NativeFunc func(rt *Runtime, this Value, args []Value) Value

// CtorFunc implements construction; newTarget supplies the prototype.
type CtorFunc func(rt *Runtime, args []Value, newTarget *Object) Value

type funcData struct {
	name    string
	n       int
	native  NativeFunc
	ctor    CtorFunc
	code    *code
	env     *Scope
	home    *Object // object that super property access starts from
	fields  []field // class instance fields
	bound   *boundData
	noProto bool
}

type field struct {
	key  PropKey
	init *Object // function computing the value, or nil
	// method is set for private methods and accessors.
	method *prop
}

type boundData struct {
	target *Object
	this   Value
	args   []Value
}

// Scope holds the captured variables of one activation or block.
type Scope struct {
	vars   []Value
	parent *Scope
}

// frame is the activation record of compiled code.
type frame struct {
	rt        *Runtime
	regs      []Value
	scope     *Scope
	this      Value
	callee    *Object
	newTarget *Object
	args      []Value
	ret       Value
	label     string
	co        *coroutine
	pos       int
	code      *code
	caller    *frame
}

// Throw is the panic value that carries a JavaScript exception.
type Throw struct{ Value Value }

type interrupted struct{ reason string }

type globalCell struct {
	v     Value
	konst bool
}

type protos struct {
	Object, Function, Array, String, Number, Boolean, Symbol, Error, RegExp, Date, Promise,
	Map, Set, WeakMap, WeakSet, Iterator, ArrayIterator, Generator, AsyncGenerator, AsyncIterator, ArrayBuffer *Object
	errors map[string]*Object
}

// Runtime is an isolated JavaScript world. It is not safe for concurrent use,
// except for Interrupt.
type Runtime struct {
	Global *Object
	protos protos
	lex    map[string]*globalCell

	stack  []Value
	sp     int
	frames []*frame
	depth  int
	cur    *frame

	interrupt atomic.Int32
	reason    atomic.Value

	jobs []func()

	// OnUnhandledRejection receives reasons of rejected promises that have no
	// handler once the job queue is empty.
	OnUnhandledRejection func(reason Value)
	unhandled            []*promise

	arrayValues *Object // the original Array.prototype.values
	hasInstance *Object // the original Function.prototype[Symbol.hasInstance]
	symbols     map[string]*Symbol

	// Cached analysis of the last long string that was indexed.
	strKey   string
	strASCII bool
	strUnits []uint16
	strN     int

	deadMu sync.Mutex
	dead   []func() // abandoned coroutines to stop
	rng    uint64
}

const maxDepth = 6000

// New creates a runtime with the standard built-ins.
func New() *Runtime {
	rt := &Runtime{stack: make([]Value, 1<<14), lex: map[string]*globalCell{}, symbols: map[string]*Symbol{}}
	rt.initBuiltins()
	return rt
}

// ---- errors

// NewError creates an error object of the named type.
func (rt *Runtime) NewError(typ, msg string) *Object {
	proto := rt.protos.errors[typ]
	if proto == nil {
		proto = rt.protos.Error
	}
	e := rt.NewObject(proto)
	e.class = "Error"
	e.define(strKey("message"), prop{Str(msg), fHidden})
	rt.captureStack(e, typ+": "+msg)
	return e
}

func (rt *Runtime) captureStack(e *Object, head string) {
	var b strings.Builder
	b.WriteString(head)
	n := 0
	for f := rt.cur; f != nil && n < 12; f = f.caller {
		if f.code == nil {
			continue
		}
		n++
		line, col := f.code.src.position(f.pos)
		name := f.code.name
		if name == "" {
			name = "<anonymous>"
		}
		fmt.Fprintf(&b, "\n    at %s (%s:%d:%d)", name, f.code.src.file, line, col)
	}
	e.define(strKey("stack"), prop{Str(b.String()), fHidden})
}

// Throw raises a JavaScript exception of the named error type.
func (rt *Runtime) Throw(typ, msg string) {
	panic(&Throw{objValue(rt.NewError(typ, msg))})
}

// ThrowValue raises an arbitrary value.
func (rt *Runtime) ThrowValue(v Value) { panic(&Throw{v}) }

// Error is a JavaScript exception that escaped to Go.
type Error struct {
	Value Value
	Text  string
}

func (e *Error) Error() string { return e.Text }

// ErrInterrupted is returned when Interrupt stopped a script.
type ErrInterrupted struct{ Reason string }

func (e *ErrInterrupted) Error() string { return "script interrupted: " + e.Reason }

// Describe formats a value for diagnostics; errors include their stack.
func (rt *Runtime) Describe(v Value) (s string) {
	defer func() {
		if r := recover(); r != nil {
			s = "[object]"
		}
	}()
	if o := v.Object(); o != nil && o.class == "Error" {
		if st := o.Get(rt, "stack"); st.k == KString {
			// The message may have been changed after creation.
			head := rt.ToString(v)
			if i := strings.Index(st.str(), "\n    at "); i >= 0 {
				return head + st.str()[i:]
			}
			return head
		}
	}
	return rt.ToString(v)
}

type stackMark struct {
	sp, depth int
	cur       *frame
}

func (rt *Runtime) mark() stackMark { return stackMark{rt.sp, rt.depth, rt.cur} }
func (rt *Runtime) unwind(m stackMark) {
	if rt.sp > m.sp {
		clear(rt.stack[m.sp:rt.sp])
	}
	rt.sp, rt.depth, rt.cur = m.sp, m.depth, m.cur
}

// Try runs f, converting an escaping exception into an error.
func (rt *Runtime) Try(f func()) (err error) {
	m := rt.mark()
	defer func() {
		switch r := recover().(type) {
		case nil:
		case *Throw:
			rt.unwind(m)
			err = &Error{r.Value, rt.Describe(r.Value)}
		case *interrupted:
			rt.unwind(m)
			rt.interrupt.Store(0)
			err = &ErrInterrupted{r.reason}
		default:
			panic(r)
		}
	}()
	f()
	return nil
}

// catch runs f and returns the exception it threw, if any.
func (rt *Runtime) catch(f func()) (t *Throw) {
	m := rt.mark()
	defer func() {
		if r := recover(); r != nil {
			th, ok := r.(*Throw)
			if !ok {
				panic(r)
			}
			rt.unwind(m)
			t = th
		}
	}()
	f()
	return nil
}

// Interrupt stops the running script as soon as it reaches a loop or call.
// It may be called from any goroutine.
func (rt *Runtime) Interrupt(reason string) {
	rt.reason.Store(reason)
	rt.interrupt.Store(1)
}

// ClearInterrupt cancels an interrupt that has not taken effect.
func (rt *Runtime) ClearInterrupt() { rt.interrupt.Store(0) }

func (rt *Runtime) checkInterrupt() {
	if rt.interrupt.Load() != 0 {
		s, _ := rt.reason.Load().(string)
		panic(&interrupted{s})
	}
}

// ---- calls

// Call invokes a function value.
func (rt *Runtime) Call(fn, this Value, args ...Value) Value {
	o := fn.Object()
	if o == nil || !o.callable() {
		rt.Throw("TypeError", rt.inspectShort(fn)+" is not a function")
	}
	return rt.call(o, this, args)
}

func (rt *Runtime) inspectShort(v Value) string {
	switch v.k {
	case KString:
		return `"` + v.str() + `"`
	case KObject:
		if v.Object().callable() {
			return "function"
		}
		return "#<" + v.Object().class + ">"
	case KSymbol:
		return symKey(v.sym()).String()
	}
	return rt.ToString(v)
}

func (rt *Runtime) call(fn *Object, this Value, args []Value) Value {
	d := fn.fn
	if d == nil {
		if fn.proxy != nil {
			return rt.proxyCall(fn, this, args)
		}
		rt.Throw("TypeError", "object is not a function")
	}
	switch {
	case d.native != nil:
		if rt.depth++; rt.depth > maxDepth {
			rt.overflow()
		}
		v := d.native(rt, this, args)
		rt.depth--
		return v
	case d.code != nil:
		if d.code.class {
			rt.Throw("TypeError", "Class constructor "+d.name+" cannot be invoked without 'new'")
		}
		return rt.run(fn, this, args, nil)
	case d.bound != nil:
		b := d.bound
		return rt.call(b.target, b.this, append(b.args[:len(b.args):len(b.args)], args...))
	}
	rt.Throw("TypeError", "Constructor "+d.name+" requires 'new'")
	return Undefined
}

func (rt *Runtime) overflow() {
	rt.Throw("RangeError", "Maximum call stack size exceeded")
}

// alloc reserves n slots of the value stack; release with free(mark).
func (rt *Runtime) alloc(n int) (s []Value, mark int) {
	mark = rt.sp
	end := mark + n
	if end > len(rt.stack) {
		if end > 1<<21 {
			return make([]Value, n), mark
		}
		// Live slices keep pointing into the old array, which is fine: they
		// are private to their frames.
		grown := make([]Value, 2*end)
		rt.stack = grown
	}
	rt.sp = end
	return rt.stack[mark:end:end], mark
}

func (rt *Runtime) free(mark int) {
	if rt.sp > mark {
		clear(rt.stack[mark:rt.sp])
		rt.sp = mark
	}
}

func (rt *Runtime) run(fn *Object, this Value, args []Value, nt *Object) Value {
	d := fn.fn
	c := d.code
	if rt.depth++; rt.depth > maxDepth {
		rt.overflow()
	}
	if rt.interrupt.Load() != 0 {
		rt.checkInterrupt()
	}
	if !c.strict && this.k != KObject {
		if this.IsNullish() {
			this = objValue(rt.Global)
		} else {
			this = objValue(rt.ToObject(this))
		}
	}
	if c.gen || c.async {
		v := rt.startCoroutine(fn, this, args)
		rt.depth--
		return v
	}
	for len(rt.frames) <= rt.depth {
		rt.frames = append(rt.frames, &frame{rt: rt})
	}
	f := rt.frames[rt.depth]
	regs, mark := rt.alloc(c.nregs)
	f.regs, f.scope, f.this, f.callee, f.newTarget, f.args = regs, d.env, this, fn, nt, args
	f.ret, f.label, f.co, f.pos, f.code, f.caller = Undefined, "", nil, c.start, c, rt.cur
	rt.cur = f
	v := c.exec(f)
	rt.cur = f.caller
	f.scope, f.args = nil, nil
	rt.free(mark)
	rt.depth--
	return v
}

// Construct implements the new operator.
func (rt *Runtime) Construct(fn Value, args ...Value) Value {
	o := fn.Object()
	if o == nil || !o.constructor() {
		rt.Throw("TypeError", rt.inspectShort(fn)+" is not a constructor")
	}
	return rt.construct(o, args, o)
}

func (o *Object) constructor() bool {
	switch {
	case o.proxy != nil:
		return o.proxy.target.constructor()
	case o.fn == nil:
		return false
	case o.fn.bound != nil:
		return o.fn.bound.target.constructor()
	case o.fn.code != nil:
		return o.fn.code.ctor
	}
	return o.fn.ctor != nil
}

func (rt *Runtime) construct(fn *Object, args []Value, nt *Object) Value {
	if fn.proxy != nil {
		return rt.proxyConstruct(fn, args, nt)
	}
	d := fn.fn
	if b := d.bound; b != nil {
		if nt == fn {
			nt = b.target
		}
		return rt.construct(b.target, append(b.args[:len(b.args):len(b.args)], args...), nt)
	}
	if d.ctor != nil {
		if rt.depth++; rt.depth > maxDepth {
			rt.overflow()
		}
		v := d.ctor(rt, args, nt)
		rt.depth--
		return v
	}
	if d.code.derived {
		return rt.run(fn, empty, args, nt)
	}
	o := rt.NewObject(rt.protoFrom(nt, rt.protos.Object))
	this := objValue(o)
	if d.fields != nil {
		rt.initFields(fn, this)
	}
	if v := rt.run(fn, this, args, nt); v.k == KObject {
		return v
	}
	return this
}

// protoFrom returns newTarget.prototype, or def if that is not an object.
func (rt *Runtime) protoFrom(nt, def *Object) *Object {
	if nt == nil {
		return def
	}
	if p := rt.get(nt, strKey("prototype"), objValue(nt)).Object(); p != nil {
		return p
	}
	return def
}

func (rt *Runtime) initFields(cls *Object, this Value) {
	o := this.Object()
	for i := range cls.fn.fields {
		f := &cls.fn.fields[i]
		if f.key.sym != nil && f.key.sym.private && o.find(f.key) >= 0 {
			rt.Throw("TypeError", "Cannot initialize "+f.key.sym.desc+" twice on the same object")
		}
		if f.method != nil {
			o.add(f.key, f.method.v, f.method.flags)
			continue
		}
		v := Undefined
		if f.init != nil {
			v = rt.call(f.init, this, nil)
		}
		if f.key.sym != nil && f.key.sym.private {
			o.add(f.key, v, fWritable)
		} else if !rt.defineOwn(o, f.key, prop{v, fAll}) {
			rt.Throw("TypeError", "Cannot define property "+f.key.String()+", object is not extensible")
		}
	}
}

// ---- object creation

// NewObject creates an ordinary object; a nil proto means no prototype.
func (rt *Runtime) NewObject(proto *Object) *Object { return &Object{proto: proto, class: "Object"} }

// Object creates a plain object inheriting from Object.prototype.
func (rt *Runtime) Object() *Object { return rt.NewObject(rt.protos.Object) }

// NewArray creates an array that takes ownership of vals.
func (rt *Runtime) NewArray(vals []Value) *Object {
	return &Object{proto: rt.protos.Array, class: "Array", isArr: true, arr: vals}
}

// NewFunc creates a native function.
func (rt *Runtime) NewFunc(name string, n int, f NativeFunc) *Object {
	return &Object{proto: rt.protos.Function, class: "Function", lazy: true, fn: &funcData{name: name, n: n, native: f, noProto: true}}
}

// NewClass creates a native constructor and its prototype and installs it as
// a global. call handles invocation without new; nil makes that an error.
func (rt *Runtime) NewClass(name string, n int, parent *Object, ctor CtorFunc, call NativeFunc) (cls, proto *Object) {
	pp := rt.protos.Object
	fp := rt.protos.Function
	if parent != nil {
		fp = parent
		pp = rt.get(parent, strKey("prototype"), objValue(parent)).Object()
	}
	proto = rt.NewObject(pp)
	cls = rt.classFor(name, n, proto, ctor, call)
	cls.proto = fp
	return cls, proto
}

func (rt *Runtime) classFor(name string, n int, proto *Object, ctor CtorFunc, call NativeFunc) *Object {
	cls := &Object{proto: rt.protos.Function, class: "Function", fn: &funcData{name: name, n: n, native: call, ctor: ctor, noProto: true}, lazy: true}
	rt.materialize(cls)
	cls.define(strKey("prototype"), prop{objValue(proto), 0})
	proto.define(strKey("constructor"), prop{objValue(cls), fHidden})
	rt.Global.define(strKey(name), prop{objValue(cls), fHidden})
	return cls
}

// materialize creates a function's length, name and prototype properties,
// which most functions never need.
func (rt *Runtime) materialize(o *Object) {
	o.lazy = false
	d := o.fn
	o.define(strKey("length"), prop{Int(d.n), fConfigurable})
	o.define(strKey("name"), prop{Str(d.name), fConfigurable})
	if d.noProto {
		return
	}
	var p *Object
	switch c := d.code; {
	case c == nil:
		return
	case c.gen && c.async:
		p = rt.NewObject(rt.protos.AsyncGenerator)
	case c.gen:
		p = rt.NewObject(rt.protos.Generator)
	case c.ctor && !c.class:
		p = rt.Object()
		p.define(strKey("constructor"), prop{objValue(o), fHidden})
	default:
		return
	}
	o.define(strKey("prototype"), prop{objValue(p), fWritable})
}

// ---- running scripts

// Run compiles and executes a script in the global scope, returning the value
// of its final expression statement. The job queue is not drained.
func (rt *Runtime) Run(src, file string) (v Value, err error) {
	// Everything downstream relies on strings being well-formed.
	c, err := compileScript(strings.ToValidUTF8(src, "\ufffd"), file)
	if err != nil {
		return Undefined, err
	}
	err = rt.Try(func() { v = rt.runScript(c) })
	return v, err
}

func (rt *Runtime) runScript(c *code) Value {
	for _, b := range c.globalLex {
		if rt.lex[b.name] != nil {
			rt.Throw("SyntaxError", "Identifier '"+b.name+"' has already been declared")
		}
	}
	for _, n := range c.globalVars {
		if rt.lex[n] != nil {
			rt.Throw("SyntaxError", "Identifier '"+n+"' has already been declared")
		}
	}
	for _, b := range c.globalLex {
		rt.lex[b.name] = &globalCell{v: empty, konst: b.kind == bConst}
	}
	for _, n := range c.globalVars {
		if k := strKey(n); rt.Global.find(k) < 0 {
			rt.Global.add(k, Undefined, fWritable|fEnumerable)
		}
	}
	fn := &Object{proto: rt.protos.Function, class: "Function", fn: &funcData{code: c, noProto: true}}
	return rt.run(fn, objValue(rt.Global), nil, nil)
}

// ---- jobs

// Enqueue adds a microtask.
func (rt *Runtime) Enqueue(job func()) { rt.jobs = append(rt.jobs, job) }

// RunJobs drains the microtask queue. Exceptions are passed to onError.
func (rt *Runtime) RunJobs(onError func(error)) {
	for len(rt.jobs) > 0 {
		for i := 0; i < len(rt.jobs); i++ {
			job := rt.jobs[i]
			rt.jobs[i] = nil
			if err := rt.Try(job); err != nil && onError != nil {
				onError(err)
			}
			if i > 1<<16 { // keep a self-feeding queue from growing for ever
				rt.jobs = append(rt.jobs[:0:0], rt.jobs[i+1:]...)
				i = -1
				if rt.interrupt.Load() != 0 {
					rt.jobs = nil
					rt.interrupt.Store(0)
					return
				}
			}
		}
		rt.jobs = rt.jobs[:0]
	}
	un := rt.unhandled
	rt.unhandled = nil
	for _, p := range un {
		if !p.handled && rt.OnUnhandledRejection != nil {
			rt.OnUnhandledRejection(p.value)
		}
	}
	rt.deadMu.Lock()
	dead := rt.dead
	rt.dead = nil
	rt.deadMu.Unlock()
	for _, stop := range dead {
		stop()
	}
}

// ---- strings with cached analysis

func (rt *Runtime) analyse(s string) {
	if isSameData(s, rt.strKey) {
		return
	}
	rt.strKey = s
	rt.strASCII = isASCII(s)
	rt.strUnits = nil
	rt.strN = len(s)
	if !rt.strASCII {
		rt.strUnits = toUTF16(s)
		rt.strN = len(rt.strUnits)
	}
}

func (rt *Runtime) strLen(s string) int {
	if len(s) < 32 {
		return strLen(s)
	}
	rt.analyse(s)
	return rt.strN
}

func (rt *Runtime) unitAt(s string, i int) (uint16, bool) {
	if i < 0 || i >= len(s) {
		return 0, false
	}
	rt.analyse(s)
	if rt.strASCII {
		return uint16(s[i]), true
	}
	if i >= len(rt.strUnits) {
		return 0, false
	}
	return rt.strUnits[i], true
}

// substr returns code units [from, to), which must be in range.
func (rt *Runtime) substr(s string, from, to int) string {
	if from >= to {
		return ""
	}
	rt.analyse(s)
	if rt.strASCII {
		return s[from:to]
	}
	return fromUTF16(rt.strUnits[from:to])
}

var unitCache = func() (c [256]string) {
	for i := range c {
		c[i] = string(rune(i))
	}
	return
}()

func unitStr(u uint16) Value {
	if u < 256 {
		return Str(unitCache[u])
	}
	return Str(fromUTF16([]uint16{u}))
}
