package js

type promiseState uint8

const (
	pending promiseState = iota
	fulfilled
	rejected
)

type promise struct {
	state     promiseState
	value     Value
	handled   bool
	reactions []reaction
}

type reaction struct{ ok, fail func(Value) }

// NewPromise creates a promise with its resolving functions, for host APIs.
func (rt *Runtime) NewPromise() (p *Object, resolve, reject func(Value)) { return rt.newPromise() }

func (rt *Runtime) newPromise() (*Object, func(Value), func(Value)) {
	return rt.newPromiseWith(rt.protos.Promise)
}

func (rt *Runtime) newPromiseWith(proto *Object) (*Object, func(Value), func(Value)) {
	p := &promise{}
	o := rt.NewObject(proto)
	o.class, o.data = "Promise", p
	resolve, reject := rt.resolvers(o, p)
	return o, resolve, reject
}

func (rt *Runtime) resolvers(o *Object, p *promise) (resolve, reject func(Value)) {
	used := false
	reject = func(v Value) {
		if !used {
			used = true
			rt.settle(p, rejected, v)
		}
	}
	resolve = func(v Value) {
		if used {
			return
		}
		used = true
		t := v.Object()
		if t == nil {
			rt.settle(p, fulfilled, v)
			return
		}
		if t == o {
			rt.settle(p, rejected, objValue(rt.NewError("TypeError", "Chaining cycle detected for promise")))
			return
		}
		var then Value
		if e := rt.catch(func() { then = rt.get(t, strKey("then"), v) }); e != nil {
			rt.settle(p, rejected, e.Value)
			return
		}
		if !then.IsCallable() {
			rt.settle(p, fulfilled, v)
			return
		}
		rt.Enqueue(func() {
			ok, fail := rt.resolvers(o, p)
			if e := rt.catch(func() { rt.Call(then, v, rt.goFunc(ok), rt.goFunc(fail)) }); e != nil {
				fail(e.Value)
			}
		})
	}
	return
}

func (rt *Runtime) goFunc(f func(Value)) Value {
	return objValue(rt.NewFunc("", 1, func(_ *Runtime, _ Value, args []Value) Value { f(Arg(args, 0)); return Undefined }))
}

func (rt *Runtime) settle(p *promise, s promiseState, v Value) {
	if p.state != pending {
		return
	}
	p.state, p.value = s, v
	rs := p.reactions
	p.reactions = nil
	if s == rejected && !p.handled {
		rt.unhandled = append(rt.unhandled, p)
	}
	for _, r := range rs {
		rt.react(p, r)
	}
}

func (rt *Runtime) react(p *promise, r reaction) {
	f, v := r.ok, p.value
	if p.state == rejected {
		f = r.fail
	}
	rt.Enqueue(func() { f(v) })
}

func (rt *Runtime) subscribe(p *promise, ok, fail func(Value)) {
	p.handled = true
	r := reaction{ok, fail}
	if p.state == pending {
		p.reactions = append(p.reactions, r)
	} else {
		rt.react(p, r)
	}
}

// promiseResolve converts v to a promise object of the built-in class.
func (rt *Runtime) promiseResolve(v Value) (*Object, *promise) {
	if p, ok := dataOf[*promise](v); ok {
		return v.Object(), p
	}
	o, resolve, _ := rt.newPromise()
	resolve(v)
	return o, o.data.(*promise)
}

// awaitThen calls ok or fail in a microtask once v settles.
func (rt *Runtime) awaitThen(v Value, ok, fail func(Value)) {
	var p *promise
	if t := rt.catch(func() { _, p = rt.promiseResolve(v) }); t != nil {
		rt.Enqueue(func() { fail(t.Value) })
		return
	}
	rt.subscribe(p, ok, fail)
}

// Await is awaitThen for host code.
func (rt *Runtime) Await(v Value, ok, fail func(Value)) { rt.awaitThen(v, ok, fail) }

func (rt *Runtime) promiseThen(this Value, onOK, onFail Value) Value {
	p, ok := dataOf[*promise](this)
	if !ok {
		rt.Throw("TypeError", "Promise.prototype.then called on incompatible receiver")
	}
	proto := rt.protos.Promise
	if c := rt.getV(this, strKey("constructor")).Object(); c != nil && c.callable() {
		proto = rt.protoFrom(c, proto)
	}
	next, resolve, reject := rt.newPromiseWith(proto)
	handler := func(f Value, pass func(Value)) func(Value) {
		if !f.IsCallable() {
			return pass
		}
		return func(v Value) {
			var r Value
			if t := rt.catch(func() { r = rt.Call(f, Undefined, v) }); t != nil {
				reject(t.Value)
				return
			}
			resolve(r)
		}
	}
	rt.subscribe(p, handler(onOK, resolve), handler(onFail, reject))
	return objValue(next)
}

func (rt *Runtime) initPromise() {
	cls, proto := rt.NewClass("Promise", 1, nil, func(rt *Runtime, args []Value, nt *Object) Value {
		ex := Arg(args, 0)
		if !ex.IsCallable() {
			rt.Throw("TypeError", "Promise resolver "+rt.inspectShort(ex)+" is not a function")
		}
		o, resolve, reject := rt.newPromiseWith(rt.protoFrom(nt, rt.protos.Promise))
		if t := rt.catch(func() { rt.Call(ex, Undefined, rt.goFunc(resolve), rt.goFunc(reject)) }); t != nil {
			reject(t.Value)
		}
		return objValue(o)
	}, nil)
	rt.protos.Promise = proto
	rt.tag(proto, "Promise")
	proto.Method(rt, "then", 2, func(rt *Runtime, this Value, a []Value) Value {
		return rt.promiseThen(this, Arg(a, 0), Arg(a, 1))
	})
	proto.Method(rt, "catch", 1, func(rt *Runtime, this Value, a []Value) Value {
		return rt.Call(rt.getV(this, strKey("then")), this, Undefined, Arg(a, 0))
	})
	proto.Method(rt, "finally", 1, func(rt *Runtime, this Value, a []Value) Value {
		f := Arg(a, 0)
		then := rt.getV(this, strKey("then"))
		if !f.IsCallable() {
			return rt.Call(then, this, f, f)
		}
		after := func(done func(v Value) Value) Value {
			return objValue(rt.NewFunc("", 1, func(rt *Runtime, _ Value, a []Value) Value {
				v := Arg(a, 0)
				p, _ := rt.promiseResolve(rt.Call(f, Undefined))
				return rt.promiseThen(objValue(p), objValue(rt.NewFunc("", 0, func(*Runtime, Value, []Value) Value { return done(v) })), Undefined)
			}))
		}
		return rt.Call(then, this, after(func(v Value) Value { return v }), after(func(v Value) Value { panic(&Throw{v}) }))
	})
	cls.Method(rt, "resolve", 1, func(rt *Runtime, this Value, a []Value) Value {
		p, _ := rt.promiseResolve(Arg(a, 0))
		return objValue(p)
	})
	cls.Method(rt, "reject", 1, func(rt *Runtime, this Value, a []Value) Value {
		p, _, reject := rt.newPromise()
		reject(Arg(a, 0))
		return objValue(p)
	})
	cls.Method(rt, "withResolvers", 0, func(rt *Runtime, this Value, a []Value) Value {
		p, resolve, reject := rt.newPromise()
		o := rt.Object()
		o.Set(rt, "promise", objValue(p))
		o.Set(rt, "resolve", rt.goFunc(resolve))
		o.Set(rt, "reject", rt.goFunc(reject))
		return objValue(o)
	})
	// The combinators share their bookkeeping.
	combine := func(name string, body func(each func(func(i int, p *promise)), n *int, out *[]Value, resolve, reject func(Value))) {
		cls.Method(rt, name, 1, func(rt *Runtime, this Value, a []Value) Value {
			src := Arg(a, 0)
			res, resolve, reject := rt.newPromise()
			t := rt.catch(func() {
				var ps []*promise
				rt.iterate(src, func(v Value) bool {
					_, p := rt.promiseResolve(v)
					ps = append(ps, p)
					return true
				})
				n := len(ps)
				out := make([]Value, n)
				body(func(f func(int, *promise)) {
					for i, p := range ps {
						f(i, p)
					}
				}, &n, &out, resolve, reject)
			})
			if t != nil {
				reject(t.Value)
			}
			return objValue(res)
		})
	}
	combine("all", func(each func(func(int, *promise)), n *int, out *[]Value, resolve, reject func(Value)) {
		if *n == 0 {
			resolve(objValue(rt.NewArray(nil)))
		}
		each(func(i int, p *promise) {
			rt.subscribe(p, func(v Value) {
				(*out)[i] = v
				if *n--; *n == 0 {
					resolve(objValue(rt.NewArray(*out)))
				}
			}, reject)
		})
	})
	combine("allSettled", func(each func(func(int, *promise)), n *int, out *[]Value, resolve, reject func(Value)) {
		if *n == 0 {
			resolve(objValue(rt.NewArray(nil)))
		}
		each(func(i int, p *promise) {
			put := func(status, key string) func(Value) {
				return func(v Value) {
					o := rt.Object()
					o.Set(rt, "status", Str(status))
					o.Set(rt, key, v)
					(*out)[i] = objValue(o)
					if *n--; *n == 0 {
						resolve(objValue(rt.NewArray(*out)))
					}
				}
			}
			rt.subscribe(p, put("fulfilled", "value"), put("rejected", "reason"))
		})
	})
	combine("race", func(each func(func(int, *promise)), n *int, out *[]Value, resolve, reject func(Value)) {
		each(func(i int, p *promise) { rt.subscribe(p, resolve, reject) })
	})
	combine("any", func(each func(func(int, *promise)), n *int, out *[]Value, resolve, reject func(Value)) {
		fail := func() {
			e := rt.NewError("AggregateError", "All promises were rejected")
			e.define(strKey("errors"), prop{objValue(rt.NewArray(*out)), fHidden})
			reject(objValue(e))
		}
		if *n == 0 {
			fail()
		}
		each(func(i int, p *promise) {
			rt.subscribe(p, resolve, func(v Value) {
				(*out)[i] = v
				if *n--; *n == 0 {
					fail()
				}
			})
		})
	})
}
