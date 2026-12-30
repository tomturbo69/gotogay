package js

import (
	"iter"
	"runtime"
)

var (
	symIterator      = &Symbol{desc: "Symbol.iterator"}
	symAsyncIterator = &Symbol{desc: "Symbol.asyncIterator"}
	symHasInstance   = &Symbol{desc: "Symbol.hasInstance"}
	symToPrimitive   = &Symbol{desc: "Symbol.toPrimitive"}
	symToStringTag   = &Symbol{desc: "Symbol.toStringTag"}
	symSpecies       = &Symbol{desc: "Symbol.species"}
)

// ---- iteration protocol

// iterator steps through any iterable, with a fast path for plain arrays.
type iterator struct {
	rt   *Runtime
	arr  *Object
	i    int
	obj  Value
	next Value
	done bool
}

func (rt *Runtime) newIterator(v Value) *iterator {
	if v.k == KUndefined || v.k == KNull {
		rt.Throw("TypeError", rt.ToString(v)+" is not iterable")
	}
	f := rt.getV(v, symKey(symIterator))
	if o := v.Object(); o != nil && o.arr != nil && f.Object() == rt.arrayValues && rt.arrayValues != nil {
		return &iterator{rt: rt, arr: o}
	}
	if !f.IsCallable() {
		rt.Throw("TypeError", rt.inspectShort(v)+" is not iterable")
	}
	return rt.iteratorFrom(rt.Call(f, v))
}

func (rt *Runtime) iteratorFrom(it Value) *iterator {
	if it.k != KObject {
		rt.Throw("TypeError", "Result of the Symbol.iterator method is not an object")
	}
	return &iterator{rt: rt, obj: it, next: rt.getV(it, strKey("next"))}
}

func (it *iterator) step() (Value, bool) {
	if it.done {
		return Undefined, false
	}
	if it.arr != nil {
		if it.i >= len(it.arr.arr) {
			it.done = true
			return Undefined, false
		}
		v := it.arr.arr[it.i]
		it.i++
		if v.k == kEmpty {
			v = Undefined
		}
		return v, true
	}
	it.done = true // stays set if next throws
	r := it.rt.Call(it.next, it.obj)
	if r.k != KObject {
		it.rt.Throw("TypeError", "Iterator result "+it.rt.ToString(r)+" is not an object")
	}
	if it.rt.getV(r, strKey("done")).Truthy() {
		return Undefined, false
	}
	it.done = false
	return it.rt.getV(r, strKey("value")), true
}

// close tells an unfinished iterator that no more values are wanted.
func (it *iterator) close() {
	if it.done || it.arr != nil {
		return
	}
	it.done = true
	if f := it.rt.getV(it.obj, strKey("return")); !f.IsNullish() {
		it.rt.Call(f, it.obj)
	}
}

// iterate calls each for every value until it returns false.
func (rt *Runtime) iterate(v Value, each func(Value) bool) {
	it := rt.newIterator(v)
	if it.arr != nil {
		for x, ok := it.step(); ok; x, ok = it.step() {
			if !each(x) {
				return
			}
		}
		return
	}
	finished := false
	defer func() {
		if finished || it.done {
			return
		}
		// An exception (or generator return) is leaving the loop body.
		r := recover()
		if r == nil {
			return
		}
		switch r.(type) {
		case *Throw, *genReturn:
			rt.catch(it.close)
		}
		panic(r)
	}()
	for x, ok := it.step(); ok; x, ok = it.step() {
		if !each(x) {
			finished = true
			it.close()
			return
		}
	}
	finished = true
}

// Iterate visits the values of an iterable from Go.
func (rt *Runtime) Iterate(v Value, each func(Value) bool) { rt.iterate(v, each) }

func (rt *Runtime) iterResult(v Value, done bool) Value {
	o := rt.Object()
	o.keys = iterKeys[:2:2]
	o.vals = []prop{{v, fAll}, {Bool(done), fAll}}
	return objValue(o)
}

var iterKeys = []PropKey{{s: "value"}, {s: "done"}}

// goIterator makes an iterator object from a Go function.
func (rt *Runtime) goIterator(tag string, next func() (Value, bool)) Value {
	o := rt.NewObject(rt.protos.ArrayIterator)
	o.class = tag
	o.data = next
	return objValue(o)
}

// ---- coroutines

type resumeMode uint8

const (
	rNext resumeMode = iota
	rThrow
	rReturn
)

// coroutine runs a function body that can be suspended. It is built on
// iter.Pull, which switches goroutines directly without the scheduler.
type coroutine struct {
	rt      *Runtime
	next    func() (Value, bool)
	stop    func()
	yieldFn func(Value) bool
	mode    resumeMode
	in      Value
	frame   *frame

	started, running, done bool

	isAwait bool // the last suspension was an await
	result  Value
	err     any // panic value that ended the body
}

type coKilled struct{}

func (rt *Runtime) newCoroutine(fn *Object, this Value, args []Value) *coroutine {
	c := fn.fn.code
	co := &coroutine{rt: rt}
	f := &frame{rt: rt, regs: make([]Value, c.nregs), scope: fn.fn.env, this: this, callee: fn, args: append([]Value(nil), args...), code: c, pos: c.start, co: co}
	co.frame = f
	co.next, co.stop = iter.Pull(func(yield func(Value) bool) {
		co.yieldFn = yield
		defer func() {
			if r := recover(); r != nil {
				if g, ok := r.(*genReturn); ok {
					co.result = g.v
				} else if _, ok := r.(coKilled); !ok {
					co.err = r
				}
			}
			co.done = true
		}()
		co.result = c.exec(f)
	})
	return co
}

// resume continues the body until it suspends, returning the yielded value,
// or finishes, when co.done is set. Exceptions propagate to the caller.
func (co *coroutine) resume(mode resumeMode, v Value) Value {
	rt := co.rt
	co.mode, co.in = mode, v
	co.running, co.started = true, true
	co.frame.caller = rt.cur
	rt.cur = co.frame
	m := rt.mark()
	out, _ := co.next()
	rt.cur = co.frame.caller
	co.frame.caller = nil
	co.running = false
	if co.done {
		if co.err != nil {
			err := co.err
			co.err = nil
			rt.unwind(stackMark{m.sp, m.depth, rt.cur})
			panic(err)
		}
		return co.result
	}
	return out
}

// suspend yields v to the resumer and returns what it sends back.
func (co *coroutine) suspend(v Value) Value {
	if !co.yieldFn(v) {
		panic(coKilled{})
	}
	switch co.mode {
	case rThrow:
		panic(&Throw{co.in})
	case rReturn:
		panic(&genReturn{co.in})
	}
	return co.in
}

// collect arranges for the coroutine's goroutine to end when owner becomes
// unreachable. Stopping must happen on the runtime's own thread.
func (co *coroutine) collect(owner *Object) {
	rt, stop := co.rt, co.stop
	runtime.AddCleanup(owner, func(struct{}) {
		rt.deadMu.Lock()
		rt.dead = append(rt.dead, stop)
		rt.deadMu.Unlock()
	}, struct{}{})
}

func (rt *Runtime) startCoroutine(fn *Object, this Value, args []Value) Value {
	c := fn.fn.code
	if c.gen {
		def := rt.protos.Generator
		if c.async {
			def = rt.protos.AsyncGenerator
		}
		o := rt.NewObject(rt.protoFrom(fn, def))
		o.class = "Generator"
		co := rt.newCoroutine(fn, this, args)
		if c.async {
			o.class = "AsyncGenerator"
			o.data = &asyncGen{co: co}
		} else {
			o.data = co
		}
		co.collect(o)
		return objValue(o)
	}
	p, resolve, reject := rt.newPromise()
	co := rt.newCoroutine(fn, this, args)
	rt.driveAsync(co, rNext, Undefined, resolve, reject)
	return objValue(p)
}

// driveAsync resumes an async function and re-arms itself on each await.
func (rt *Runtime) driveAsync(co *coroutine, mode resumeMode, v Value, resolve, reject func(Value)) {
	var out Value
	if t := rt.catch(func() { out = co.resume(mode, v) }); t != nil {
		reject(t.Value)
		return
	}
	if co.done {
		resolve(out)
		return
	}
	rt.awaitThen(out,
		func(v Value) { rt.driveAsync(co, rNext, v, resolve, reject) },
		func(v Value) { rt.driveAsync(co, rThrow, v, resolve, reject) })
}

func (f *frame) await(v Value) Value {
	f.co.isAwait = true
	return f.co.suspend(v)
}

// generatorResume implements next, throw and return.
func (rt *Runtime) generatorResume(this Value, mode resumeMode, v Value) Value {
	co, _ := dataOf[*coroutine](this)
	if co == nil {
		rt.Throw("TypeError", "next method called on incompatible receiver")
	}
	if co.running {
		rt.Throw("TypeError", "Generator is already running")
	}
	if !co.started && mode != rNext {
		co.done = true
		co.stop()
	}
	if co.done {
		switch mode {
		case rThrow:
			rt.ThrowValue(v)
		case rReturn:
			return rt.iterResult(v, true)
		}
		return rt.iterResult(Undefined, true)
	}
	out := co.resume(mode, v)
	return rt.iterResult(out, co.done)
}

func (c *compiler) yield(x *yield) ex {
	v := constant(Undefined)
	if x.x != nil {
		v = c.expr(x.x)
	}
	pos := int(x.at)
	if !x.delegate {
		return func(f *frame) Value {
			r := v(f)
			f.pos = pos
			if f.code.async {
				r = f.await(r)
			}
			f.co.isAwait = false
			return f.co.suspend(r)
		}
	}
	return func(f *frame) Value {
		rt := f.rt
		src := v(f)
		f.pos = pos
		if f.code.async {
			return rt.iterateAsync(f, src, func(v Value) bool {
				f.co.isAwait = false
				f.co.suspend(v)
				return true
			})
		}
		it := rt.newIterator(src)
		if it.arr != nil {
			for x, ok := it.step(); ok; x, ok = it.step() {
				f.co.suspend(x)
			}
			return Undefined
		}
		// Forward next, throw and return to the inner iterator.
		mode, in := rNext, Undefined
		for {
			var r Value
			switch mode {
			case rNext:
				r = rt.Call(it.next, it.obj, in)
			case rThrow:
				m := rt.getV(it.obj, strKey("throw"))
				if m.IsNullish() {
					it.close()
					rt.Throw("TypeError", "The iterator does not provide a 'throw' method")
				}
				r = rt.Call(m, it.obj, in)
			case rReturn:
				m := rt.getV(it.obj, strKey("return"))
				if m.IsNullish() {
					panic(&genReturn{in})
				}
				r = rt.Call(m, it.obj, in)
			}
			if r.k != KObject {
				rt.Throw("TypeError", "Iterator result is not an object")
			}
			if rt.getV(r, strKey("done")).Truthy() {
				out := rt.getV(r, strKey("value"))
				if mode == rReturn {
					panic(&genReturn{out})
				}
				return out
			}
			if !f.co.yieldFn(rt.getV(r, strKey("value"))) {
				panic(coKilled{})
			}
			mode, in = f.co.mode, f.co.in
		}
	}
}

// iterateAsync drives for await and async yield*.
// It returns the iterator's return value.
func (rt *Runtime) iterateAsync(f *frame, v Value, each func(Value) bool) Value {
	m := rt.getV(v, symKey(symAsyncIterator))
	if m.IsNullish() {
		rt.iterate(v, func(x Value) bool { return each(f.await(x)) })
		return Undefined
	}
	it := rt.iteratorFrom(rt.Call(m, v))
	closeIt := func() {
		if r := rt.getV(it.obj, strKey("return")); !r.IsNullish() {
			f.await(rt.Call(r, it.obj))
		}
	}
	for {
		r := f.await(rt.Call(it.next, it.obj))
		if r.k != KObject {
			rt.Throw("TypeError", "Iterator result is not an object")
		}
		if rt.getV(r, strKey("done")).Truthy() {
			return rt.getV(r, strKey("value"))
		}
		x := rt.getV(r, strKey("value"))
		more := true
		if t := rt.catch(func() { more = each(x) }); t != nil {
			rt.catch(closeIt)
			panic(t)
		}
		if !more {
			closeIt()
			return Undefined
		}
	}
}

// ---- async generators

type asyncGen struct {
	co    *coroutine
	queue []asyncReq
	busy  bool
}

type asyncReq struct {
	mode            resumeMode
	v               Value
	resolve, reject func(Value)
}

func (rt *Runtime) asyncGenEnqueue(this Value, mode resumeMode, v Value) Value {
	p, resolve, reject := rt.newPromise()
	g, _ := dataOf[*asyncGen](this)
	if g == nil {
		reject(objValue(rt.NewError("TypeError", "next method called on incompatible receiver")))
		return objValue(p)
	}
	g.queue = append(g.queue, asyncReq{mode, v, resolve, reject})
	if !g.busy {
		rt.asyncGenRun(g)
	}
	return objValue(p)
}

// asyncGenRun starts the request at the head of the queue.
func (rt *Runtime) asyncGenRun(g *asyncGen) {
	for len(g.queue) > 0 && !g.busy {
		q := g.queue[0]
		if !g.co.started && q.mode != rNext {
			g.co.done, g.co.started = true, true
			g.co.stop()
		}
		if !g.co.done {
			g.busy = true
			rt.asyncGenStep(g, q.mode, q.v)
			return
		}
		g.queue = g.queue[1:]
		switch q.mode {
		case rNext:
			q.resolve(rt.iterResult(Undefined, true))
		case rThrow:
			q.reject(q.v)
		case rReturn:
			g.busy = true
			done := func() { g.busy = false; rt.asyncGenRun(g) }
			rt.awaitThen(q.v, func(v Value) { q.resolve(rt.iterResult(v, true)); done() }, func(v Value) { q.reject(v); done() })
		}
	}
}

func (rt *Runtime) asyncGenStep(g *asyncGen, mode resumeMode, v Value) {
	var out Value
	t := rt.catch(func() { out = g.co.resume(mode, v) })
	if t == nil && !g.co.done && g.co.isAwait {
		rt.awaitThen(out, func(v Value) { rt.asyncGenStep(g, rNext, v) }, func(v Value) { rt.asyncGenStep(g, rThrow, v) })
		return
	}
	q := g.queue[0]
	g.queue = g.queue[1:]
	g.busy = false
	if t != nil {
		q.reject(t.Value)
	} else {
		q.resolve(rt.iterResult(out, g.co.done))
	}
	rt.asyncGenRun(g)
}

// dataOf extracts host data of type T from an object value.
func dataOf[T any](v Value) (T, bool) {
	if o := v.Object(); o != nil {
		d, ok := o.data.(T)
		return d, ok
	}
	var z T
	return z, false
}

// DataOf extracts the host data of type T attached to an object value.
func DataOf[T any](v Value) (T, bool) { return dataOf[T](v) }
