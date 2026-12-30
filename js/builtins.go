package js

import (
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (rt *Runtime) tag(o *Object, name string) {
	o.define(symKey(symToStringTag), prop{Str(name), fConfigurable})
}

func (rt *Runtime) initBuiltins() {
	rt.rng = uint64(time.Now().UnixNano()) | 1
	op := rt.NewObject(nil)
	rt.protos.Object = op
	rt.protos.Function = &Object{proto: op, class: "Function", fn: &funcData{noProto: true, native: func(*Runtime, Value, []Value) Value { return Undefined }}}
	rt.Global = rt.NewObject(op)
	rt.Global.define(strKey("globalThis"), prop{objValue(rt.Global), fHidden})
	for n, v := range map[string]Value{"undefined": Undefined, "NaN": nan, "Infinity": Number(math.Inf(1))} {
		rt.Global.define(strKey(n), prop{v, 0})
	}
	rt.initObject()
	rt.initFunction()
	rt.initErrors()
	rt.initSymbol()
	rt.initIterators()
	rt.initArray()
	rt.initString()
	rt.initRegExp()
	rt.initNumber()
	rt.initMath()
	rt.initCollections()
	rt.initPromise()
	rt.initJSON()
	rt.initDate()
	rt.initReflect()
	rt.initTyped()
	rt.initGlobals()
}

// ---- Object

func (rt *Runtime) getProto(o *Object) *Object {
	if o.proxy != nil {
		return rt.proxyGetProto(o)
	}
	return o.proto
}

func (rt *Runtime) setProto(o, p *Object) bool {
	if o.proxy != nil {
		return rt.setProto(o.proxy.target, p)
	}
	if o.proto == p {
		return true
	}
	if o.noExt {
		return false
	}
	for q := p; q != nil; q = q.proto {
		if q == o {
			rt.Throw("TypeError", "Cyclic __proto__ value")
		}
	}
	o.proto = p
	return true
}

func (rt *Runtime) fromDescriptor(p prop) Value {
	d := rt.Object()
	if p.flags&fAccessor != 0 {
		get, set := Undefined, Undefined
		if a := p.acc(); a.get != nil {
			get = objValue(a.get)
		}
		if a := p.acc(); a.set != nil {
			set = objValue(a.set)
		}
		d.Set(rt, "get", get)
		d.Set(rt, "set", set)
	} else {
		d.Set(rt, "value", p.v)
		d.Set(rt, "writable", Bool(p.flags&fWritable != 0))
	}
	d.Set(rt, "enumerable", Bool(p.flags&fEnumerable != 0))
	d.Set(rt, "configurable", Bool(p.flags&fConfigurable != 0))
	return objValue(d)
}

// defineFrom applies a property descriptor object.
func (rt *Runtime) defineFrom(o *Object, k PropKey, desc Value) bool {
	d := desc.Object()
	if d == nil {
		rt.Throw("TypeError", "Property description must be an object: "+rt.ToString(desc))
	}
	old, exists := rt.getOwn(o, k)
	p := prop{}
	if exists {
		p = old
	}
	flag := func(name string, f propFlags) {
		if rt.hasProp(d, strKey(name)) {
			p.flags &^= f
			if d.Get(rt, name).Truthy() {
				p.flags |= f
			}
		}
	}
	flag("enumerable", fEnumerable)
	flag("configurable", fConfigurable)
	hasGet, hasSet := rt.hasProp(d, strKey("get")), rt.hasProp(d, strKey("set"))
	if hasGet || hasSet {
		if rt.hasProp(d, strKey("value")) || rt.hasProp(d, strKey("writable")) {
			rt.Throw("TypeError", "Invalid property descriptor. Cannot both specify accessors and a value or writable attribute")
		}
		a := &accessor{}
		if exists && old.flags&fAccessor != 0 {
			*a = *old.acc()
		}
		fn := func(name string) *Object {
			v := d.Get(rt, name)
			if v.k != KUndefined && !v.IsCallable() {
				rt.Throw("TypeError", "Getter/setter must be a function: "+rt.ToString(v))
			}
			return v.Object()
		}
		if hasGet {
			a.get = fn("get")
		}
		if hasSet {
			a.set = fn("set")
		}
		p.v = accValue(a)
		p.flags = p.flags&^fWritable | fAccessor
	} else {
		if rt.hasProp(d, strKey("value")) || rt.hasProp(d, strKey("writable")) {
			if p.flags&fAccessor != 0 {
				p.v, p.flags = Undefined, p.flags&^fAccessor
			}
		}
		if rt.hasProp(d, strKey("value")) {
			p.v = d.Get(rt, "value")
		}
		flag("writable", fWritable)
	}
	return rt.defineOwn(o, k, p)
}

func (rt *Runtime) freeze(o *Object, frozen bool) {
	if o.lazy {
		rt.materialize(o)
	}
	o.noExt = true
	if frozen && o.arr != nil {
		o.frozen = true
	}
	for i := range o.vals {
		o.vals[i].flags &^= fConfigurable
		if frozen && o.vals[i].flags&fAccessor == 0 && (o.keys[i].sym == nil || !o.keys[i].sym.private) {
			o.vals[i].flags &^= fWritable
		}
	}
}

func (rt *Runtime) isFrozen(o *Object, frozen bool) bool {
	if !o.noExt || o.lazy {
		return false
	}
	if len(o.arr) > 0 && !o.frozen {
		return false
	}
	for i := range o.vals {
		f := o.vals[i].flags
		if o.keys[i].sym != nil && o.keys[i].sym.private {
			continue
		}
		if f&fConfigurable != 0 || frozen && f&(fAccessor|fWritable) == fWritable {
			return false
		}
	}
	return true
}

func (rt *Runtime) initObject() {
	p := rt.protos.Object
	c := rt.classFor("Object", 1, p, func(rt *Runtime, a []Value, nt *Object) Value {
		if v := Arg(a, 0); !v.IsNullish() {
			return objValue(rt.ToObject(v))
		}
		return objValue(rt.NewObject(rt.protoFrom(nt, rt.protos.Object)))
	}, func(rt *Runtime, _ Value, a []Value) Value {
		if v := Arg(a, 0); !v.IsNullish() {
			return objValue(rt.ToObject(v))
		}
		return objValue(rt.Object())
	})
	p.Method(rt, "hasOwnProperty", 1, func(rt *Runtime, this Value, a []Value) Value {
		k := rt.toKey(Arg(a, 0))
		_, ok := rt.getOwn(rt.ToObject(this), k)
		return Bool(ok)
	})
	p.Method(rt, "isPrototypeOf", 1, func(rt *Runtime, this Value, a []Value) Value {
		if o := Arg(a, 0).Object(); o != nil {
			for o = rt.getProto(o); o != nil; o = rt.getProto(o) {
				if o == this.Object() {
					return True
				}
			}
		}
		return False
	})
	p.Method(rt, "propertyIsEnumerable", 1, func(rt *Runtime, this Value, a []Value) Value {
		d, ok := rt.getOwn(rt.ToObject(this), rt.toKey(Arg(a, 0)))
		return Bool(ok && d.flags&fEnumerable != 0)
	})
	p.Method(rt, "valueOf", 0, func(rt *Runtime, this Value, _ []Value) Value { return objValue(rt.ToObject(this)) })
	p.Method(rt, "toLocaleString", 0, func(rt *Runtime, this Value, _ []Value) Value { return Str(rt.ToString(this)) })
	p.Method(rt, "toString", 0, func(rt *Runtime, this Value, _ []Value) Value {
		switch this.k {
		case KUndefined:
			return Str("[object Undefined]")
		case KNull:
			return Str("[object Null]")
		}
		o := rt.ToObject(this)
		if t := rt.get(o, symKey(symToStringTag), this); t.k == KString {
			return Str("[object " + t.str() + "]")
		}
		switch o.class {
		case "Array", "Function", "Error", "Boolean", "Number", "String", "Date", "RegExp", "Arguments":
			return Str("[object " + o.class + "]")
		}
		if o.callable() {
			return Str("[object Function]")
		}
		return Str("[object Object]")
	})
	p.Accessor(rt, "__proto__", func(rt *Runtime, this Value) Value { return objValue(rt.getProto(rt.ToObject(this))) },
		func(rt *Runtime, this, v Value) {
			if o := this.Object(); o != nil && (v.k == KObject || v.k == KNull) && !rt.setProto(o, v.Object()) {
				rt.Throw("TypeError", "#<Object> is not extensible")
			}
		})
	p.vals[p.find(strKey("__proto__"))].flags &^= fEnumerable

	key := func(v Value) *Object { return rt.ToObject(v) }
	c.Method(rt, "keys", 1, func(rt *Runtime, _ Value, a []Value) Value {
		return objValue(rt.StringArray(rt.enumKeys(key(Arg(a, 0)))))
	})
	c.Method(rt, "values", 1, func(rt *Runtime, _ Value, a []Value) Value {
		o := key(Arg(a, 0))
		var out []Value
		for _, k := range rt.enumKeys(o) {
			out = append(out, rt.get(o, strKey(k), objValue(o)))
		}
		return objValue(rt.NewArray(out))
	})
	c.Method(rt, "entries", 1, func(rt *Runtime, _ Value, a []Value) Value {
		o := key(Arg(a, 0))
		var out []Value
		for _, k := range rt.enumKeys(o) {
			out = append(out, objValue(rt.NewArray([]Value{Str(k), rt.get(o, strKey(k), objValue(o))})))
		}
		return objValue(rt.NewArray(out))
	})
	c.Method(rt, "assign", 2, func(rt *Runtime, _ Value, a []Value) Value {
		o := rt.ToObject(Arg(a, 0))
		for i := 1; i < len(a); i++ {
			if a[i].IsNullish() {
				continue
			}
			src := rt.ToObject(a[i])
			for _, k := range rt.ownKeys(src) {
				if p, ok := rt.getOwn(src, k); ok && p.flags&fEnumerable != 0 {
					if !rt.set(o, k, rt.get(src, k, objValue(src)), objValue(o)) {
						rt.Throw("TypeError", "Cannot assign to read only property '"+k.String()+"' of object")
					}
				}
			}
		}
		return objValue(o)
	})
	c.Method(rt, "create", 2, func(rt *Runtime, _ Value, a []Value) Value {
		p := Arg(a, 0)
		if p.k != KObject && p.k != KNull {
			rt.Throw("TypeError", "Object prototype may only be an Object or null: "+rt.ToString(p))
		}
		o := rt.NewObject(p.Object())
		if d := Arg(a, 1); d.k != KUndefined {
			rt.defineAll(o, d)
		}
		return objValue(o)
	})
	c.Method(rt, "getPrototypeOf", 1, func(rt *Runtime, _ Value, a []Value) Value {
		return objValue(rt.getProto(rt.ToObject(Arg(a, 0))))
	})
	c.Method(rt, "setPrototypeOf", 2, func(rt *Runtime, _ Value, a []Value) Value {
		p := Arg(a, 1)
		if p.k != KObject && p.k != KNull {
			rt.Throw("TypeError", "Object prototype may only be an Object or null: "+rt.ToString(p))
		}
		if o := Arg(a, 0).Object(); o != nil && !rt.setProto(o, p.Object()) {
			rt.Throw("TypeError", "#<Object> is not extensible")
		}
		return Arg(a, 0)
	})
	c.Method(rt, "defineProperty", 3, func(rt *Runtime, _ Value, a []Value) Value {
		o := Arg(a, 0).Object()
		if o == nil {
			rt.Throw("TypeError", "Object.defineProperty called on non-object")
		}
		k := rt.toKey(Arg(a, 1))
		if !rt.defineFrom(o, k, Arg(a, 2)) {
			rt.Throw("TypeError", "Cannot redefine property: "+k.String())
		}
		return a[0]
	})
	c.Method(rt, "defineProperties", 2, func(rt *Runtime, _ Value, a []Value) Value {
		o := Arg(a, 0).Object()
		if o == nil {
			rt.Throw("TypeError", "Object.defineProperties called on non-object")
		}
		rt.defineAll(o, Arg(a, 1))
		return a[0]
	})
	c.Method(rt, "getOwnPropertyDescriptor", 2, func(rt *Runtime, _ Value, a []Value) Value {
		if p, ok := rt.getOwn(rt.ToObject(Arg(a, 0)), rt.toKey(Arg(a, 1))); ok {
			return rt.fromDescriptor(p)
		}
		return Undefined
	})
	c.Method(rt, "getOwnPropertyDescriptors", 1, func(rt *Runtime, _ Value, a []Value) Value {
		o, out := rt.ToObject(Arg(a, 0)), rt.Object()
		for _, k := range rt.ownKeys(o) {
			if p, ok := rt.getOwn(o, k); ok {
				rt.defineOwn(out, k, prop{rt.fromDescriptor(p), fAll})
			}
		}
		return objValue(out)
	})
	c.Method(rt, "getOwnPropertyNames", 1, func(rt *Runtime, _ Value, a []Value) Value {
		var out []Value
		for _, k := range rt.ownKeys(rt.ToObject(Arg(a, 0))) {
			if k.sym == nil {
				out = append(out, Str(k.s))
			}
		}
		return objValue(rt.NewArray(out))
	})
	c.Method(rt, "getOwnPropertySymbols", 1, func(rt *Runtime, _ Value, a []Value) Value {
		var out []Value
		for _, k := range rt.ownKeys(rt.ToObject(Arg(a, 0))) {
			if k.sym != nil {
				out = append(out, k.value())
			}
		}
		return objValue(rt.NewArray(out))
	})
	c.Method(rt, "is", 2, func(_ *Runtime, _ Value, a []Value) Value { return Bool(sameValue(Arg(a, 0), Arg(a, 1))) })
	c.Method(rt, "hasOwn", 2, func(rt *Runtime, _ Value, a []Value) Value {
		_, ok := rt.getOwn(rt.ToObject(Arg(a, 0)), rt.toKey(Arg(a, 1)))
		return Bool(ok)
	})
	for name, frozen := range map[string]bool{"freeze": true, "seal": false} {
		c.Method(rt, name, 1, func(rt *Runtime, _ Value, a []Value) Value {
			if o := Arg(a, 0).Object(); o != nil {
				rt.freeze(o, frozen)
			}
			return Arg(a, 0)
		})
	}
	for name, frozen := range map[string]bool{"isFrozen": true, "isSealed": false} {
		c.Method(rt, name, 1, func(rt *Runtime, _ Value, a []Value) Value {
			o := Arg(a, 0).Object()
			return Bool(o == nil || rt.isFrozen(o, frozen))
		})
	}
	c.Method(rt, "preventExtensions", 1, func(rt *Runtime, _ Value, a []Value) Value {
		if o := Arg(a, 0).Object(); o != nil {
			o.noExt = true
		}
		return Arg(a, 0)
	})
	c.Method(rt, "isExtensible", 1, func(rt *Runtime, _ Value, a []Value) Value {
		o := Arg(a, 0).Object()
		return Bool(o != nil && !o.noExt)
	})
	c.Method(rt, "fromEntries", 1, func(rt *Runtime, _ Value, a []Value) Value {
		o := rt.Object()
		rt.iterate(Arg(a, 0), func(e Value) bool {
			rt.defineOwn(o, rt.toKey(rt.getV(e, strKey("0"))), prop{rt.getV(e, strKey("1")), fAll})
			return true
		})
		return objValue(o)
	})
	c.Method(rt, "groupBy", 2, func(rt *Runtime, _ Value, a []Value) Value {
		o := rt.NewObject(nil)
		i := 0
		f := Arg(a, 1)
		rt.iterate(Arg(a, 0), func(v Value) bool {
			k := rt.toKey(rt.Call(f, Undefined, v, Int(i)))
			i++
			if g, ok := rt.getOwn(o, k); ok {
				g.v.Object().arr = append(g.v.Object().arr, v)
			} else {
				o.add(k, objValue(rt.NewArray([]Value{v})), fAll)
			}
			return true
		})
		return objValue(o)
	})
}

func (rt *Runtime) defineAll(o *Object, descs Value) {
	d := rt.ToObject(descs)
	for _, k := range rt.ownKeys(d) {
		if p, ok := rt.getOwn(d, k); ok && p.flags&fEnumerable != 0 {
			if !rt.defineFrom(o, k, rt.get(d, k, objValue(d))) {
				rt.Throw("TypeError", "Cannot redefine property: "+k.String())
			}
		}
	}
}

// StringArray creates an array of strings.
func (rt *Runtime) StringArray(l []string) *Object {
	out := make([]Value, len(l))
	for i, s := range l {
		out[i] = Str(s)
	}
	return rt.NewArray(out)
}

// ---- Function

// listArgs copies the elements of an array-like value.
func (rt *Runtime) listArgs(v Value) []Value {
	o := v.Object()
	if v.IsNullish() {
		return nil
	}
	if o == nil {
		rt.Throw("TypeError", "CreateListFromArrayLike called on non-object")
	}
	n := rt.length(o)
	out := make([]Value, n)
	for i := range out {
		out[i] = rt.index(o, i)
	}
	return out
}

func (rt *Runtime) initFunction() {
	p := rt.protos.Function
	p.lazy = true
	mk := func(rt *Runtime, a []Value, _ *Object) Value {
		var ps []string
		for i := 0; i < len(a)-1; i++ {
			ps = append(ps, rt.ToString(a[i]))
		}
		body := ""
		if len(a) > 0 {
			body = rt.ToString(a[len(a)-1])
		}
		v, err := rt.Run("(function anonymous("+strings.Join(ps, ",")+"\n) {\n"+body+"\n})", "<Function>")
		if err != nil {
			rt.rethrow(err)
		}
		return v
	}
	rt.classFor("Function", 1, p, mk, func(rt *Runtime, _ Value, a []Value) Value { return mk(rt, a, nil) })
	p.Method(rt, "call", 1, func(rt *Runtime, this Value, a []Value) Value {
		var rest []Value
		if len(a) > 1 {
			rest = a[1:]
		}
		return rt.Call(this, Arg(a, 0), rest...)
	})
	p.Method(rt, "apply", 2, func(rt *Runtime, this Value, a []Value) Value {
		return rt.Call(this, Arg(a, 0), rt.listArgs(Arg(a, 1))...)
	})
	p.Method(rt, "bind", 1, func(rt *Runtime, this Value, a []Value) Value {
		t := this.Object()
		if t == nil || !t.callable() {
			rt.Throw("TypeError", "Bind must be called on a function")
		}
		b := &boundData{target: t, this: Arg(a, 0)}
		if len(a) > 1 {
			b.args = append(b.args, a[1:]...)
		}
		name := rt.getV(this, strKey("name"))
		n := rt.ToInt(rt.getV(this, strKey("length"))) - len(b.args)
		d := &funcData{name: "bound ", n: max(n, 0), bound: b, noProto: true}
		if name.k == KString {
			d.name += name.str()
		}
		return objValue(&Object{proto: t.proto, class: "Function", lazy: true, fn: d})
	})
	p.Method(rt, "toString", 0, func(rt *Runtime, this Value, _ []Value) Value {
		o := this.Object()
		if o == nil || !o.callable() {
			rt.Throw("TypeError", "Function.prototype.toString requires that 'this' be a Function")
		}
		if o.fn != nil && o.fn.code != nil {
			return Str(o.fn.code.text)
		}
		name := ""
		if o.fn != nil {
			name = o.fn.name
		}
		return Str("function " + name + "() { [native code] }")
	})
	rt.hasInstance = rt.NewFunc("[Symbol.hasInstance]", 1, func(rt *Runtime, this Value, a []Value) Value {
		if !this.IsCallable() {
			return False
		}
		return Bool(rt.InstanceOf(Arg(a, 0), this))
	})
	p.define(symKey(symHasInstance), prop{objValue(rt.hasInstance), 0})
}

// rethrow raises a Go error from Run as a JavaScript exception.
func (rt *Runtime) rethrow(err error) {
	switch e := err.(type) {
	case *Error:
		panic(&Throw{e.Value})
	case *SyntaxError:
		rt.Throw("SyntaxError", e.Msg)
	case *ErrInterrupted:
		panic(&interrupted{e.Reason})
	}
	rt.Throw("Error", err.Error())
}

// ---- Error

func (rt *Runtime) initErrors() {
	rt.protos.errors = map[string]*Object{}
	var base *Object
	for _, name := range []string{"Error", "TypeError", "RangeError", "SyntaxError", "ReferenceError", "EvalError", "URIError", "AggregateError"} {
		mk := func(rt *Runtime, a []Value, nt *Object) Value {
			if name == "AggregateError" && len(a) > 0 {
				errs := a[0]
				o := rt.makeError(name, a[1:], nt)
				var list []Value
				rt.iterate(errs, func(v Value) bool { list = append(list, v); return true })
				o.define(strKey("errors"), prop{objValue(rt.NewArray(list)), fHidden})
				return objValue(o)
			}
			return objValue(rt.makeError(name, a, nt))
		}
		c, p := rt.NewClass(name, 1, base, mk, func(rt *Runtime, _ Value, a []Value) Value { return mk(rt, a, nil) })
		if base == nil {
			base = c
			rt.protos.Error = p
			c.Method(rt, "captureStackTrace", 1, func(rt *Runtime, _ Value, a []Value) Value {
				if o := Arg(a, 0).Object(); o != nil {
					rt.captureStack(o, rt.ToString(a[0]))
				}
				return Undefined
			})
			p.Method(rt, "toString", 0, func(rt *Runtime, this Value, _ []Value) Value {
				n, m := rt.getV(this, strKey("name")), rt.getV(this, strKey("message"))
				name, msg := "Error", ""
				if n.k != KUndefined {
					name = rt.ToString(n)
				}
				if m.k != KUndefined {
					msg = rt.ToString(m)
				}
				if name == "" || msg == "" {
					return Str(name + msg)
				}
				return Str(name + ": " + msg)
			})
		}
		p.Define(rt, "name", Str(name))
		p.Define(rt, "message", Str(""))
		rt.protos.errors[name] = p
	}
}

func (rt *Runtime) makeError(name string, a []Value, nt *Object) *Object {
	o := rt.NewObject(rt.protoFrom(nt, rt.protos.errors[name]))
	o.class = "Error"
	head := name
	if nt != nil && nt.fn != nil && nt.fn.name != "" {
		head = nt.fn.name
	}
	if m := Arg(a, 0); m.k != KUndefined {
		s := rt.ToString(m)
		o.define(strKey("message"), prop{Str(s), fHidden})
		head += ": " + s
	}
	if opt := Arg(a, 1).Object(); opt != nil && rt.hasProp(opt, strKey("cause")) {
		o.define(strKey("cause"), prop{opt.Get(rt, "cause"), fHidden})
	}
	rt.captureStack(o, head)
	return o
}

// ---- Symbol

func (rt *Runtime) initSymbol() {
	c, p := rt.NewClass("Symbol", 0, nil, nil, func(rt *Runtime, _ Value, a []Value) Value {
		s := &Symbol{}
		if d := Arg(a, 0); d.k != KUndefined {
			s.desc = rt.ToString(d)
		}
		return symValue(s)
	})
	rt.protos.Symbol = p
	for n, s := range map[string]*Symbol{"iterator": symIterator, "asyncIterator": symAsyncIterator, "hasInstance": symHasInstance,
		"toPrimitive": symToPrimitive, "toStringTag": symToStringTag, "species": symSpecies} {
		c.define(strKey(n), prop{symValue(s), 0})
	}
	c.Method(rt, "for", 1, func(rt *Runtime, _ Value, a []Value) Value {
		k := rt.ToString(Arg(a, 0))
		s := rt.symbols[k]
		if s == nil {
			s = &Symbol{desc: k}
			rt.symbols[k] = s
		}
		return symValue(s)
	})
	c.Method(rt, "keyFor", 1, func(rt *Runtime, _ Value, a []Value) Value {
		if v := Arg(a, 0); v.k == KSymbol && rt.symbols[v.sym().desc] == v.sym() {
			return Str(v.sym().desc)
		}
		return Undefined
	})
	self := func(rt *Runtime, v Value) *Symbol {
		if v.k == KSymbol {
			return v.sym()
		}
		if s, ok := dataOf[Value](v); ok && s.k == KSymbol {
			return s.sym()
		}
		rt.Throw("TypeError", "not a symbol")
		return nil
	}
	p.Method(rt, "toString", 0, func(rt *Runtime, this Value, _ []Value) Value {
		return Str("Symbol(" + self(rt, this).desc + ")")
	})
	p.Method(rt, "valueOf", 0, func(rt *Runtime, this Value, _ []Value) Value { return symValue(self(rt, this)) })
	p.Accessor(rt, "description", func(rt *Runtime, this Value) Value { return Str(self(rt, this).desc) }, nil)
	p.define(symKey(symToPrimitive), prop{objValue(rt.NewFunc("[Symbol.toPrimitive]", 1, func(rt *Runtime, this Value, _ []Value) Value {
		return symValue(self(rt, this))
	})), fConfigurable})
	rt.tag(p, "Symbol")
}

// ---- iterators and generators

func (rt *Runtime) initIterators() {
	self := func(name string, s *Symbol) prop {
		return prop{objValue(rt.NewFunc(name, 0, func(_ *Runtime, this Value, _ []Value) Value { return this })), fHidden}
	}
	_, ip := rt.NewClass("Iterator", 0, nil, func(rt *Runtime, _ []Value, nt *Object) Value {
		return objValue(rt.NewObject(rt.protoFrom(nt, rt.protos.Iterator)))
	}, nil)
	rt.protos.Iterator = ip
	ip.define(symKey(symIterator), self("[Symbol.iterator]", symIterator))
	rt.initIteratorHelpers(ip)

	ap := rt.NewObject(ip)
	rt.protos.ArrayIterator = ap
	ap.Method(rt, "next", 0, func(rt *Runtime, this Value, _ []Value) Value {
		f, ok := dataOf[func() (Value, bool)](this)
		if !ok {
			rt.Throw("TypeError", "next method called on incompatible receiver")
		}
		v, more := f()
		return rt.iterResult(v, !more)
	})
	rt.tag(ap, "Iterator")

	gp := rt.NewObject(ip)
	rt.protos.Generator = gp
	ag := rt.NewObject(rt.Object())
	rt.protos.AsyncGenerator = ag
	ag.define(symKey(symAsyncIterator), self("[Symbol.asyncIterator]", symAsyncIterator))
	for name, mode := range map[string]resumeMode{"next": rNext, "throw": rThrow, "return": rReturn} {
		gp.Method(rt, name, 1, func(rt *Runtime, this Value, a []Value) Value { return rt.generatorResume(this, mode, Arg(a, 0)) })
		ag.Method(rt, name, 1, func(rt *Runtime, this Value, a []Value) Value { return rt.asyncGenEnqueue(this, mode, Arg(a, 0)) })
	}
	rt.tag(gp, "Generator")
	rt.tag(ag, "AsyncGenerator")
}

func (rt *Runtime) initIteratorHelpers(ip *Object) {
	wrap := func(name string, f func(it *iterator, fn Value, i *int) func() (Value, bool)) {
		ip.Method(rt, name, 1, func(rt *Runtime, this Value, a []Value) Value {
			i := 0
			return rt.goIterator("Iterator Helper", f(rt.iteratorFrom(this), Arg(a, 0), &i))
		})
	}
	count := func(i *int) Value { *i++; return Int(*i - 1) }
	wrap("map", func(it *iterator, fn Value, i *int) func() (Value, bool) {
		return func() (Value, bool) {
			v, ok := it.step()
			if !ok {
				return Undefined, false
			}
			return rt.Call(fn, Undefined, v, count(i)), true
		}
	})
	wrap("filter", func(it *iterator, fn Value, i *int) func() (Value, bool) {
		return func() (Value, bool) {
			for v, ok := it.step(); ok; v, ok = it.step() {
				if rt.Call(fn, Undefined, v, count(i)).Truthy() {
					return v, true
				}
			}
			return Undefined, false
		}
	})
	wrap("take", func(it *iterator, n Value, i *int) func() (Value, bool) {
		left := rt.ToInt(n)
		return func() (Value, bool) {
			if left <= 0 {
				it.close()
				return Undefined, false
			}
			left--
			return it.step()
		}
	})
	wrap("drop", func(it *iterator, n Value, i *int) func() (Value, bool) {
		left := rt.ToInt(n)
		return func() (Value, bool) {
			for ; left > 0; left-- {
				if _, ok := it.step(); !ok {
					return Undefined, false
				}
			}
			return it.step()
		}
	})
	ip.Method(rt, "toArray", 0, func(rt *Runtime, this Value, _ []Value) Value {
		var out []Value
		it := rt.iteratorFrom(this)
		for v, ok := it.step(); ok; v, ok = it.step() {
			out = append(out, v)
		}
		return objValue(rt.NewArray(out))
	})
	ip.Method(rt, "forEach", 1, func(rt *Runtime, this Value, a []Value) Value {
		i := 0
		it := rt.iteratorFrom(this)
		for v, ok := it.step(); ok; v, ok = it.step() {
			rt.Call(Arg(a, 0), Undefined, v, count(&i))
		}
		return Undefined
	})
}

// ---- Reflect and Proxy

type proxyData struct{ target, handler *Object }

func (rt *Runtime) trap(o *Object, name string) (fn Value, h Value) {
	if o.proxy.handler == nil {
		rt.Throw("TypeError", "Cannot perform '"+name+"' on a proxy that has been revoked")
	}
	h = objValue(o.proxy.handler)
	fn = rt.get(o.proxy.handler, strKey(name), h)
	return
}

func (rt *Runtime) proxyGet(o *Object, k PropKey, recv Value) Value {
	if f, h := rt.trap(o, "get"); f.IsCallable() {
		return rt.Call(f, h, objValue(o.proxy.target), k.value(), recv)
	}
	return rt.get(o.proxy.target, k, recv)
}
func (rt *Runtime) proxySet(o *Object, k PropKey, v, recv Value) bool {
	if f, h := rt.trap(o, "set"); f.IsCallable() {
		return rt.Call(f, h, objValue(o.proxy.target), k.value(), v, recv).Truthy()
	}
	if recv.Object() == o {
		recv = objValue(o.proxy.target)
	}
	return rt.set(o.proxy.target, k, v, recv)
}
func (rt *Runtime) proxyHas(o *Object, k PropKey) bool {
	if f, h := rt.trap(o, "has"); f.IsCallable() {
		return rt.Call(f, h, objValue(o.proxy.target), k.value()).Truthy()
	}
	return rt.hasProp(o.proxy.target, k)
}
func (rt *Runtime) proxyDelete(o *Object, k PropKey) bool {
	if f, h := rt.trap(o, "deleteProperty"); f.IsCallable() {
		return rt.Call(f, h, objValue(o.proxy.target), k.value()).Truthy()
	}
	return rt.deleteProp(o.proxy.target, k)
}
func (rt *Runtime) proxyDefine(o *Object, k PropKey, p prop) bool {
	if f, h := rt.trap(o, "defineProperty"); f.IsCallable() {
		return rt.Call(f, h, objValue(o.proxy.target), k.value(), rt.fromDescriptor(p)).Truthy()
	}
	return rt.defineOwn(o.proxy.target, k, p)
}
func (rt *Runtime) proxyGetOwn(o *Object, k PropKey) (prop, bool) {
	if f, h := rt.trap(o, "getOwnPropertyDescriptor"); f.IsCallable() {
		d := rt.Call(f, h, objValue(o.proxy.target), k.value())
		if d.k != KObject {
			return prop{}, false
		}
		tmp := rt.NewObject(nil)
		rt.defineFrom(tmp, k, d)
		return tmp.vals[0], true
	}
	return rt.getOwn(o.proxy.target, k)
}
func (rt *Runtime) proxyKeys(o *Object) []PropKey {
	if f, h := rt.trap(o, "ownKeys"); f.IsCallable() {
		var out []PropKey
		for _, v := range rt.listArgs(rt.Call(f, h, objValue(o.proxy.target))) {
			out = append(out, rt.toKey(v))
		}
		return out
	}
	return rt.ownKeys(o.proxy.target)
}
func (rt *Runtime) proxyGetProto(o *Object) *Object {
	if f, h := rt.trap(o, "getPrototypeOf"); f.IsCallable() {
		return rt.Call(f, h, objValue(o.proxy.target)).Object()
	}
	return rt.getProto(o.proxy.target)
}
func (rt *Runtime) proxyCall(o *Object, this Value, args []Value) Value {
	if f, h := rt.trap(o, "apply"); f.IsCallable() {
		return rt.Call(f, h, objValue(o.proxy.target), this, objValue(rt.NewArray(append([]Value(nil), args...))))
	}
	return rt.call(o.proxy.target, this, args)
}
func (rt *Runtime) proxyConstruct(o *Object, args []Value, nt *Object) Value {
	if f, h := rt.trap(o, "construct"); f.IsCallable() {
		v := rt.Call(f, h, objValue(o.proxy.target), objValue(rt.NewArray(append([]Value(nil), args...))), objValue(nt))
		if v.k != KObject {
			rt.Throw("TypeError", "proxy [[Construct]] must return an object")
		}
		return v
	}
	if nt == o {
		nt = o.proxy.target
	}
	return rt.construct(o.proxy.target, args, nt)
}

func (rt *Runtime) initReflect() {
	mk := func(rt *Runtime, a []Value) *Object {
		t, h := Arg(a, 0).Object(), Arg(a, 1).Object()
		if t == nil || h == nil {
			rt.Throw("TypeError", "Cannot create proxy with a non-object as target or handler")
		}
		// proto stays nil: every prototype-sensitive path checks proxy first.
		return &Object{class: "Proxy", proxy: &proxyData{t, h}, isArr: false}
	}
	c, _ := rt.NewClass("Proxy", 2, nil, func(rt *Runtime, a []Value, _ *Object) Value { return objValue(mk(rt, a)) }, nil)
	c.Method(rt, "revocable", 2, func(rt *Runtime, _ Value, a []Value) Value {
		p, o := mk(rt, a), rt.Object()
		o.Set(rt, "proxy", objValue(p))
		o.Set(rt, "revoke", objValue(rt.NewFunc("", 0, func(*Runtime, Value, []Value) Value { p.proxy.handler = nil; return Undefined })))
		return objValue(o)
	})
	r := rt.Object()
	rt.tag(r, "Reflect")
	rt.Global.Define(rt, "Reflect", objValue(r))
	target := func(rt *Runtime, a []Value) *Object {
		o := Arg(a, 0).Object()
		if o == nil {
			rt.Throw("TypeError", "Reflect method called on non-object")
		}
		return o
	}
	r.Method(rt, "get", 2, func(rt *Runtime, _ Value, a []Value) Value {
		recv := Arg(a, 0)
		if len(a) > 2 {
			recv = a[2]
		}
		return rt.get(target(rt, a), rt.toKey(Arg(a, 1)), recv)
	})
	r.Method(rt, "set", 3, func(rt *Runtime, _ Value, a []Value) Value {
		recv := Arg(a, 0)
		if len(a) > 3 {
			recv = a[3]
		}
		return Bool(rt.set(target(rt, a), rt.toKey(Arg(a, 1)), Arg(a, 2), recv))
	})
	r.Method(rt, "has", 2, func(rt *Runtime, _ Value, a []Value) Value {
		return Bool(rt.hasProp(target(rt, a), rt.toKey(Arg(a, 1))))
	})
	r.Method(rt, "deleteProperty", 2, func(rt *Runtime, _ Value, a []Value) Value {
		return Bool(rt.deleteProp(target(rt, a), rt.toKey(Arg(a, 1))))
	})
	r.Method(rt, "ownKeys", 1, func(rt *Runtime, _ Value, a []Value) Value {
		var out []Value
		for _, k := range rt.ownKeys(target(rt, a)) {
			out = append(out, k.value())
		}
		return objValue(rt.NewArray(out))
	})
	r.Method(rt, "apply", 3, func(rt *Runtime, _ Value, a []Value) Value {
		return rt.Call(Arg(a, 0), Arg(a, 1), rt.listArgs(Arg(a, 2))...)
	})
	r.Method(rt, "construct", 2, func(rt *Runtime, _ Value, a []Value) Value {
		f := target(rt, a)
		nt := f
		if len(a) > 2 {
			nt = a[2].Object()
		}
		if !f.constructor() || nt == nil || !nt.constructor() {
			rt.Throw("TypeError", "Reflect.construct target is not a constructor")
		}
		return rt.construct(f, rt.listArgs(Arg(a, 1)), nt)
	})
	r.Method(rt, "getPrototypeOf", 1, func(rt *Runtime, _ Value, a []Value) Value { return objValue(rt.getProto(target(rt, a))) })
	r.Method(rt, "setPrototypeOf", 2, func(rt *Runtime, _ Value, a []Value) Value {
		return Bool(rt.setProto(target(rt, a), Arg(a, 1).Object()))
	})
	r.Method(rt, "defineProperty", 3, func(rt *Runtime, _ Value, a []Value) Value {
		return Bool(rt.defineFrom(target(rt, a), rt.toKey(Arg(a, 1)), Arg(a, 2)))
	})
	r.Method(rt, "getOwnPropertyDescriptor", 2, func(rt *Runtime, _ Value, a []Value) Value {
		if p, ok := rt.getOwn(target(rt, a), rt.toKey(Arg(a, 1))); ok {
			return rt.fromDescriptor(p)
		}
		return Undefined
	})
	r.Method(rt, "isExtensible", 1, func(rt *Runtime, _ Value, a []Value) Value { return Bool(!target(rt, a).noExt) })
	r.Method(rt, "preventExtensions", 1, func(rt *Runtime, _ Value, a []Value) Value { target(rt, a).noExt = true; return True })
}

// ---- global functions

const uriReserved = ";/?:@&=+$,#"
const uriMark = "-_.!~*'()"

func (rt *Runtime) encodeURI(s, keep string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0xed && i+1 < len(s) && s[i+1] >= 0xa0 {
			rt.Throw("URIError", "URI malformed")
		}
		if c < 128 && (isWord(rune(c)) && c != '_' || strings.IndexByte(keep, c) >= 0) {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(c)+256, 16)[1:]))
		}
	}
	return b.String()
}

func (rt *Runtime) decodeURI(s, keep string) string {
	if strings.IndexByte(s, '%') < 0 {
		return s
	}
	for _, c := range keep { // protect reserved characters
		h := "%" + strings.ToUpper(strconv.FormatInt(int64(c), 16))
		s = strings.ReplaceAll(s, h, "%25"+h[1:])
		s = strings.ReplaceAll(s, strings.ToLower(h), "%25"+strings.ToLower(h[1:]))
	}
	r, err := url.PathUnescape(s)
	if err != nil || strings.ToValidUTF8(r, "") != r {
		rt.Throw("URIError", "URI malformed")
	}
	return r
}

func (rt *Runtime) initGlobals() {
	g := rt.Global
	parseFloatFn := rt.NewFunc("parseFloat", 1, func(rt *Runtime, _ Value, a []Value) Value {
		return Number(parseFloatPrefix(rt.ToString(Arg(a, 0))))
	})
	parseIntFn := rt.NewFunc("parseInt", 2, func(rt *Runtime, _ Value, a []Value) Value {
		return Number(parseIntPrefix(rt.ToString(Arg(a, 0)), int(rt.toInt32(Arg(a, 1)))))
	})
	num := g.Get(rt, "Number").Object()
	for _, o := range []*Object{g, num} {
		o.Define(rt, "parseFloat", objValue(parseFloatFn))
		o.Define(rt, "parseInt", objValue(parseIntFn))
	}
	g.Method(rt, "isNaN", 1, func(rt *Runtime, _ Value, a []Value) Value { return Bool(math.IsNaN(rt.ToNumber(Arg(a, 0)))) })
	g.Method(rt, "isFinite", 1, func(rt *Runtime, _ Value, a []Value) Value {
		f := rt.ToNumber(Arg(a, 0))
		return Bool(!math.IsNaN(f) && !math.IsInf(f, 0))
	})
	g.Method(rt, "encodeURIComponent", 1, func(rt *Runtime, _ Value, a []Value) Value { return Str(rt.encodeURI(rt.ToString(Arg(a, 0)), uriMark)) })
	g.Method(rt, "encodeURI", 1, func(rt *Runtime, _ Value, a []Value) Value {
		return Str(rt.encodeURI(rt.ToString(Arg(a, 0)), uriMark+uriReserved))
	})
	g.Method(rt, "decodeURIComponent", 1, func(rt *Runtime, _ Value, a []Value) Value { return Str(rt.decodeURI(rt.ToString(Arg(a, 0)), "")) })
	g.Method(rt, "decodeURI", 1, func(rt *Runtime, _ Value, a []Value) Value {
		return Str(rt.decodeURI(rt.ToString(Arg(a, 0)), uriReserved))
	})
	g.Method(rt, "eval", 1, func(rt *Runtime, _ Value, a []Value) Value {
		v := Arg(a, 0)
		if v.k != KString {
			return v
		}
		r, err := rt.Run(v.str(), "<eval>")
		if err != nil {
			rt.rethrow(err)
		}
		return r
	})
	g.Method(rt, "queueMicrotask", 1, func(rt *Runtime, _ Value, a []Value) Value {
		f := Arg(a, 0)
		if !f.IsCallable() {
			rt.Throw("TypeError", "queueMicrotask callback must be a function")
		}
		rt.Enqueue(func() { rt.Call(f, Undefined) })
		return Undefined
	})
}

func parseFloatPrefix(s string) float64 {
	s = strings.TrimLeft(s, jsSpace)
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	if strings.HasPrefix(s[i:], "Infinity") {
		if s[0] == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	digits := func() bool {
		st := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > st
	}
	a := digits()
	if i < len(s) && s[i] == '.' {
		i++
		b := digits()
		if !a && !b {
			return math.NaN()
		}
	} else if !a {
		return math.NaN()
	}
	if i < len(s) && s[i]|0x20 == 'e' {
		save := i
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if !digits() {
			i = save
		}
	}
	f, _ := strconv.ParseFloat(strings.TrimSuffix(s[:i], "."), 64)
	return f
}

func parseIntPrefix(s string, radix int) float64 {
	s = trimJS(s)
	sign := 1.0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	if (radix == 0 || radix == 16) && len(s) > 1 && s[0] == '0' && s[1]|0x20 == 'x' {
		s, radix = s[2:], 16
	}
	if radix == 0 {
		radix = 10
	}
	if radix < 2 || radix > 36 {
		return math.NaN()
	}
	i := 0
	for i < len(s) {
		c, d := s[i], 99
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c|0x20 >= 'a' && c|0x20 <= 'z':
			d = int(c|0x20-'a') + 10
		}
		if d >= radix {
			break
		}
		i++
	}
	if i == 0 {
		return math.NaN()
	}
	return sign * parseRadix(s[:i], radix)
}
