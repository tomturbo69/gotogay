package js

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

func (rt *Runtime) length(o *Object) int {
	if o.isArr {
		return len(o.arr)
	}
	return max(0, rt.ToInt(rt.get(o, strKey("length"), objValue(o))))
}

func (rt *Runtime) index(o *Object, i int) Value {
	if i < len(o.arr) && o.arr[i].k != kEmpty {
		return o.arr[i]
	}
	return rt.get(o, strKey(strconv.Itoa(i)), objValue(o))
}

func (rt *Runtime) hasIndex(o *Object, i int) bool {
	if i < len(o.arr) && o.arr[i].k != kEmpty {
		return true
	}
	return rt.hasProp(o, strKey(strconv.Itoa(i)))
}

func (rt *Runtime) putIndex(o *Object, i int, v Value) {
	if !rt.set(o, strKey(strconv.Itoa(i)), v, objValue(o)) {
		rt.Throw("TypeError", "Cannot assign to read only property '"+strconv.Itoa(i)+"' of object")
	}
}

// relIndex resolves a relative index argument against length n.
func (rt *Runtime) relIndex(v Value, n, def int) int {
	if v.k == KUndefined {
		return def
	}
	i := rt.ToInt(v)
	if i < 0 {
		return max(0, n+i)
	}
	return min(i, n)
}

// mutable returns the receiver as a plain, writable array, or nil if the
// generic algorithm must be used.
func (rt *Runtime) mutable(this Value) *Object {
	if o := this.Object(); o != nil && o.isArr {
		if o.frozen || o.noExt {
			rt.Throw("TypeError", "Cannot modify a frozen, sealed or non-extensible array")
		}
		return o
	}
	return nil
}

func (rt *Runtime) isArray(v Value) bool {
	o := v.Object()
	for o != nil && o.proxy != nil {
		o = o.proxy.target
	}
	return o != nil && o.isArr
}

// callback is a validated function argument with its this value.
func (rt *Runtime) callback(a []Value) func(v Value, i int, o *Object) Value {
	f := Arg(a, 0)
	if !f.IsCallable() {
		rt.Throw("TypeError", rt.inspectShort(f)+" is not a function")
	}
	fn, this := f.Object(), Arg(a, 1)
	return func(v Value, i int, o *Object) Value {
		return rt.call(fn, this, []Value{v, Int(i), objValue(o)})
	}
}

func (rt *Runtime) sortValues(vals []Value, cmp Value) {
	if cmp.k != KUndefined && !cmp.IsCallable() {
		rt.Throw("TypeError", "The comparison function must be either a function or undefined")
	}
	// undefined sorts last; holes were removed by the caller.
	n := 0
	for _, v := range vals {
		if v.k != KUndefined {
			vals[n] = v
			n++
		}
	}
	for i := n; i < len(vals); i++ {
		vals[i] = Undefined
	}
	vals = vals[:n]
	if cmp.k == KUndefined {
		keys := make([]string, n)
		for i, v := range vals {
			keys[i] = rt.ToString(v)
		}
		sort.Stable(&byKey{keys, vals})
		return
	}
	f := cmp.Object()
	sort.SliceStable(vals, func(i, j int) bool {
		return rt.ToNumber(rt.call(f, Undefined, []Value{vals[i], vals[j]})) < 0
	})
}

type byKey struct {
	k []string
	v []Value
}

func (b *byKey) Len() int           { return len(b.k) }
func (b *byKey) Less(i, j int) bool { return compareStrings(b.k[i], b.k[j]) < 0 }
func (b *byKey) Swap(i, j int)      { b.k[i], b.k[j] = b.k[j], b.k[i]; b.v[i], b.v[j] = b.v[j], b.v[i] }

func (rt *Runtime) flatten(out []Value, o *Object, depth int) []Value {
	for i, n := 0, rt.length(o); i < n; i++ {
		if !rt.hasIndex(o, i) {
			continue
		}
		v := rt.index(o, i)
		if depth > 0 && rt.isArray(v) {
			out = rt.flatten(out, v.Object(), depth-1)
		} else {
			out = append(out, v)
		}
	}
	return out
}

func (rt *Runtime) initArray() {
	mk := func(rt *Runtime, a []Value, nt *Object) Value {
		o := rt.NewArray(nil)
		o.proto = rt.protoFrom(nt, rt.protos.Array)
		if len(a) == 1 && a[0].k == KNumber {
			rt.setLength(o, a[0])
		} else {
			o.arr = append(o.arr, a...)
		}
		return objValue(o)
	}
	// Array.prototype is itself an array.
	p := &Object{proto: rt.protos.Object, class: "Array", isArr: true}
	rt.protos.Array = p
	c := rt.classFor("Array", 1, p, mk, func(rt *Runtime, _ Value, a []Value) Value { return mk(rt, a, nil) })
	c.define(symKey(symSpecies), prop{accValue(&accessor{get: rt.NewFunc("get [Symbol.species]", 0, func(_ *Runtime, this Value, _ []Value) Value { return this })}), fAccessor | fConfigurable})
	c.Method(rt, "isArray", 1, func(rt *Runtime, _ Value, a []Value) Value { return Bool(rt.isArray(Arg(a, 0))) })
	c.Method(rt, "of", 0, func(rt *Runtime, _ Value, a []Value) Value { return objValue(rt.NewArray(append([]Value(nil), a...))) })
	c.Method(rt, "from", 1, func(rt *Runtime, this Value, a []Value) Value {
		src, f := Arg(a, 0), Arg(a, 1)
		if f.k != KUndefined && !f.IsCallable() {
			rt.Throw("TypeError", rt.inspectShort(f)+" is not a function")
		}
		var out []Value
		add := func(v Value) bool {
			if f.k != KUndefined {
				v = rt.Call(f, Arg(a, 2), v, Int(len(out)))
			}
			out = append(out, v)
			return true
		}
		if src.IsNullish() {
			rt.Throw("TypeError", rt.ToString(src)+" is not iterable")
		}
		if !rt.getV(src, symKey(symIterator)).IsNullish() {
			rt.iterate(src, add)
		} else {
			o := rt.ToObject(src)
			for i, n := 0, rt.length(o); i < n; i++ {
				add(rt.index(o, i))
			}
		}
		r := rt.NewArray(out)
		if t := this.Object(); t != nil && t.constructor() {
			r.proto = rt.protoFrom(t, r.proto)
		}
		return objValue(r)
	})

	m := func(name string, n int, f func(o *Object, a []Value) Value) {
		p.Method(rt, name, n, func(rt *Runtime, this Value, a []Value) Value { return f(rt.ToObject(this), a) })
	}
	arr := func(v []Value) Value { return objValue(rt.NewArray(v)) }

	p.Method(rt, "push", 1, func(rt *Runtime, this Value, a []Value) Value {
		if o := rt.mutable(this); o != nil {
			o.arr = append(o.arr, a...)
			return Int(len(o.arr))
		}
		o := rt.ToObject(this)
		n := rt.length(o)
		for i, v := range a {
			rt.putIndex(o, n+i, v)
		}
		o.Set(rt, "length", Int(n+len(a)))
		return Int(n + len(a))
	})
	p.Method(rt, "pop", 0, func(rt *Runtime, this Value, a []Value) Value {
		if o := rt.mutable(this); o != nil {
			n := len(o.arr)
			if n == 0 {
				return Undefined
			}
			v := rt.index(o, n-1)
			o.arr[n-1] = Undefined
			o.arr = o.arr[:n-1]
			return v
		}
		o := rt.ToObject(this)
		n := rt.length(o)
		if n == 0 {
			o.Set(rt, "length", Int(0))
			return Undefined
		}
		v := rt.index(o, n-1)
		rt.deleteProp(o, strKey(strconv.Itoa(n-1)))
		o.Set(rt, "length", Int(n-1))
		return v
	})
	splice := func(this Value, start, del int, ins []Value) []Value {
		if o := rt.mutable(this); o != nil {
			removed := append([]Value(nil), o.arr[start:start+del]...)
			if del == len(ins) {
				copy(o.arr[start:], ins)
				return removed
			}
			if start == 0 && len(ins) == 0 { // shift: keep amortised O(1)
				clear(o.arr[:del])
				o.arr = o.arr[del:]
				return removed
			}
			tail := o.arr[start+del:]
			if grow := len(ins) - del; grow > 0 {
				n := len(o.arr)
				o.arr = append(o.arr, make([]Value, grow)...)
				copy(o.arr[start+len(ins):], o.arr[start+del:n])
			} else {
				copy(o.arr[start+len(ins):], tail)
				n := len(o.arr) + grow
				clear(o.arr[n:])
				o.arr = o.arr[:n]
			}
			copy(o.arr[start:], ins)
			return removed
		}
		o := rt.ToObject(this)
		n := rt.length(o)
		all := make([]Value, n)
		for i := range all {
			all[i] = rt.index(o, i)
		}
		removed := append([]Value(nil), all[start:start+del]...)
		next := append(append(append([]Value(nil), all[:start]...), ins...), all[start+del:]...)
		for i, v := range next {
			rt.putIndex(o, i, v)
		}
		for i := len(next); i < n; i++ {
			rt.deleteProp(o, strKey(strconv.Itoa(i)))
		}
		o.Set(rt, "length", Int(len(next)))
		return removed
	}
	p.Method(rt, "shift", 0, func(rt *Runtime, this Value, a []Value) Value {
		if rt.length(rt.ToObject(this)) == 0 {
			return Undefined
		}
		v := splice(this, 0, 1, nil)[0]
		if v.k == kEmpty {
			v = Undefined
		}
		return v
	})
	p.Method(rt, "unshift", 1, func(rt *Runtime, this Value, a []Value) Value {
		splice(this, 0, 0, append([]Value(nil), a...))
		return Int(rt.length(rt.ToObject(this)))
	})
	spliceArgs := func(o *Object, a []Value) (start, del int, ins []Value) {
		n := rt.length(o)
		start = rt.relIndex(Arg(a, 0), n, 0)
		switch {
		case len(a) == 0:
		case len(a) == 1:
			del = n - start
		default:
			del = max(0, min(rt.ToInt(a[1]), n-start))
			ins = append(ins, a[2:]...)
		}
		return
	}
	p.Method(rt, "splice", 2, func(rt *Runtime, this Value, a []Value) Value {
		s, d, ins := spliceArgs(rt.ToObject(this), a)
		return arr(splice(this, s, d, ins))
	})
	m("toSpliced", 2, func(o *Object, a []Value) Value {
		s, d, ins := spliceArgs(o, a)
		all := rt.listArgs(objValue(o))
		return arr(append(append(append([]Value(nil), all[:s]...), ins...), all[s+d:]...))
	})
	m("slice", 2, func(o *Object, a []Value) Value {
		n := rt.length(o)
		s, e := rt.relIndex(Arg(a, 0), n, 0), rt.relIndex(Arg(a, 1), n, n)
		if s >= e {
			return arr(nil)
		}
		if o.isArr {
			return arr(append([]Value(nil), o.arr[s:e]...))
		}
		out := make([]Value, 0, e-s)
		for i := s; i < e; i++ {
			out = append(out, rt.index(o, i))
		}
		return arr(out)
	})
	m("concat", 1, func(o *Object, a []Value) Value {
		var out []Value
		for _, v := range append([]Value{objValue(o)}, a...) {
			if rt.isArray(v) {
				if x := v.Object(); x.isArr {
					out = append(out, x.arr...)
				} else {
					out = append(out, rt.listArgs(v)...)
				}
			} else {
				out = append(out, v)
			}
		}
		return arr(out)
	})
	joining := map[*Object]bool{} // cycles join as empty strings
	join := func(o *Object, sep string, str func(Value) string) string {
		if joining[o] {
			return ""
		}
		joining[o] = true
		defer delete(joining, o)
		var b strBuf
		for i, n := 0, rt.length(o); i < n; i++ {
			if i > 0 {
				b.str(sep)
			}
			if v := rt.index(o, i); !v.IsNullish() {
				b.str(str(v))
			}
		}
		return b.String()
	}
	m("join", 1, func(o *Object, a []Value) Value {
		sep := ","
		if s := Arg(a, 0); s.k != KUndefined {
			sep = rt.ToString(s)
		}
		return Str(join(o, sep, rt.ToString))
	})
	m("toString", 0, func(o *Object, a []Value) Value {
		if j := o.Get(rt, "join"); j.IsCallable() {
			return rt.Call(j, objValue(o))
		}
		return Str("[object Object]")
	})
	m("toLocaleString", 0, func(o *Object, a []Value) Value {
		return Str(join(o, ",", func(v Value) string { return rt.ToString(rt.Call(rt.getV(v, strKey("toLocaleString")), v)) }))
	})
	m("reverse", 0, func(o *Object, a []Value) Value {
		if rt.mutable(objValue(o)) != nil {
			for i, j := 0, len(o.arr)-1; i < j; i, j = i+1, j-1 {
				o.arr[i], o.arr[j] = o.arr[j], o.arr[i]
			}
			return objValue(o)
		}
		all := rt.listArgs(objValue(o))
		for i, v := range all {
			rt.putIndex(o, len(all)-1-i, v)
		}
		return objValue(o)
	})
	m("toReversed", 0, func(o *Object, a []Value) Value {
		all := rt.listArgs(objValue(o))
		for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
			all[i], all[j] = all[j], all[i]
		}
		return arr(all)
	})
	m("sort", 1, func(o *Object, a []Value) Value {
		var vals []Value
		n := rt.length(o)
		for i := range n {
			if rt.hasIndex(o, i) {
				vals = append(vals, rt.index(o, i))
			}
		}
		rt.sortValues(vals, Arg(a, 0))
		if rt.mutable(objValue(o)) != nil && len(o.arr) == n {
			for i := copy(o.arr, vals); i < n; i++ {
				o.arr[i] = empty
			}
			return objValue(o)
		}
		for i, v := range vals {
			rt.putIndex(o, i, v)
		}
		return objValue(o)
	})
	m("toSorted", 1, func(o *Object, a []Value) Value {
		all := rt.listArgs(objValue(o))
		rt.sortValues(all, Arg(a, 0))
		return arr(all)
	})
	m("with", 2, func(o *Object, a []Value) Value {
		all := rt.listArgs(objValue(o))
		i := rt.ToInt(Arg(a, 0))
		if i < 0 {
			i += len(all)
		}
		if i < 0 || i >= len(all) {
			rt.Throw("RangeError", "Invalid index : "+strconv.Itoa(i))
		}
		all[i] = Arg(a, 1)
		return arr(all)
	})
	m("fill", 1, func(o *Object, a []Value) Value {
		n := rt.length(o)
		for i, e := rt.relIndex(Arg(a, 1), n, 0), rt.relIndex(Arg(a, 2), n, n); i < e; i++ {
			if o.isArr && !o.frozen && !o.noExt {
				o.arr[i] = Arg(a, 0)
			} else {
				rt.putIndex(o, i, Arg(a, 0))
			}
		}
		return objValue(o)
	})
	m("at", 1, func(o *Object, a []Value) Value {
		i, n := rt.ToInt(Arg(a, 0)), rt.length(o)
		if i < 0 {
			i += n
		}
		if i < 0 || i >= n {
			return Undefined
		}
		return rt.index(o, i)
	})
	m("copyWithin", 2, func(o *Object, a []Value) Value {
		n := rt.length(o)
		to, s, e := rt.relIndex(Arg(a, 0), n, 0), rt.relIndex(Arg(a, 1), n, 0), rt.relIndex(Arg(a, 2), n, n)
		all := rt.listArgs(objValue(o))
		for i := s; i < e && to < n; i, to = i+1, to+1 {
			rt.putIndex(o, to, all[i])
		}
		return objValue(o)
	})
	m("indexOf", 1, func(o *Object, a []Value) Value {
		n := rt.length(o)
		for i := rt.relIndex(Arg(a, 1), n, 0); i < n; i++ {
			if rt.hasIndex(o, i) && strictEquals(rt.index(o, i), Arg(a, 0)) {
				return Int(i)
			}
		}
		return Int(-1)
	})
	m("lastIndexOf", 1, func(o *Object, a []Value) Value {
		n := rt.length(o)
		i := n - 1
		if len(a) > 1 {
			if k := rt.ToInt(a[1]); k < 0 {
				i = n + k
			} else {
				i = min(k, n-1)
			}
		}
		for ; i >= 0; i-- {
			if rt.hasIndex(o, i) && strictEquals(rt.index(o, i), Arg(a, 0)) {
				return Int(i)
			}
		}
		return Int(-1)
	})
	m("includes", 1, func(o *Object, a []Value) Value {
		n := rt.length(o)
		for i := rt.relIndex(Arg(a, 1), n, 0); i < n; i++ {
			if sameValueZero(rt.index(o, i), Arg(a, 0)) {
				return True
			}
		}
		return False
	})

	// each calls f for present elements until it returns false.
	each := func(o *Object, a []Value, f func(i int, v, r Value) bool) {
		cb := rt.callback(a)
		for i, n := 0, rt.length(o); i < n; i++ {
			if rt.hasIndex(o, i) {
				v := rt.index(o, i)
				if !f(i, v, cb(v, i, o)) {
					return
				}
			}
		}
	}
	m("forEach", 1, func(o *Object, a []Value) Value {
		each(o, a, func(int, Value, Value) bool { return true })
		return Undefined
	})
	m("map", 1, func(o *Object, a []Value) Value {
		out := make([]Value, rt.length(o))
		for i := range out {
			out[i] = empty
		}
		each(o, a, func(i int, _, r Value) bool { out[i] = r; return true })
		return arr(out)
	})
	m("filter", 1, func(o *Object, a []Value) Value {
		var out []Value
		each(o, a, func(_ int, v, r Value) bool {
			if r.Truthy() {
				out = append(out, v)
			}
			return true
		})
		return arr(out)
	})
	m("some", 1, func(o *Object, a []Value) Value {
		res := false
		each(o, a, func(_ int, _, r Value) bool { res = r.Truthy(); return !res })
		return Bool(res)
	})
	m("every", 1, func(o *Object, a []Value) Value {
		res := true
		each(o, a, func(_ int, _, r Value) bool { res = r.Truthy(); return res })
		return Bool(res)
	})
	find := func(name string, last, index bool) {
		m(name, 1, func(o *Object, a []Value) Value {
			cb := rt.callback(a)
			n := rt.length(o)
			for k := range n {
				i := k
				if last {
					i = n - 1 - k
				}
				v := rt.index(o, i)
				if cb(v, i, o).Truthy() {
					if index {
						return Int(i)
					}
					return v
				}
			}
			if index {
				return Int(-1)
			}
			return Undefined
		})
	}
	find("find", false, false)
	find("findIndex", false, true)
	find("findLast", true, false)
	find("findLastIndex", true, true)
	reduce := func(name string, right bool) {
		m(name, 1, func(o *Object, a []Value) Value {
			f := Arg(a, 0)
			if !f.IsCallable() {
				rt.Throw("TypeError", rt.inspectShort(f)+" is not a function")
			}
			n := rt.length(o)
			acc, have := Undefined, len(a) > 1
			if have {
				acc = a[1]
			}
			for k := range n {
				i := k
				if right {
					i = n - 1 - k
				}
				if !rt.hasIndex(o, i) {
					continue
				}
				if !have {
					acc, have = rt.index(o, i), true
					continue
				}
				acc = rt.call(f.Object(), Undefined, []Value{acc, rt.index(o, i), Int(i), objValue(o)})
			}
			if !have {
				rt.Throw("TypeError", "Reduce of empty array with no initial value")
			}
			return acc
		})
	}
	reduce("reduce", false)
	reduce("reduceRight", true)
	m("flat", 0, func(o *Object, a []Value) Value {
		d := 1
		if v := Arg(a, 0); v.k != KUndefined {
			d = int(math.Min(rt.ToNumber(v), 1000))
		}
		return arr(rt.flatten(nil, o, d))
	})
	m("flatMap", 1, func(o *Object, a []Value) Value {
		var out []Value
		each(o, a, func(_ int, _, r Value) bool {
			if rt.isArray(r) {
				out = rt.flatten(out, r.Object(), 0)
			} else {
				out = append(out, r)
			}
			return true
		})
		return arr(out)
	})
	iter := func(name string, f func(o *Object, i int) Value) *Object {
		m(name, 0, func(o *Object, a []Value) Value {
			i := 0
			return rt.goIterator("Array Iterator", func() (Value, bool) {
				if o == nil || i >= rt.length(o) {
					o = nil
					return Undefined, false
				}
				i++
				return f(o, i-1), true
			})
		})
		return p.vals[p.find(strKey(name))].v.Object()
	}
	iter("keys", func(o *Object, i int) Value { return Int(i) })
	iter("entries", func(o *Object, i int) Value { return arr([]Value{Int(i), rt.index(o, i)}) })
	rt.arrayValues = iter("values", func(o *Object, i int) Value { return rt.index(o, i) })
	p.define(symKey(symIterator), prop{objValue(rt.arrayValues), fHidden})
}

// ---- Number, Boolean, Math

func (rt *Runtime) thisNumber(v Value) float64 {
	if v.k == KNumber {
		return v.n
	}
	if d, ok := dataOf[Value](v); ok && d.k == KNumber {
		return d.n
	}
	rt.Throw("TypeError", "Number.prototype method called on incompatible receiver")
	return 0
}

func radixString(f float64, radix int) string {
	if radix == 10 || f != f || math.IsInf(f, 0) {
		return numberToString(f)
	}
	neg := f < 0
	f = math.Abs(f)
	ip, fp := math.Modf(f)
	var s string
	if ip < 1<<63 {
		s = strconv.FormatUint(uint64(ip), radix)
	} else {
		for ip >= 1 {
			d := math.Mod(ip, float64(radix))
			s = strconv.FormatInt(int64(d), radix) + s
			ip = math.Floor(ip / float64(radix))
		}
	}
	if fp > 0 {
		s += "."
		for i := 0; i < 52 && fp > 0; i++ {
			fp *= float64(radix)
			d := math.Floor(fp)
			s += strconv.FormatInt(int64(d), radix)
			fp -= d
		}
	}
	if neg {
		s = "-" + s
	}
	return s
}

// fixed formats with rounding of halves away from zero, as toFixed does for
// the exact binary value.
func fixed(f float64, d int) string {
	s := strconv.FormatFloat(f, 'f', d, 64)
	if strings.Trim(s, "-0.") == "" && !math.Signbit(f) {
		s = strings.TrimPrefix(s, "-")
	}
	// Exactly representable ties round to even in strconv.
	if scaled := math.Abs(f) * math.Pow(10, float64(d)); d <= 15 && scaled < 1<<52 && scaled-math.Floor(scaled) == 0.5 {
		if exact := strconv.FormatFloat(math.Abs(f), 'f', -1, 64); len(exact) > 0 && exact[len(exact)-1] == '5' && len(exact)-strings.IndexByte(exact, '.')-1 == d+1 &&
			new(bigTie).exact(f, d) {
			s = strconv.FormatFloat(math.Copysign((math.Floor(scaled)+1)/math.Pow(10, float64(d)), f), 'f', d, 64)
		}
	}
	return s
}

type bigTie struct{}

// exact reports whether f has at most d+1 decimal digits exactly, i.e. it is
// a true tie rather than a rounded representation of one.
func (*bigTie) exact(f float64, d int) bool {
	long := strconv.FormatFloat(math.Abs(f), 'f', 60, 64)
	return strings.Trim(long[strings.IndexByte(long, '.')+d+2:], "0") == ""
}

func groupThousands(s string) string {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	ip, fp, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range ip {
		if i > 0 && (len(ip)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if fp != "" {
		b.WriteString("." + fp)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// localeNumber formats in the en-US style with the common Intl options.
func (rt *Runtime) localeNumber(f float64, opt Value) string {
	switch {
	case f != f:
		return "NaN"
	case math.IsInf(f, 0):
		if f < 0 {
			return "-∞"
		}
		return "∞"
	}
	lo, hi, style, cur, group := 0, 3, "", "USD", true
	if o := opt.Object(); o != nil {
		str := func(n string) string {
			if v := o.Get(rt, n); v.k != KUndefined {
				return rt.ToString(v)
			}
			return ""
		}
		style = str("style")
		if c := str("currency"); c != "" {
			cur = strings.ToUpper(c)
		}
		if style == "currency" {
			lo, hi = 2, 2
		} else if style == "percent" {
			lo, hi = 0, 0
			f *= 100
		}
		if v := o.Get(rt, "minimumFractionDigits"); v.k != KUndefined {
			lo = min(100, max(0, rt.ToInt(v)))
			hi = max(hi, lo)
		}
		if v := o.Get(rt, "maximumFractionDigits"); v.k != KUndefined {
			hi = min(100, max(0, rt.ToInt(v)))
			lo = min(lo, hi)
		}
		if v := o.Get(rt, "useGrouping"); v.k == KBool {
			group = v.Truthy()
		}
	}
	s := fixed(f, hi)
	if hi > lo && strings.Contains(s, ".") {
		min := len(s) - (hi - lo)
		for len(s) > min && s[len(s)-1] == '0' {
			s = s[:len(s)-1]
		}
		s = strings.TrimSuffix(s, ".")
	}
	if group {
		s = groupThousands(s)
	}
	switch style {
	case "percent":
		s += "%"
	case "currency":
		sym := map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥", "INR": "₹", "CNY": "CN¥", "KRW": "₩"}[cur]
		if sym == "" {
			sym = cur + "\u00a0"
		}
		if strings.HasPrefix(s, "-") {
			s = "-" + sym + s[1:]
		} else {
			s = sym + s
		}
	}
	return s
}

func (rt *Runtime) initNumber() {
	conv := func(a []Value) Value {
		if len(a) == 0 {
			return Int(0)
		}
		return Number(rt.ToNumber(a[0]))
	}
	c, p := rt.NewClass("Number", 1, nil, func(rt *Runtime, a []Value, nt *Object) Value {
		o := rt.NewObject(rt.protoFrom(nt, rt.protos.Number))
		o.class, o.data = "Number", conv(a)
		return objValue(o)
	}, func(_ *Runtime, _ Value, a []Value) Value { return conv(a) })
	rt.protos.Number = p
	p.data = Int(0)
	for n, v := range map[string]float64{"MAX_SAFE_INTEGER": 1<<53 - 1, "MIN_SAFE_INTEGER": -(1<<53 - 1), "MAX_VALUE": math.MaxFloat64,
		"MIN_VALUE": 5e-324, "EPSILON": math.Pow(2, -52), "POSITIVE_INFINITY": math.Inf(1), "NEGATIVE_INFINITY": math.Inf(-1), "NaN": math.NaN()} {
		c.define(strKey(n), prop{Number(v), 0})
	}
	isInt := func(v Value) bool { return v.k == KNumber && v.n == math.Trunc(v.n) && !math.IsInf(v.n, 0) }
	c.Method(rt, "isInteger", 1, func(_ *Runtime, _ Value, a []Value) Value { return Bool(isInt(Arg(a, 0))) })
	c.Method(rt, "isSafeInteger", 1, func(_ *Runtime, _ Value, a []Value) Value {
		return Bool(isInt(Arg(a, 0)) && math.Abs(a[0].n) < 1<<53)
	})
	c.Method(rt, "isNaN", 1, func(_ *Runtime, _ Value, a []Value) Value { v := Arg(a, 0); return Bool(v.k == KNumber && v.n != v.n) })
	c.Method(rt, "isFinite", 1, func(_ *Runtime, _ Value, a []Value) Value {
		v := Arg(a, 0)
		return Bool(v.k == KNumber && v.n == v.n && !math.IsInf(v.n, 0))
	})
	p.Method(rt, "toString", 1, func(rt *Runtime, this Value, a []Value) Value {
		r := 10
		if v := Arg(a, 0); v.k != KUndefined {
			if r = rt.ToInt(v); r < 2 || r > 36 {
				rt.Throw("RangeError", "toString() radix must be between 2 and 36")
			}
		}
		return Str(radixString(rt.thisNumber(this), r))
	})
	p.Method(rt, "toLocaleString", 0, func(rt *Runtime, this Value, a []Value) Value {
		return Str(rt.localeNumber(rt.thisNumber(this), Arg(a, 1)))
	})
	p.Method(rt, "valueOf", 0, func(rt *Runtime, this Value, _ []Value) Value { return Number(rt.thisNumber(this)) })
	digits := func(v Value, lo, hi int, name string) int {
		d := rt.ToInt(v)
		if d < lo || d > hi {
			rt.Throw("RangeError", name+"() argument must be between "+strconv.Itoa(lo)+" and "+strconv.Itoa(hi))
		}
		return d
	}
	p.Method(rt, "toFixed", 1, func(rt *Runtime, this Value, a []Value) Value {
		f, d := rt.thisNumber(this), digits(Arg(a, 0), 0, 100, "toFixed")
		if f != f || math.Abs(f) >= 1e21 {
			return Str(numberToString(f))
		}
		return Str(fixed(f, d))
	})
	p.Method(rt, "toPrecision", 1, func(rt *Runtime, this Value, a []Value) Value {
		f := rt.thisNumber(this)
		if Arg(a, 0).k == KUndefined || f != f || math.IsInf(f, 0) {
			return Str(numberToString(f))
		}
		d := digits(a[0], 1, 100, "toPrecision")
		s := strconv.FormatFloat(f, 'e', d-1, 64)
		e, _ := strconv.Atoi(s[strings.IndexByte(s, 'e')+1:])
		if e < -6 || e >= d {
			return Str(jsExp(s))
		}
		return Str(strconv.FormatFloat(f, 'f', d-1-e, 64))
	})
	p.Method(rt, "toExponential", 1, func(rt *Runtime, this Value, a []Value) Value {
		d := -1
		if v := Arg(a, 0); v.k != KUndefined {
			d = digits(v, 0, 100, "toExponential")
		}
		f := rt.thisNumber(this)
		if f != f || math.IsInf(f, 0) {
			return Str(numberToString(f))
		}
		return Str(jsExp(strconv.FormatFloat(f, 'e', d, 64)))
	})

	_, bp := rt.NewClass("Boolean", 1, nil, func(rt *Runtime, a []Value, nt *Object) Value {
		o := rt.NewObject(rt.protoFrom(nt, rt.protos.Boolean))
		o.class, o.data = "Boolean", Bool(Arg(a, 0).Truthy())
		return objValue(o)
	}, func(_ *Runtime, _ Value, a []Value) Value { return Bool(Arg(a, 0).Truthy()) })
	rt.protos.Boolean = bp
	self := func(v Value) Value {
		if d, ok := dataOf[Value](v); ok {
			return d
		}
		return v
	}
	bp.Method(rt, "toString", 0, func(rt *Runtime, this Value, _ []Value) Value { return Str(rt.ToString(self(this))) })
	bp.Method(rt, "valueOf", 0, func(_ *Runtime, this Value, _ []Value) Value { return self(this) })
}

// jsExp rewrites Go's exponent format ("e+07") to JavaScript's ("e+7").
func jsExp(s string) string {
	i := strings.IndexByte(s, 'e')
	exp := strings.TrimLeft(s[i+2:], "0")
	if exp == "" {
		exp = "0"
	}
	return s[:i+2] + exp
}

func (rt *Runtime) random() float64 {
	rt.rng ^= rt.rng << 13
	rt.rng ^= rt.rng >> 7
	rt.rng ^= rt.rng << 17
	return float64(rt.rng>>11) / (1 << 53)
}

func (rt *Runtime) initMath() {
	m := rt.Object()
	rt.tag(m, "Math")
	rt.Global.Define(rt, "Math", objValue(m))
	for n, v := range map[string]float64{"PI": math.Pi, "E": math.E, "LN2": math.Ln2, "LN10": math.Ln10, "LOG2E": math.Log2E,
		"LOG10E": math.Log10E, "SQRT2": math.Sqrt2, "SQRT1_2": math.Sqrt2 / 2} {
		m.define(strKey(n), prop{Number(v), 0})
	}
	for n, f := range map[string]func(float64) float64{
		"abs": math.Abs, "floor": math.Floor, "ceil": math.Ceil, "trunc": math.Trunc, "sqrt": math.Sqrt, "cbrt": math.Cbrt,
		"sin": math.Sin, "cos": math.Cos, "tan": math.Tan, "asin": math.Asin, "acos": math.Acos, "atan": math.Atan,
		"sinh": math.Sinh, "cosh": math.Cosh, "tanh": math.Tanh, "asinh": math.Asinh, "acosh": math.Acosh, "atanh": math.Atanh,
		"exp": math.Exp, "expm1": math.Expm1, "log": math.Log, "log2": math.Log2, "log10": math.Log10, "log1p": math.Log1p,
		"fround": func(x float64) float64 { return float64(float32(x)) },
		"round": func(x float64) float64 {
			if math.Abs(x) >= 1<<52 || x != x {
				return x
			}
			r := math.Floor(x)
			if x-r >= 0.5 {
				r++
			}
			return math.Copysign(r, x)
		},
		"sign": func(x float64) float64 {
			if x > 0 {
				return 1
			} else if x < 0 {
				return -1
			}
			return x
		},
		"clz32": func(x float64) float64 {
			n := 0
			for v := uint32(toInt32(x)); n < 32 && v&(1<<31) == 0; v <<= 1 {
				n++
			}
			return float64(n)
		},
	} {
		m.Method(rt, n, 1, func(rt *Runtime, _ Value, a []Value) Value {
			if len(a) > 0 && a[0].k == KNumber {
				return Number(f(a[0].n))
			}
			return Number(f(rt.ToNumber(Arg(a, 0))))
		})
	}
	fold := func(name string, start float64, f func(a, b float64) float64) {
		m.Method(rt, name, 2, func(rt *Runtime, _ Value, a []Value) Value {
			r := start
			for _, v := range a {
				r = f(r, rt.ToNumber(v))
			}
			return Number(r)
		})
	}
	fold("max", math.Inf(-1), func(a, b float64) float64 { return math.Max(a, b) })
	fold("min", math.Inf(1), func(a, b float64) float64 { return math.Min(a, b) })
	fold("hypot", 0, math.Hypot)
	m.Method(rt, "atan2", 2, func(rt *Runtime, _ Value, a []Value) Value {
		return Number(math.Atan2(rt.ToNumber(Arg(a, 0)), rt.ToNumber(Arg(a, 1))))
	})
	m.Method(rt, "pow", 2, func(rt *Runtime, _ Value, a []Value) Value {
		return Number(jsPow(rt.ToNumber(Arg(a, 0)), rt.ToNumber(Arg(a, 1))))
	})
	m.Method(rt, "imul", 2, func(rt *Runtime, _ Value, a []Value) Value {
		return Number(float64(rt.toInt32(Arg(a, 0)) * rt.toInt32(Arg(a, 1))))
	})
	m.Method(rt, "random", 0, func(rt *Runtime, _ Value, _ []Value) Value { return Number(rt.random()) })
}
