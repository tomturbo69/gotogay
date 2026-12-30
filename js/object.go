package js

import (
	"math"
	"sort"
	"strconv"
)

// PropKey is a property name or a symbol.
type PropKey struct {
	s   string
	sym *Symbol
}

func strKey(s string) PropKey  { return PropKey{s: s} }
func symKey(s *Symbol) PropKey { return PropKey{sym: s} }

func (k PropKey) value() Value {
	if k.sym != nil {
		return symValue(k.sym)
	}
	return Str(k.s)
}

func (k PropKey) String() string {
	if k.sym != nil {
		if k.sym.private {
			return k.sym.desc
		}
		return "Symbol(" + k.sym.desc + ")"
	}
	return k.s
}

type propFlags uint8

const (
	fWritable propFlags = 1 << iota
	fEnumerable
	fConfigurable
	fAccessor // v.p holds *accessor

	fAll    = fWritable | fEnumerable | fConfigurable
	fHidden = fWritable | fConfigurable // built-in methods
)

type prop struct {
	v     Value
	flags propFlags
}

type accessor struct{ get, set *Object }

func (p *prop) acc() *accessor { return (*accessor)(p.v.p) }

// Exotic customises string-keyed access to an object. A false result falls
// through to ordinary properties.
type Exotic interface {
	GetOwn(rt *Runtime, key string) (Value, bool)
	SetOwn(rt *Runtime, key string, v Value) bool
	DeleteOwn(rt *Runtime, key string) bool
	Keys(rt *Runtime) []string
}

// Object is any JavaScript object. Properties are kept in insertion order in
// parallel slices, with a map once there are enough to make it worthwhile.
type Object struct {
	proto *Object
	class string // internal class, e.g. "Array", "Date", "Error"
	keys  []PropKey
	vals  []prop
	idx   map[PropKey]int
	arr   []Value // elements of arrays and arguments objects
	fn    *funcData
	proxy *proxyData
	ex    Exotic
	data  any

	isArr  bool
	noExt  bool // not extensible
	frozen bool // array elements are read-only
	lazy   bool // function whose standard properties are not yet created
}

const mapThreshold = 9

// Data returns the host value attached to the object.
func (o *Object) Data() any          { return o.data }
func (o *Object) SetData(v any)      { o.data = v }
func (o *Object) SetExotic(e Exotic) { o.ex = e }
func (o *Object) Value() Value       { return objValue(o) }
func (o *Object) Proto() *Object     { return o.proto }
func (o *Object) SetProto(p *Object) { o.proto = p }
func (o *Object) Class() string      { return o.class }
func (o *Object) SetClass(c string)  { o.class = c }

func (o *Object) callable() bool {
	return o.fn != nil || o.proxy != nil && o.proxy.target != nil && o.proxy.target.callable()
}

func (o *Object) find(k PropKey) int {
	if o.idx != nil {
		if i, ok := o.idx[k]; ok {
			return i
		}
		return -1
	}
	for i := range o.keys {
		if o.keys[i].sym == k.sym && o.keys[i].s == k.s {
			return i
		}
	}
	return -1
}

func (o *Object) add(k PropKey, v Value, f propFlags) {
	o.keys = append(o.keys, k)
	o.vals = append(o.vals, prop{v, f})
	if o.idx != nil {
		o.idx[k] = len(o.keys) - 1
	} else if len(o.keys) >= mapThreshold {
		o.idx = make(map[PropKey]int, 2*len(o.keys))
		for i, k := range o.keys {
			o.idx[k] = i
		}
	}
}

func (o *Object) removeAt(i int) {
	o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
	o.vals = append(o.vals[:i:i], o.vals[i+1:]...)
	if o.idx != nil {
		clear(o.idx)
		for i, k := range o.keys {
			o.idx[k] = i
		}
	}
}

// arrayIndex parses a canonical array index.
func arrayIndex(s string) (int, bool) {
	if len(s) == 0 || len(s) > 10 || s[0] < '0' || s[0] > '9' || s[0] == '0' && len(s) > 1 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, n < math.MaxUint32
}

func (rt *Runtime) toKey(v Value) PropKey {
	switch v.k {
	case KString:
		return PropKey{s: v.str()}
	case KSymbol:
		return PropKey{sym: v.sym()}
	case KNumber:
		return PropKey{s: numberToString(v.n)}
	case KObject:
		return rt.toKey(rt.toPrimitive(v, "string"))
	}
	return PropKey{s: rt.ToString(v)}
}

// getOwn returns an own property. Element and exotic properties are
// synthesised.
func (rt *Runtime) getOwn(o *Object, k PropKey) (prop, bool) {
	if o.proxy != nil {
		return rt.proxyGetOwn(o, k)
	}
	if o.lazy {
		rt.materialize(o)
	}
	if k.sym == nil {
		if o.arr != nil || o.isArr {
			if i, ok := arrayIndex(k.s); ok {
				if i < len(o.arr) && o.arr[i].k != kEmpty {
					f := fAll
					if o.frozen {
						f = fEnumerable
					}
					return prop{o.arr[i], f}, true
				}
				return prop{}, false
			}
			if o.isArr && k.s == "length" {
				f := fWritable
				if o.frozen {
					f = 0
				}
				return prop{Int(len(o.arr)), f}, true
			}
		}
		if o.ex != nil {
			if v, ok := o.ex.GetOwn(rt, k.s); ok {
				return prop{v, fAll}, true
			}
		}
	}
	if i := o.find(k); i >= 0 {
		return o.vals[i], true
	}
	return prop{}, false
}

func (rt *Runtime) get(o *Object, k PropKey, recv Value) Value {
	for ; o != nil; o = o.proto {
		if o.proxy != nil {
			return rt.proxyGet(o, k, recv)
		}
		if o.arr == nil && !o.isArr && o.ex == nil && !o.lazy {
			i := o.find(k)
			if i < 0 {
				continue
			}
			p := &o.vals[i]
			if p.flags&fAccessor == 0 {
				return p.v
			}
			return rt.callGetter(p, recv)
		}
		if p, ok := rt.getOwn(o, k); ok {
			if p.flags&fAccessor == 0 {
				return p.v
			}
			return rt.callGetter(&p, recv)
		}
	}
	return Undefined
}

func (rt *Runtime) callGetter(p *prop, recv Value) Value {
	if g := p.acc().get; g != nil {
		return rt.call(g, recv, nil)
	}
	return Undefined
}

// getV reads a property of any value.
func (rt *Runtime) getV(v Value, k PropKey) Value {
	switch v.k {
	case KObject:
		return rt.get(v.Object(), k, v)
	case KString:
		if k.sym == nil {
			if k.s == "length" {
				return Int(rt.strLen(v.str()))
			}
			if i, ok := arrayIndex(k.s); ok {
				if u, ok := rt.unitAt(v.str(), i); ok {
					return unitStr(u)
				}
				return Undefined
			}
		}
	case KUndefined, KNull:
		rt.Throw("TypeError", "Cannot read properties of "+rt.ToString(v)+" (reading '"+k.String()+"')")
	}
	return rt.get(rt.protoOf(v), k, v)
}

const maxArray = 1 << 28

// set assigns a property following the prototype chain. It reports failure
// for read-only targets.
func (rt *Runtime) set(o *Object, k PropKey, v Value, recv Value) bool {
	if o.proxy != nil {
		return rt.proxySet(o, k, v, recv)
	}
	if o.lazy {
		rt.materialize(o)
	}
	self := recv.k == KObject && recv.Object() == o
	if self {
		if k.sym == nil && (o.arr != nil || o.isArr) {
			if i, ok := arrayIndex(k.s); ok && (o.isArr || i < len(o.arr)) {
				return rt.setIndex(o, i, v)
			}
			if o.isArr && k.s == "length" {
				return rt.setLength(o, v)
			}
		}
		if k.sym == nil && o.ex != nil && o.ex.SetOwn(rt, k.s, v) {
			return true
		}
		if i := o.find(k); i >= 0 {
			p := &o.vals[i]
			if p.flags&(fAccessor|fWritable) == fWritable {
				p.v = v
				return true
			}
		}
	}
	for h := o; h != nil; h = h.proto {
		if h.proxy != nil {
			return rt.proxySet(h, k, v, recv)
		}
		if h != o && h.lazy {
			rt.materialize(h)
		}
		i := h.find(k)
		if i < 0 {
			continue
		}
		p := &h.vals[i]
		if p.flags&fAccessor != 0 {
			s := p.acc().set
			if s == nil {
				return false
			}
			rt.call(s, recv, []Value{v})
			return true
		}
		if p.flags&fWritable == 0 {
			return false
		}
		break
	}
	r := recv.Object()
	if r == nil {
		return false
	}
	if r != o {
		return rt.defineOwn(r, k, prop{v, fAll})
	}
	if o.noExt {
		return false
	}
	o.add(k, v, fAll)
	return true
}

func (rt *Runtime) setIndex(o *Object, i int, v Value) bool {
	switch {
	case o.frozen:
		return false
	case i < len(o.arr):
		if o.noExt && o.arr[i].k == kEmpty {
			return false
		}
		o.arr[i] = v
		return true
	case o.noExt:
		return false
	case i == len(o.arr):
		o.arr = append(o.arr, v)
		return true
	case i > maxArray || i > 1<<20 && i > 64*(len(o.arr)+1024):
		rt.Throw("RangeError", "Sparse arrays of this size are not supported")
	}
	for len(o.arr) < i {
		o.arr = append(o.arr, empty)
	}
	o.arr = append(o.arr, v)
	return true
}

func (rt *Runtime) setLength(o *Object, v Value) bool {
	f := rt.ToNumber(v)
	if f != math.Trunc(f) || f < 0 || f > math.MaxUint32 {
		rt.Throw("RangeError", "Invalid array length")
	}
	n := int(f)
	if o.frozen {
		return false
	}
	if n > maxArray {
		rt.Throw("RangeError", "Arrays of this size are not supported")
	}
	if n <= len(o.arr) {
		clear(o.arr[n:])
		o.arr = o.arr[:n]
		return true
	}
	old := len(o.arr)
	o.arr = append(o.arr, make([]Value, n-old)...)
	for i := old; i < n; i++ {
		o.arr[i] = empty
	}
	return true
}

// defineOwn creates or replaces an own property without consulting the
// prototype chain.
func (rt *Runtime) defineOwn(o *Object, k PropKey, p prop) bool {
	if o.proxy != nil {
		return rt.proxyDefine(o, k, p)
	}
	if o.lazy {
		rt.materialize(o)
	}
	if k.sym == nil && (o.isArr || o.arr != nil) {
		if i, ok := arrayIndex(k.s); ok && (o.isArr || i < len(o.arr)) {
			if p.flags&fAccessor != 0 {
				rt.Throw("TypeError", "Accessor properties on array elements are not supported")
			}
			return rt.setIndex(o, i, p.v)
		}
		if o.isArr && k.s == "length" {
			return rt.setLength(o, p.v)
		}
	}
	if k.sym == nil && o.ex != nil && p.flags&fAccessor == 0 && o.ex.SetOwn(rt, k.s, p.v) {
		return true
	}
	if i := o.find(k); i >= 0 {
		old := &o.vals[i]
		if old.flags&fConfigurable == 0 {
			// Only writable -> value change or -> read-only is allowed.
			if p.flags&fConfigurable != 0 || p.flags&fEnumerable != old.flags&fEnumerable || p.flags&fAccessor != old.flags&fAccessor {
				return false
			}
			if old.flags&fAccessor != 0 {
				return *p.acc() == *old.acc()
			}
			if old.flags&fWritable == 0 && (p.flags&fWritable != 0 || !sameValue(p.v, old.v)) {
				return false
			}
		}
		*old = p
		return true
	}
	if o.noExt {
		return false
	}
	o.add(k, p.v, p.flags)
	return true
}

func (rt *Runtime) deleteProp(o *Object, k PropKey) bool {
	if o.proxy != nil {
		return rt.proxyDelete(o, k)
	}
	if o.lazy {
		rt.materialize(o)
	}
	if k.sym == nil {
		if o.arr != nil || o.isArr {
			if i, ok := arrayIndex(k.s); ok {
				if i < len(o.arr) {
					if o.frozen {
						return false
					}
					o.arr[i] = empty
				}
				return true
			}
			if o.isArr && k.s == "length" {
				return false
			}
		}
		if o.ex != nil && o.ex.DeleteOwn(rt, k.s) {
			return true
		}
	}
	i := o.find(k)
	if i < 0 {
		return true
	}
	if o.vals[i].flags&fConfigurable == 0 {
		return false
	}
	o.removeAt(i)
	return true
}

func (rt *Runtime) hasProp(o *Object, k PropKey) bool {
	for ; o != nil; o = o.proto {
		if o.proxy != nil {
			return rt.proxyHas(o, k)
		}
		if _, ok := rt.getOwn(o, k); ok {
			return true
		}
	}
	return false
}

// ownKeys lists own property keys in specification order: indices, strings,
// then symbols.
func (rt *Runtime) ownKeys(o *Object) []PropKey {
	if o.proxy != nil {
		return rt.proxyKeys(o)
	}
	if o.lazy {
		rt.materialize(o)
	}
	var out []PropKey
	for i := range o.arr {
		if o.arr[i].k != kEmpty {
			out = append(out, strKey(strconv.Itoa(i)))
		}
	}
	if o.ex != nil {
		for _, k := range o.ex.Keys(rt) {
			out = append(out, strKey(k))
		}
	}
	type ik struct {
		i int
		k PropKey
	}
	var ints []ik
	for _, k := range o.keys {
		if k.sym == nil {
			if i, ok := arrayIndex(k.s); ok {
				ints = append(ints, ik{i, k})
			}
		}
	}
	sort.Slice(ints, func(a, b int) bool { return ints[a].i < ints[b].i })
	for _, x := range ints {
		out = append(out, x.k)
	}
	if o.isArr {
		out = append(out, strKey("length"))
	}
	for _, k := range o.keys {
		if k.sym == nil {
			if ints != nil {
				if _, ok := arrayIndex(k.s); ok {
					continue
				}
			}
			out = append(out, k)
		}
	}
	for _, k := range o.keys {
		if k.sym != nil && !k.sym.private {
			out = append(out, k)
		}
	}
	return out
}

// enumKeys lists own enumerable string keys.
func (rt *Runtime) enumKeys(o *Object) []string {
	var out []string
	for _, k := range rt.ownKeys(o) {
		if k.sym != nil {
			continue
		}
		if p, ok := rt.getOwn(o, k); ok && p.flags&fEnumerable != 0 {
			out = append(out, k.s)
		}
	}
	return out
}

func objValue(o *Object) Value {
	if o == nil {
		return Null
	}
	return Value{k: KObject, p: ptr(o)}
}

// ---- convenience API for host code

// Get reads a property.
func (o *Object) Get(rt *Runtime, name string) Value { return rt.get(o, strKey(name), objValue(o)) }

// Set assigns a property, ignoring failures.
func (o *Object) Set(rt *Runtime, name string, v Value) { rt.set(o, strKey(name), v, objValue(o)) }

// Define creates a non-enumerable property.
func (o *Object) Define(rt *Runtime, name string, v Value) {
	rt.defineOwn(o, strKey(name), prop{v, fHidden})
}

// Method defines a native method. n is its length property.
func (o *Object) Method(rt *Runtime, name string, n int, f NativeFunc) {
	rt.defineOwn(o, strKey(name), prop{rt.NewFunc(name, n, f).Value(), fHidden})
}

// SetTag names the class that Object.prototype.toString reports.
func (o *Object) SetTag(rt *Runtime, name string) {
	rt.defineOwn(o, PropKey{sym: symToStringTag}, prop{Str(name), 0})
}

// Accessor defines a getter and optional setter.
func (o *Object) Accessor(rt *Runtime, name string, get func(rt *Runtime, this Value) Value, set func(rt *Runtime, this, v Value)) {
	a := &accessor{}
	if get != nil {
		a.get = rt.NewFunc("get "+name, 0, func(rt *Runtime, this Value, _ []Value) Value { return get(rt, this) })
	}
	if set != nil {
		a.set = rt.NewFunc("set "+name, 1, func(rt *Runtime, this Value, args []Value) Value {
			set(rt, this, Arg(args, 0))
			return Undefined
		})
	}
	o.define(strKey(name), prop{accValue(a), fAccessor | fConfigurable | fEnumerable})
}

func (o *Object) define(k PropKey, p prop) {
	if i := o.find(k); i >= 0 {
		o.vals[i] = p
		return
	}
	o.add(k, p.v, p.flags)
}

// Elements returns the backing slice of an array, or nil.
func (o *Object) Elements() []Value {
	if o.isArr {
		return o.arr
	}
	return nil
}

// Arg returns args[i] or undefined.
func Arg(args []Value, i int) Value {
	if i < len(args) {
		return args[i]
	}
	return Undefined
}

// stringExotic exposes the characters of a boxed string.
type stringExotic string

func (s stringExotic) GetOwn(rt *Runtime, k string) (Value, bool) {
	if k == "length" {
		return Int(rt.strLen(string(s))), true
	}
	if i, ok := arrayIndex(k); ok {
		if u, ok := rt.unitAt(string(s), i); ok {
			return unitStr(u), true
		}
	}
	return Undefined, false
}
func (s stringExotic) SetOwn(rt *Runtime, k string, v Value) bool {
	_, ok := s.GetOwn(rt, k)
	return ok
}
func (s stringExotic) DeleteOwn(*Runtime, string) bool { return false }
func (s stringExotic) Keys(rt *Runtime) []string {
	var out []string
	for i := range rt.strLen(string(s)) {
		out = append(out, strconv.Itoa(i))
	}
	return out
}
