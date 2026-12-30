package js

import (
	bin "encoding/binary"
	"math"
	"unsafe"
)

// hashKey is a comparable form of a Value under SameValueZero.
type hashKey struct {
	k Kind
	n float64
	s string
	p unsafe.Pointer
}

func keyOf(v Value) hashKey {
	switch v.k {
	case KString:
		return hashKey{k: KString, s: v.str()}
	case KNumber:
		if v.n != v.n {
			return hashKey{k: KNumber, s: "NaN"}
		}
		return hashKey{k: KNumber, n: v.n + 0} // merges -0 and 0
	case KBool:
		return hashKey{k: KBool, n: v.n}
	}
	return hashKey{k: v.k, p: v.p}
}

// orderedMap backs Map and Set. Deleted entries leave tombstones so that
// iteration stays valid while the collection is modified.
type orderedMap struct {
	idx  map[hashKey]int
	keys []Value
	vals []Value
	live int
	gen  int // bumped when compaction or clear renumbers entries
}

func newOrderedMap() *orderedMap { return &orderedMap{idx: map[hashKey]int{}} }

func (m *orderedMap) get(k Value) (Value, bool) {
	if i, ok := m.idx[keyOf(k)]; ok {
		return m.vals[i], true
	}
	return Undefined, false
}

func (m *orderedMap) set(k, v Value) {
	h := keyOf(k)
	if i, ok := m.idx[h]; ok {
		m.vals[i] = v
		return
	}
	if k.k == KNumber && k.n == 0 {
		k.n = 0
	}
	m.idx[h] = len(m.keys)
	m.keys, m.vals = append(m.keys, k), append(m.vals, v)
	m.live++
}

func (m *orderedMap) del(k Value) bool {
	h := keyOf(k)
	i, ok := m.idx[h]
	if !ok {
		return false
	}
	delete(m.idx, h)
	m.keys[i], m.vals[i] = empty, Undefined
	m.live--
	return true
}

func (m *orderedMap) clear() {
	for i := range m.keys {
		m.keys[i], m.vals[i] = empty, Undefined
	}
	clear(m.idx)
	m.live = 0
}

// iter returns a stepping function over live entries, including any added
// during iteration.
func (m *orderedMap) iter() func() (k, v Value, ok bool) {
	i := 0
	return func() (Value, Value, bool) {
		for i < len(m.keys) {
			i++
			if m.keys[i-1].k != kEmpty {
				return m.keys[i-1], m.vals[i-1], true
			}
		}
		return Undefined, Undefined, false
	}
}

func (rt *Runtime) initCollections() {
	coll := func(name string, isMap bool, proto **Object) {
		var p *Object
		c, p := rt.NewClass(name, 0, nil, func(rt *Runtime, a []Value, nt *Object) Value {
			o := rt.NewObject(rt.protoFrom(nt, *proto))
			m := newOrderedMap()
			o.class, o.data = name, m
			if src := Arg(a, 0); !src.IsNullish() {
				rt.iterate(src, func(v Value) bool {
					if isMap {
						if v.k != KObject {
							rt.Throw("TypeError", "Iterator value "+rt.ToString(v)+" is not an entry object")
						}
						m.set(rt.getV(v, strKey("0")), rt.getV(v, strKey("1")))
					} else {
						m.set(v, v)
					}
					return true
				})
			}
			return objValue(o)
		}, nil)
		*proto = p
		rt.tag(p, name)
		self := func(v Value) *orderedMap {
			m, ok := dataOf[*orderedMap](v)
			if !ok || v.Object().class != name {
				rt.Throw("TypeError", "Method "+name+".prototype called on incompatible receiver")
			}
			return m
		}
		p.Method(rt, "has", 1, func(_ *Runtime, this Value, a []Value) Value { _, ok := self(this).get(Arg(a, 0)); return Bool(ok) })
		p.Method(rt, "delete", 1, func(_ *Runtime, this Value, a []Value) Value { return Bool(self(this).del(Arg(a, 0))) })
		p.Method(rt, "clear", 0, func(_ *Runtime, this Value, _ []Value) Value { self(this).clear(); return Undefined })
		p.Accessor(rt, "size", func(_ *Runtime, this Value) Value { return Int(self(this).live) }, nil)
		p.Method(rt, "forEach", 1, func(rt *Runtime, this Value, a []Value) Value {
			next := self(this).iter()
			for k, v, ok := next(); ok; k, v, ok = next() {
				rt.Call(Arg(a, 0), Arg(a, 1), v, k, this)
			}
			return Undefined
		})
		iter := func(n string, f func(k, v Value) Value) {
			p.Method(rt, n, 0, func(rt *Runtime, this Value, _ []Value) Value {
				next := self(this).iter()
				return rt.goIterator(name+" Iterator", func() (Value, bool) {
					k, v, ok := next()
					if !ok {
						return Undefined, false
					}
					return f(k, v), true
				})
			})
		}
		iter("keys", func(k, _ Value) Value { return k })
		iter("values", func(_, v Value) Value { return v })
		iter("entries", func(k, v Value) Value { return objValue(rt.NewArray([]Value{k, v})) })
		def := "values"
		if isMap {
			def = "entries"
			p.Method(rt, "get", 1, func(_ *Runtime, this Value, a []Value) Value { v, _ := self(this).get(Arg(a, 0)); return v })
			p.Method(rt, "set", 2, func(_ *Runtime, this Value, a []Value) Value { self(this).set(Arg(a, 0), Arg(a, 1)); return this })
			c.Method(rt, "groupBy", 2, func(rt *Runtime, _ Value, a []Value) Value {
				m, i := newOrderedMap(), 0
				rt.iterate(Arg(a, 0), func(v Value) bool {
					k := rt.Call(Arg(a, 1), Undefined, v, Int(i))
					i++
					if g, ok := m.get(k); ok {
						g.Object().arr = append(g.Object().arr, v)
					} else {
						m.set(k, objValue(rt.NewArray([]Value{v})))
					}
					return true
				})
				o := rt.NewObject(*proto)
				o.class, o.data = name, m
				return objValue(o)
			})
		} else {
			p.Method(rt, "add", 1, func(_ *Runtime, this Value, a []Value) Value { self(this).set(Arg(a, 0), Arg(a, 0)); return this })
			setOp := func(n string, f func(a, b *orderedMap) []Value) {
				p.Method(rt, n, 1, func(rt *Runtime, this Value, a []Value) Value {
					r := newOrderedMap()
					for _, v := range f(self(this), self(Arg(a, 0))) {
						r.set(v, v)
					}
					o := rt.NewObject(*proto)
					o.class, o.data = name, r
					return objValue(o)
				})
			}
			pick := func(a, b *orderedMap, in bool) (out []Value) {
				next := a.iter()
				for k, _, ok := next(); ok; k, _, ok = next() {
					if _, has := b.get(k); has == in {
						out = append(out, k)
					}
				}
				return
			}
			setOp("intersection", func(a, b *orderedMap) []Value { return pick(a, b, true) })
			setOp("difference", func(a, b *orderedMap) []Value { return pick(a, b, false) })
			setOp("symmetricDifference", func(a, b *orderedMap) []Value { return append(pick(a, b, false), pick(b, a, false)...) })
			setOp("union", func(a, b *orderedMap) []Value {
				return append(pick(a, a, true), pick(b, a, false)...)
			})
			rel := func(n string, f func(a, b *orderedMap) bool) {
				p.Method(rt, n, 1, func(_ *Runtime, this Value, a []Value) Value { return Bool(f(self(this), self(Arg(a, 0)))) })
			}
			rel("isSubsetOf", func(a, b *orderedMap) bool { return len(pick(a, b, false)) == 0 })
			rel("isSupersetOf", func(a, b *orderedMap) bool { return len(pick(b, a, false)) == 0 })
			rel("isDisjointFrom", func(a, b *orderedMap) bool { return len(pick(a, b, true)) == 0 })
		}
		p.define(symKey(symIterator), p.vals[p.find(strKey(def))])
	}
	coll("Map", true, &rt.protos.Map)
	coll("Set", false, &rt.protos.Set)

	// Weak collections store their entries on the key object itself under a
	// private symbol, which gives ephemeron semantics without GC support.
	weak := func(name string, isMap bool) {
		var proto *Object
		_, p := rt.NewClass(name, 0, nil, func(rt *Runtime, a []Value, nt *Object) Value {
			o := rt.NewObject(rt.protoFrom(nt, proto))
			o.class, o.data = name, &Symbol{private: true}
			if src := Arg(a, 0); !src.IsNullish() {
				add := o.Get(rt, map[bool]string{true: "set", false: "add"}[isMap])
				rt.iterate(src, func(v Value) bool {
					if isMap {
						rt.Call(add, objValue(o), rt.getV(v, strKey("0")), rt.getV(v, strKey("1")))
					} else {
						rt.Call(add, objValue(o), v)
					}
					return true
				})
			}
			return objValue(o)
		}, nil)
		proto = p
		rt.tag(p, name)
		self := func(v Value) PropKey {
			s, ok := dataOf[*Symbol](v)
			if !ok {
				rt.Throw("TypeError", "Method "+name+".prototype called on incompatible receiver")
			}
			return symKey(s)
		}
		find := func(this Value, a []Value) (*Object, int) {
			k := self(this)
			if o := Arg(a, 0).Object(); o != nil {
				return o, o.find(k)
			}
			return nil, -1
		}
		put := func(this Value, a []Value, v Value) {
			o, i := find(this, a)
			if o == nil {
				rt.Throw("TypeError", "Invalid value used in "+name)
			}
			if i >= 0 {
				o.vals[i].v = v
			} else {
				o.add(self(this), v, fWritable|fConfigurable)
			}
		}
		p.Method(rt, "has", 1, func(_ *Runtime, this Value, a []Value) Value { _, i := find(this, a); return Bool(i >= 0) })
		p.Method(rt, "delete", 1, func(_ *Runtime, this Value, a []Value) Value {
			o, i := find(this, a)
			if i >= 0 {
				o.removeAt(i)
			}
			return Bool(i >= 0)
		})
		if isMap {
			p.Method(rt, "get", 1, func(_ *Runtime, this Value, a []Value) Value {
				if o, i := find(this, a); i >= 0 {
					return o.vals[i].v
				}
				return Undefined
			})
			p.Method(rt, "set", 2, func(_ *Runtime, this Value, a []Value) Value { put(this, a, Arg(a, 1)); return this })
		} else {
			p.Method(rt, "add", 1, func(_ *Runtime, this Value, a []Value) Value { put(this, a, True); return this })
		}
	}
	weak("WeakMap", true)
	weak("WeakSet", false)

	// WeakRef holds its target strongly; that is permitted by the standard.
	var wp *Object
	_, wp = rt.NewClass("WeakRef", 1, nil, func(rt *Runtime, a []Value, nt *Object) Value {
		if Arg(a, 0).k != KObject {
			rt.Throw("TypeError", "WeakRef: target must be an object")
		}
		o := rt.NewObject(rt.protoFrom(nt, wp))
		o.class, o.data = "WeakRef", a[0]
		return objValue(o)
	}, nil)
	wp.Method(rt, "deref", 0, func(_ *Runtime, this Value, _ []Value) Value { v, _ := dataOf[Value](this); return v })
}

// ---- ArrayBuffer and typed arrays

type arrayBuffer struct{ b []byte }

type typedArray struct {
	kind   *typedKind
	buf    *Object
	b      []byte // the viewed range
	off, n int
}

type typedKind struct {
	name string
	size int
	get  func(b []byte) float64
	set  func(b []byte, f float64)
}

func (t *typedArray) get(i int) Value {
	if i < 0 || i >= t.n {
		return Undefined
	}
	return Number(t.kind.get(t.b[i*t.kind.size:]))
}

func (t *typedArray) set(rt *Runtime, i int, v Value) {
	f := rt.ToNumber(v)
	if i >= 0 && i < t.n {
		t.kind.set(t.b[i*t.kind.size:], f)
	}
}

func (t *typedArray) GetOwn(_ *Runtime, k string) (Value, bool) {
	if i, ok := arrayIndex(k); ok && i < t.n {
		return t.get(i), true
	}
	return Undefined, false
}
func (t *typedArray) SetOwn(rt *Runtime, k string, v Value) bool {
	i, ok := arrayIndex(k)
	if ok {
		t.set(rt, i, v)
	}
	return ok
}
func (t *typedArray) DeleteOwn(_ *Runtime, k string) bool { _, ok := arrayIndex(k); return ok }
func (t *typedArray) Keys(*Runtime) []string {
	out := make([]string, t.n)
	for i := range out {
		out[i] = numberToString(float64(i))
	}
	return out
}

var le = bin.LittleEndian

func toUint(f float64) uint32 { return uint32(toInt32(f)) }

var typedKinds = []*typedKind{
	{"Int8Array", 1, func(b []byte) float64 { return float64(int8(b[0])) }, func(b []byte, f float64) { b[0] = byte(toUint(f)) }},
	{"Uint8Array", 1, func(b []byte) float64 { return float64(b[0]) }, func(b []byte, f float64) { b[0] = byte(toUint(f)) }},
	{"Uint8ClampedArray", 1, func(b []byte) float64 { return float64(b[0]) }, func(b []byte, f float64) {
		if f != f {
			f = 0
		}
		b[0] = byte(math.RoundToEven(math.Max(0, math.Min(255, f))))
	}},
	{"Int16Array", 2, func(b []byte) float64 { return float64(int16(le.Uint16(b))) }, func(b []byte, f float64) { le.PutUint16(b, uint16(toUint(f))) }},
	{"Uint16Array", 2, func(b []byte) float64 { return float64(le.Uint16(b)) }, func(b []byte, f float64) { le.PutUint16(b, uint16(toUint(f))) }},
	{"Int32Array", 4, func(b []byte) float64 { return float64(int32(le.Uint32(b))) }, func(b []byte, f float64) { le.PutUint32(b, toUint(f)) }},
	{"Uint32Array", 4, func(b []byte) float64 { return float64(le.Uint32(b)) }, func(b []byte, f float64) { le.PutUint32(b, toUint(f)) }},
	{"Float32Array", 4, func(b []byte) float64 { return float64(math.Float32frombits(le.Uint32(b))) }, func(b []byte, f float64) { le.PutUint32(b, math.Float32bits(float32(f))) }},
	{"Float64Array", 8, func(b []byte) float64 { return math.Float64frombits(le.Uint64(b)) }, func(b []byte, f float64) { le.PutUint64(b, math.Float64bits(f)) }},
}

func (rt *Runtime) newBuffer(b []byte) *Object {
	o := rt.NewObject(rt.protos.ArrayBuffer)
	o.class, o.data = "ArrayBuffer", &arrayBuffer{b}
	return o
}

// NewArrayBuffer wraps bytes for script use.
func (rt *Runtime) NewArrayBuffer(b []byte) *Object { return rt.newBuffer(b) }

// Bytes returns the contents of an ArrayBuffer or typed array.
func Bytes(v Value) ([]byte, bool) {
	if b, ok := dataOf[*arrayBuffer](v); ok {
		return b.b, true
	}
	if t, ok := dataOf[*typedArray](v); ok {
		return t.b, true
	}
	return nil, false
}

func (rt *Runtime) initTyped() {
	alloc := func(n float64) []byte {
		if n != n || n < 0 || n > 1<<30 {
			rt.Throw("RangeError", "Array buffer allocation failed")
		}
		return make([]byte, int(n))
	}
	bc, bp := rt.NewClass("ArrayBuffer", 1, nil, func(rt *Runtime, a []Value, nt *Object) Value {
		return objValue(rt.newBuffer(alloc(rt.ToNumber(Arg(a, 0)))))
	}, nil)
	rt.protos.ArrayBuffer = bp
	rt.tag(bp, "ArrayBuffer")
	buffer := func(v Value) *arrayBuffer {
		b, ok := dataOf[*arrayBuffer](v)
		if !ok {
			rt.Throw("TypeError", "Receiver is not an ArrayBuffer")
		}
		return b
	}
	bc.Method(rt, "isView", 1, func(_ *Runtime, _ Value, a []Value) Value { _, ok := dataOf[*typedArray](Arg(a, 0)); return Bool(ok) })
	bp.Accessor(rt, "byteLength", func(_ *Runtime, this Value) Value { return Int(len(buffer(this).b)) }, nil)
	bp.Method(rt, "slice", 2, func(rt *Runtime, this Value, a []Value) Value {
		b := buffer(this).b
		s, e := rt.relIndex(Arg(a, 0), len(b), 0), rt.relIndex(Arg(a, 1), len(b), len(b))
		return objValue(rt.newBuffer(append([]byte(nil), b[s:max(s, e)]...)))
	})

	// The shared prototype borrows the generic array methods.
	base := rt.NewObject(rt.protos.Object)
	ap := rt.protos.Array
	for _, n := range []string{"join", "indexOf", "lastIndexOf", "includes", "forEach", "some", "every", "find", "findIndex", "findLast",
		"findLastIndex", "reduce", "reduceRight", "fill", "reverse", "at", "keys", "values", "entries", "copyWithin", "toString"} {
		base.define(strKey(n), ap.vals[ap.find(strKey(n))])
	}
	base.define(symKey(symIterator), ap.vals[ap.find(symKey(symIterator))])
	self := func(v Value) *typedArray {
		t, ok := dataOf[*typedArray](v)
		if !ok {
			rt.Throw("TypeError", "this is not a typed array.")
		}
		return t
	}
	base.Accessor(rt, "length", func(_ *Runtime, this Value) Value { return Int(self(this).n) }, nil)
	base.Accessor(rt, "byteLength", func(_ *Runtime, this Value) Value { return Int(len(self(this).b)) }, nil)
	base.Accessor(rt, "byteOffset", func(_ *Runtime, this Value) Value { return Int(self(this).off) }, nil)
	base.Accessor(rt, "buffer", func(_ *Runtime, this Value) Value { return objValue(self(this).buf) }, nil)

	mk := func(k *typedKind, proto *Object, buf *Object, off, n int) *Object {
		o := rt.NewObject(proto)
		t := &typedArray{kind: k, buf: buf, b: buf.data.(*arrayBuffer).b[off : off+n*k.size], off: off, n: n}
		o.class, o.data, o.ex = k.name, t, t
		return o
	}
	protos := map[*typedKind]*Object{}
	fresh := func(k *typedKind, n int) *Object {
		return mk(k, protos[k], rt.newBuffer(alloc(float64(n)*float64(k.size))), 0, n)
	}
	base.Method(rt, "set", 1, func(rt *Runtime, this Value, a []Value) Value {
		t, off := self(this), rt.ToInt(Arg(a, 1))
		vals := rt.listArgs(objValue(rt.ToObject(Arg(a, 0))))
		if off < 0 || off+len(vals) > t.n {
			rt.Throw("RangeError", "offset is out of bounds")
		}
		for i, v := range vals {
			t.set(rt, off+i, v)
		}
		return Undefined
	})
	base.Method(rt, "subarray", 2, func(rt *Runtime, this Value, a []Value) Value {
		t := self(this)
		s, e := rt.relIndex(Arg(a, 0), t.n, 0), rt.relIndex(Arg(a, 1), t.n, t.n)
		return objValue(mk(t.kind, protos[t.kind], t.buf, t.off+s*t.kind.size, max(0, e-s)))
	})
	base.Method(rt, "slice", 2, func(rt *Runtime, this Value, a []Value) Value {
		t := self(this)
		s, e := rt.relIndex(Arg(a, 0), t.n, 0), rt.relIndex(Arg(a, 1), t.n, t.n)
		o := fresh(t.kind, max(0, e-s))
		copy(o.data.(*typedArray).b, t.b[s*t.kind.size:])
		return objValue(o)
	})
	derive := func(name string, f func(vals []Value, this Value, a []Value) []Value) {
		base.Method(rt, name, 1, func(rt *Runtime, this Value, a []Value) Value {
			t := self(this)
			out := f(rt.listArgs(this), this, a)
			o := fresh(t.kind, len(out))
			for i, v := range out {
				o.data.(*typedArray).set(rt, i, v)
			}
			return objValue(o)
		})
	}
	derive("map", func(vals []Value, this Value, a []Value) []Value {
		cb := rt.callback(a)
		for i, v := range vals {
			vals[i] = cb(v, i, this.Object())
		}
		return vals
	})
	derive("filter", func(vals []Value, this Value, a []Value) (out []Value) {
		cb := rt.callback(a)
		for i, v := range vals {
			if cb(v, i, this.Object()).Truthy() {
				out = append(out, v)
			}
		}
		return
	})
	base.Method(rt, "sort", 1, func(rt *Runtime, this Value, a []Value) Value {
		t, vals, cmp := self(this), rt.listArgs(this), Arg(a, 0)
		if cmp.k == KUndefined {
			cmp = objValue(rt.NewFunc("", 2, func(_ *Runtime, _ Value, a []Value) Value { return Number(a[0].n - a[1].n) }))
		}
		rt.sortValues(vals, cmp)
		for i, v := range vals {
			t.set(rt, i, v)
		}
		return this
	})

	for _, k := range typedKinds {
		c, p := rt.NewClass(k.name, 3, nil, func(rt *Runtime, a []Value, nt *Object) Value {
			proto := rt.protoFrom(nt, protos[k])
			src := Arg(a, 0)
			if src.k != KObject {
				n := clampInt(rt.ToNumber(src))
				if src.k == KUndefined {
					n = 0
				}
				o := fresh(k, n)
				o.proto = proto
				return objValue(o)
			}
			if b, ok := dataOf[*arrayBuffer](src); ok {
				off := rt.ToInt(Arg(a, 1))
				if off < 0 || off%k.size != 0 || off > len(b.b) {
					rt.Throw("RangeError", "start offset of "+k.name+" should be a multiple of its element size and in range")
				}
				n := (len(b.b) - off) / k.size
				if v := Arg(a, 2); v.k != KUndefined {
					if n = rt.ToInt(v); n < 0 || off+n*k.size > len(b.b) {
						rt.Throw("RangeError", "Invalid typed array length")
					}
				}
				return objValue(mk(k, proto, src.Object(), off, n))
			}
			var vals []Value
			if !rt.getV(src, symKey(symIterator)).IsNullish() {
				rt.iterate(src, func(v Value) bool { vals = append(vals, v); return true })
			} else {
				vals = rt.listArgs(src)
			}
			o := fresh(k, len(vals))
			o.proto = proto
			for i, v := range vals {
				o.data.(*typedArray).set(rt, i, v)
			}
			return objValue(o)
		}, nil)
		p.proto = base
		protos[k] = p
		rt.tag(p, k.name)
		for _, o := range []*Object{c, p} {
			o.define(strKey("BYTES_PER_ELEMENT"), prop{Int(k.size), 0})
		}
		from := func(rt *Runtime, this Value, a []Value) Value {
			return rt.construct(this.Object(), []Value{Arg(a, 0)}, this.Object())
		}
		c.Method(rt, "from", 1, from)
		c.Method(rt, "of", 0, func(rt *Runtime, this Value, a []Value) Value {
			return from(rt, this, []Value{objValue(rt.NewArray(append([]Value(nil), a...)))})
		})
	}
}
