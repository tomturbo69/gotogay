package js

import (
	"math"
	"strconv"
	"strings"
)

// ---- String

func (rt *Runtime) thisStr(v Value, method string) string {
	if v.k == KString {
		return v.str()
	}
	if v.IsNullish() {
		rt.Throw("TypeError", "String.prototype."+method+" called on null or undefined")
	}
	return rt.ToString(v)
}

// indexOf finds sub in s from code unit position from.
func (rt *Runtime) indexOf(s, sub string, from int) int {
	n := rt.strLen(s)
	from = max(0, min(from, n))
	rest := rt.substr(s, from, n)
	i := strings.Index(rest, sub)
	if i < 0 {
		return -1
	}
	return from + byteToUnit(rest, i)
}

func (rt *Runtime) initString() {
	c, p := rt.NewClass("String", 1, nil, func(rt *Runtime, a []Value, nt *Object) Value {
		s := ""
		if len(a) > 0 {
			s = rt.ToString(a[0])
		}
		o := rt.ToObject(Str(s))
		o.proto = rt.protoFrom(nt, rt.protos.String)
		return objValue(o)
	}, func(rt *Runtime, _ Value, a []Value) Value {
		if len(a) == 0 {
			return Str("")
		}
		if a[0].k == KSymbol {
			return Str(symKey(a[0].sym()).String())
		}
		return Str(rt.ToString(a[0]))
	})
	rt.protos.String = p
	c.Method(rt, "fromCharCode", 1, func(rt *Runtime, _ Value, a []Value) Value {
		if len(a) == 1 {
			return unitStr(uint16(rt.toInt32(a[0])))
		}
		u := make([]uint16, len(a))
		for i, v := range a {
			u[i] = uint16(rt.toInt32(v))
		}
		return Str(fromUTF16(u))
	})
	c.Method(rt, "fromCodePoint", 1, func(rt *Runtime, _ Value, a []Value) Value {
		var b strBuf
		for _, v := range a {
			f := rt.ToNumber(v)
			if f != math.Trunc(f) || f < 0 || f > 0x10ffff {
				rt.Throw("RangeError", "Invalid code point "+rt.ToString(v))
			}
			b.rune(rune(f))
		}
		return Str(b.String())
	})
	c.Method(rt, "raw", 1, func(rt *Runtime, _ Value, a []Value) Value {
		raw := rt.ToObject(rt.getV(Arg(a, 0), strKey("raw")))
		var b strBuf
		for i, n := 0, rt.length(raw); i < n; i++ {
			b.str(rt.ToString(rt.index(raw, i)))
			if i+1 < n && i+1 < len(a) {
				b.str(rt.ToString(a[i+1]))
			}
		}
		return Str(b.String())
	})
	m := func(name string, n int, f func(s string, a []Value) Value) {
		p.Method(rt, name, n, func(rt *Runtime, this Value, a []Value) Value { return f(rt.thisStr(this, name), a) })
	}
	self := func(rt *Runtime, this Value, _ []Value) Value {
		if this.k == KString {
			return this
		}
		if v, ok := dataOf[Value](this); ok && v.k == KString {
			return v
		}
		rt.Throw("TypeError", "String.prototype.toString requires that 'this' be a String")
		return Undefined
	}
	p.Method(rt, "toString", 0, self)
	p.Method(rt, "valueOf", 0, self)
	m("charAt", 1, func(s string, a []Value) Value {
		if u, ok := rt.unitAt(s, rt.ToInt(Arg(a, 0))); ok {
			return unitStr(u)
		}
		return Str("")
	})
	m("at", 1, func(s string, a []Value) Value {
		i := rt.ToInt(Arg(a, 0))
		if i < 0 {
			i += rt.strLen(s)
		}
		if u, ok := rt.unitAt(s, i); ok {
			return unitStr(u)
		}
		return Undefined
	})
	m("charCodeAt", 1, func(s string, a []Value) Value {
		if u, ok := rt.unitAt(s, rt.ToInt(Arg(a, 0))); ok {
			return Int(int(u))
		}
		return nan
	})
	m("codePointAt", 1, func(s string, a []Value) Value {
		i := rt.ToInt(Arg(a, 0))
		u, ok := rt.unitAt(s, i)
		if !ok {
			return Undefined
		}
		if u&0xfc00 == 0xd800 {
			if v, ok := rt.unitAt(s, i+1); ok && v&0xfc00 == 0xdc00 {
				return Int(0x10000 + (int(u)-0xd800)<<10 + int(v) - 0xdc00)
			}
		}
		return Int(int(u))
	})
	m("indexOf", 1, func(s string, a []Value) Value {
		return Int(rt.indexOf(s, rt.ToString(Arg(a, 0)), rt.ToInt(Arg(a, 1))))
	})
	m("lastIndexOf", 1, func(s string, a []Value) Value {
		sub := rt.ToString(Arg(a, 0))
		if f := rt.ToNumber(Arg(a, 1)); f == f {
			s = rt.substr(s, 0, max(0, min(clampInt(f)+rt.strLen(sub), rt.strLen(s))))
		}
		i := strings.LastIndex(s, sub)
		if i < 0 {
			return Int(-1)
		}
		return Int(byteToUnit(s, i))
	})
	plain := func(v Value, name string) string {
		if _, ok := dataOf[*regexpObj](v); ok {
			rt.Throw("TypeError", "First argument to String.prototype."+name+" must not be a regular expression")
		}
		return rt.ToString(v)
	}
	m("includes", 1, func(s string, a []Value) Value {
		return Bool(rt.indexOf(s, plain(Arg(a, 0), "includes"), rt.ToInt(Arg(a, 1))) >= 0)
	})
	m("startsWith", 1, func(s string, a []Value) Value {
		n := rt.strLen(s)
		return Bool(strings.HasPrefix(rt.substr(s, max(0, min(n, rt.ToInt(Arg(a, 1)))), n), plain(Arg(a, 0), "startsWith")))
	})
	m("endsWith", 1, func(s string, a []Value) Value {
		n := rt.strLen(s)
		if v := Arg(a, 1); v.k != KUndefined {
			n = max(0, min(n, rt.ToInt(v)))
		}
		return Bool(strings.HasSuffix(rt.substr(s, 0, n), plain(Arg(a, 0), "endsWith")))
	})
	m("slice", 2, func(s string, a []Value) Value {
		n := rt.strLen(s)
		return Str(rt.substr(s, rt.relIndex(Arg(a, 0), n, 0), rt.relIndex(Arg(a, 1), n, n)))
	})
	m("substring", 2, func(s string, a []Value) Value {
		n := rt.strLen(s)
		i, j := max(0, min(n, rt.ToInt(Arg(a, 0)))), n
		if v := Arg(a, 1); v.k != KUndefined {
			j = max(0, min(n, rt.ToInt(v)))
		}
		return Str(rt.substr(s, min(i, j), max(i, j)))
	})
	m("substr", 2, func(s string, a []Value) Value {
		n := rt.strLen(s)
		i, l := rt.relIndex(Arg(a, 0), n, 0), n
		if v := Arg(a, 1); v.k != KUndefined {
			l = max(0, rt.ToInt(v))
		}
		return Str(rt.substr(s, i, min(n, i+min(l, n))))
	})
	for _, n := range []string{"toUpperCase", "toLocaleUpperCase"} {
		m(n, 0, func(s string, _ []Value) Value { return Str(Upper(s)) })
	}
	for _, n := range []string{"toLowerCase", "toLocaleLowerCase"} {
		m(n, 0, func(s string, _ []Value) Value { return Str(strings.ToLower(s)) })
	}
	m("trim", 0, func(s string, _ []Value) Value { return Str(trimJS(s)) })
	for _, n := range []string{"trimStart", "trimLeft"} {
		m(n, 0, func(s string, _ []Value) Value { return Str(strings.TrimLeft(s, jsSpace)) })
	}
	for _, n := range []string{"trimEnd", "trimRight"} {
		m(n, 0, func(s string, _ []Value) Value { return Str(strings.TrimRight(s, jsSpace)) })
	}
	pad := func(name string, start bool) {
		m(name, 2, func(s string, a []Value) Value {
			n, fill := rt.ToInt(Arg(a, 0))-rt.strLen(s), " "
			if v := Arg(a, 1); v.k != KUndefined {
				fill = rt.ToString(v)
			}
			if n <= 0 || fill == "" {
				return Str(s)
			}
			if n > maxString {
				rt.Throw("RangeError", "Invalid string length")
			}
			f := rt.substr(strings.Repeat(fill, n/rt.strLen(fill)+1), 0, n)
			if start {
				return Str(concat(f, s))
			}
			return Str(concat(s, f))
		})
	}
	pad("padStart", true)
	pad("padEnd", false)
	m("repeat", 1, func(s string, a []Value) Value {
		f := rt.ToNumber(Arg(a, 0))
		if f < 0 || math.IsInf(f, 0) || f*float64(len(s)) > maxString {
			rt.Throw("RangeError", "Invalid count value: "+rt.ToString(Arg(a, 0)))
		}
		return Str(strings.Repeat(s, clampInt(f)))
	})
	m("concat", 1, func(s string, a []Value) Value {
		for _, v := range a {
			s = concat(s, rt.ToString(v))
		}
		return Str(s)
	})
	m("localeCompare", 1, func(s string, a []Value) Value {
		t := rt.ToString(Arg(a, 0))
		if r := strings.Compare(collate(s), collate(t)); r != 0 {
			return Int(r)
		}
		// Lower case sorts before upper case, as in ICU.
		return Int(-strings.Compare(s, t))
	})
	m("normalize", 0, func(s string, a []Value) Value { return Str(s) })
	m("isWellFormed", 0, func(s string, a []Value) Value { return Bool(strings.ToValidUTF8(s, "") == s) })
	m("split", 2, func(s string, a []Value) Value {
		limit := math.MaxInt32
		if v := Arg(a, 1); v.k != KUndefined {
			limit = int(uint32(rt.toInt32(v)))
		}
		sep := Arg(a, 0)
		if re, ok := dataOf[*regexpObj](sep); ok {
			return objValue(rt.NewArray(rt.regexSplit(re, s, limit)))
		}
		if sep.k == KUndefined {
			return objValue(rt.NewArray([]Value{Str(s)}))
		}
		var out []Value
		if d := rt.ToString(sep); d == "" {
			for i, n := 0, rt.strLen(s); i < n && i < limit; i++ {
				u, _ := rt.unitAt(s, i)
				out = append(out, unitStr(u))
			}
		} else {
			for _, part := range strings.Split(s, d) {
				if len(out) >= limit {
					break
				}
				out = append(out, Str(part))
			}
		}
		return objValue(rt.NewArray(out))
	})
	replace := func(name string, all bool) {
		m(name, 2, func(s string, a []Value) Value {
			pat, rep := Arg(a, 0), Arg(a, 1)
			if re, ok := dataOf[*regexpObj](pat); ok {
				if all && !re.global {
					rt.Throw("TypeError", "replaceAll must be called with a global RegExp")
				}
				return Str(rt.regexReplace(pat.Object(), re, s, rep))
			}
			sub := rt.ToString(pat)
			fn := rep.IsCallable()
			tmpl := ""
			if !fn {
				tmpl = rt.ToString(rep)
			}
			var b strBuf
			at := 0
			for at <= len(s) {
				i := strings.Index(s[at:], sub)
				if i < 0 {
					break
				}
				i += at
				b.str(s[at:i])
				if fn {
					b.str(rt.ToString(rt.Call(rep, Undefined, Str(sub), Int(byteToUnit(s, i)), Str(s))))
				} else {
					b.str(expandTemplate(tmpl, sub, s[:i], s[i+len(sub):], nil, nil))
				}
				at = i + len(sub)
				if sub == "" {
					if at < len(s) {
						_, n := decodeRune(s[at:])
						b.str(s[at : at+n])
						at += n
					} else {
						at++
					}
				}
				if !all {
					break
				}
			}
			if at < len(s) {
				b.str(s[at:])
			}
			return Str(b.String())
		})
	}
	replace("replace", false)
	replace("replaceAll", true)
	m("match", 1, func(s string, a []Value) Value {
		o := rt.toRegExp(Arg(a, 0), "")
		re := o.data.(*regexpObj)
		if !re.global {
			return rt.regexExec(o, re, s)
		}
		var out []Value
		u := toUTF16(s)
		rt.eachMatch(re, u, func(c []int) bool { out = append(out, Str(fromUTF16(u[c[0]:c[1]]))); return true })
		o.Set(rt, "lastIndex", Int(0))
		if out == nil {
			return Null
		}
		return objValue(rt.NewArray(out))
	})
	m("matchAll", 1, func(s string, a []Value) Value {
		o := rt.toRegExp(Arg(a, 0), "g")
		re := o.data.(*regexpObj)
		if !re.global {
			rt.Throw("TypeError", "String.prototype.matchAll called with a non-global RegExp argument")
		}
		var list []Value
		u := toUTF16(s)
		rt.eachMatch(re, u, func(c []int) bool { list = append(list, rt.matchResult(re, s, u, c)); return true })
		i := 0
		return rt.goIterator("RegExp String Iterator", func() (Value, bool) {
			if i >= len(list) {
				return Undefined, false
			}
			i++
			return list[i-1], true
		})
	})
	m("search", 1, func(s string, a []Value) Value {
		re := rt.toRegExp(Arg(a, 0), "").data.(*regexpObj)
		if c := rt.regexSearch(re, toUTF16(s), 0); c != nil {
			return Int(c[0])
		}
		return Int(-1)
	})
	p.define(symKey(symIterator), prop{objValue(rt.NewFunc("[Symbol.iterator]", 0, func(rt *Runtime, this Value, _ []Value) Value {
		s, i := rt.thisStr(this, "[Symbol.iterator]"), 0
		return rt.goIterator("String Iterator", func() (Value, bool) {
			if i >= len(s) {
				return Undefined, false
			}
			_, n := decodeRune(s[i:])
			i += n
			return Str(s[i-n : i]), true
		})
	})), fHidden})
}

const maxString = 1 << 29

// Upper is strings.ToUpper plus the common one-to-many mapping of ß.
func Upper(s string) string { return strings.ToUpper(strings.ReplaceAll(s, "ß", "SS")) }

var accents = strings.NewReplacer("à", "a", "á", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ñ", "n", "ò", "o", "ó", "o", "ô", "o", "ö", "o", "õ", "o", "ù", "u", "ú", "u", "û", "u", "ü", "u", "ý", "y", "ÿ", "y")

// collate maps a string to an approximate primary collation key.
func collate(s string) string {
	s = strings.ToLower(s)
	if !isASCII(s) {
		s = accents.Replace(s)
	}
	b := []byte(s)
	for i, c := range b { // punctuation before digits before letters
		if c >= '[' && c <= '`' || c >= '{' && c <= '~' || c >= ':' && c <= '@' {
			b[i] = c%16 + 0x21
		}
	}
	return string(b)
}

// ---- RegExp

type regexpObj struct {
	src, flags     string
	re             *regex
	global, sticky bool
}

func (rt *Runtime) newRegExp(src, flags string) *Object {
	re, err := compileRegexp(src, flags)
	if err != nil {
		rt.Throw("SyntaxError", "Invalid regular expression: /"+src+"/: "+err.Error())
	}
	o := rt.NewObject(rt.protos.RegExp)
	o.class = "RegExp"
	o.data = &regexpObj{src, flags, re, strings.Contains(flags, "g"), strings.Contains(flags, "y")}
	o.add(strKey("lastIndex"), Int(0), fWritable)
	return o
}

func (rt *Runtime) toRegExp(v Value, flags string) *Object {
	if _, ok := dataOf[*regexpObj](v); ok {
		return v.Object()
	}
	if v.k == KUndefined {
		return rt.newRegExp("(?:)", flags)
	}
	return rt.newRegExp(rt.ToString(v), flags)
}

func (rt *Runtime) budget() {
	if r := recover(); r != nil {
		if _, ok := r.(regexBudget); ok {
			rt.Throw("RangeError", "Regular expression is too complex")
		}
		panic(r)
	}
}

func (rt *Runtime) regexSearch(re *regexpObj, u []uint16, from int) []int {
	defer rt.budget()
	if re.sticky {
		return re.re.match(u, from)
	}
	return re.re.search(u, from)
}

func (rt *Runtime) eachMatch(re *regexpObj, u []uint16, f func(c []int) bool) {
	for i := 0; i <= len(u); {
		c := rt.regexSearch(re, u, i)
		if c == nil || !f(c) {
			return
		}
		i = c[1]
		if c[1] == c[0] {
			i++
			if re.re.unicode && i < len(u) && u[i]&0xfc00 == 0xdc00 {
				i++
			}
		}
	}
}

func (rt *Runtime) matchResult(re *regexpObj, s string, u []uint16, c []int) Value {
	vals := make([]Value, re.re.groups)
	for g := range vals {
		if c[2*g] >= 0 && c[2*g+1] >= 0 {
			vals[g] = Str(fromUTF16(u[c[2*g]:c[2*g+1]]))
		}
	}
	a := rt.NewArray(vals)
	a.add(strKey("index"), Int(c[0]), fAll)
	a.add(strKey("input"), Str(s), fAll)
	a.add(strKey("groups"), rt.groups(re, vals), fAll)
	return objValue(a)
}

func (rt *Runtime) groups(re *regexpObj, vals []Value) Value {
	if len(re.re.nameIdx) == 0 {
		return Undefined
	}
	g := rt.NewObject(nil)
	for i, n := range re.re.names {
		if n != "" {
			g.add(strKey(n), vals[i], fAll)
		}
	}
	return objValue(g)
}

func (rt *Runtime) regexExec(o *Object, re *regexpObj, s string) Value {
	u := toUTF16(s)
	from := 0
	if re.global || re.sticky {
		from = rt.ToInt(o.Get(rt, "lastIndex"))
	}
	var c []int
	if from >= 0 && from <= len(u) {
		c = rt.regexSearch(re, u, from)
	}
	if re.global || re.sticky {
		end := 0
		if c != nil {
			end = c[1]
		}
		o.Set(rt, "lastIndex", Int(end))
	}
	if c == nil {
		return Null
	}
	return rt.matchResult(re, s, u, c)
}

func (rt *Runtime) regexSplit(re *regexpObj, s string, limit int) []Value {
	u := toUTF16(s)
	var out []Value
	if len(u) == 0 {
		if rt.regexSearch(re, u, 0) == nil {
			return []Value{Str(s)}
		}
		return nil
	}
	start := 0
	plain := *re
	plain.sticky = false
	rt.eachMatch(&plain, u, func(c []int) bool {
		if c[1] == c[0] && (c[0] == start || c[0] >= len(u)) {
			return true
		}
		out = append(out, Str(fromUTF16(u[start:c[0]])))
		for g := 1; g < re.re.groups; g++ {
			if c[2*g] >= 0 {
				out = append(out, Str(fromUTF16(u[c[2*g]:c[2*g+1]])))
			} else {
				out = append(out, Undefined)
			}
		}
		start = c[1]
		return len(out) < limit
	})
	out = append(out, Str(fromUTF16(u[start:])))
	return out[:min(len(out), limit)]
}

func (rt *Runtime) regexReplace(o *Object, re *regexpObj, s string, rep Value) string {
	u := toUTF16(s)
	fn, tmpl := rep.IsCallable(), ""
	if !fn {
		tmpl = rt.ToString(rep)
	}
	var b strBuf
	at := 0
	one := func(c []int) bool {
		b.str(fromUTF16(u[at:c[0]]))
		at = c[1]
		vals := make([]Value, re.re.groups)
		for g := range vals {
			if c[2*g] >= 0 {
				vals[g] = Str(fromUTF16(u[c[2*g]:c[2*g+1]]))
			}
		}
		if fn {
			args := append(vals, Int(c[0]), Str(s))
			if g := rt.groups(re, vals); g.k == KObject {
				args = append(args, g)
			}
			b.str(rt.ToString(rt.Call(rep, Undefined, args...)))
		} else if strings.IndexByte(tmpl, '$') < 0 {
			b.str(tmpl)
		} else {
			b.str(expandTemplate(tmpl, vals[0].str(), fromUTF16(u[:c[0]]), fromUTF16(u[c[1]:]), vals, re.re))
		}
		return re.global
	}
	if re.global {
		rt.eachMatch(re, u, one)
		o.Set(rt, "lastIndex", Int(0))
	} else {
		from := 0
		if re.sticky {
			from = rt.ToInt(o.Get(rt, "lastIndex"))
		}
		c := rt.regexSearch(re, u, from)
		if c != nil {
			one(c)
		}
	}
	b.str(fromUTF16(u[at:]))
	return b.String()
}

func expandTemplate(t, match, before, after string, groups []Value, re *regex) string {
	var b strBuf
	for i := 0; i < len(t); i++ {
		if t[i] != '$' || i+1 >= len(t) {
			b.byte(t[i])
			continue
		}
		i++
		switch c := t[i]; {
		case c == '$':
			b.byte('$')
		case c == '&':
			b.str(match)
		case c == '`':
			b.str(before)
		case c == '\'':
			b.str(after)
		case c >= '0' && c <= '9' && groups != nil:
			n, w := int(c-'0'), 1
			if i+1 < len(t) && t[i+1] >= '0' && t[i+1] <= '9' {
				if m := n*10 + int(t[i+1]-'0'); m > 0 && m < len(groups) {
					n, w = m, 2
				}
			}
			if n == 0 || n >= len(groups) {
				b.byte('$')
				b.byte(c)
				break
			}
			if groups[n].k == KString {
				b.str(groups[n].str())
			}
			i += w - 1
		case c == '<' && re != nil && len(re.nameIdx) > 0:
			end := strings.IndexByte(t[i:], '>')
			if end < 0 {
				b.str("$<")
				break
			}
			if g, ok := re.nameIdx[t[i+1:i+end]]; ok && groups[g].k == KString {
				b.str(groups[g].str())
			}
			i += end
		default:
			b.byte('$')
			b.byte(c)
		}
	}
	return b.String()
}

func (rt *Runtime) initRegExp() {
	mk := func(rt *Runtime, a []Value, nt *Object) Value {
		src, flags := "(?:)", ""
		if r, ok := dataOf[*regexpObj](Arg(a, 0)); ok {
			src, flags = r.src, r.flags
		} else if v := Arg(a, 0); v.k != KUndefined {
			if s := rt.ToString(v); s != "" {
				src = s
			}
		}
		if v := Arg(a, 1); v.k != KUndefined {
			flags = rt.ToString(v)
		}
		o := rt.newRegExp(src, flags)
		o.proto = rt.protoFrom(nt, o.proto)
		return objValue(o)
	}
	_, p := rt.NewClass("RegExp", 2, nil, mk, func(rt *Runtime, _ Value, a []Value) Value { return mk(rt, a, nil) })
	rt.protos.RegExp = p
	self := func(v Value) *regexpObj {
		r, ok := dataOf[*regexpObj](v)
		if !ok {
			rt.Throw("TypeError", "Receiver is not a RegExp")
		}
		return r
	}
	p.Method(rt, "exec", 1, func(rt *Runtime, this Value, a []Value) Value {
		return rt.regexExec(this.Object(), self(this), rt.ToString(Arg(a, 0)))
	})
	p.Method(rt, "test", 1, func(rt *Runtime, this Value, a []Value) Value {
		return Bool(rt.regexExec(this.Object(), self(this), rt.ToString(Arg(a, 0))).k != KNull)
	})
	p.Method(rt, "toString", 0, func(rt *Runtime, this Value, _ []Value) Value {
		r := self(this)
		return Str("/" + r.src + "/" + r.flags)
	})
	get := func(name string, f func(r *regexpObj) Value) {
		p.Accessor(rt, name, func(rt *Runtime, this Value) Value { return f(self(this)) }, nil)
	}
	get("source", func(r *regexpObj) Value { return Str(r.src) })
	get("flags", func(r *regexpObj) Value { return Str(r.flags) })
	for name, f := range map[string]string{"global": "g", "ignoreCase": "i", "multiline": "m", "sticky": "y", "unicode": "u", "dotAll": "s", "hasIndices": "d"} {
		get(name, func(r *regexpObj) Value { return Bool(strings.Contains(r.flags, f)) })
	}
}

// ---- JSON

type jsonParser struct {
	rt    *Runtime
	s     string
	i     int
	depth int
}

func (p *jsonParser) fail() {
	if p.i >= len(p.s) {
		p.rt.Throw("SyntaxError", "Unexpected end of JSON input")
	}
	r, _ := decodeRune(p.s[p.i:])
	p.rt.Throw("SyntaxError", "Unexpected token '"+string(r)+"' in JSON at position "+strconv.Itoa(p.i))
}

func (p *jsonParser) ws() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\n' || p.s[p.i] == '\r' || p.s[p.i] == '\t') {
		p.i++
	}
}

func (p *jsonParser) value() Value {
	p.ws()
	if p.i >= len(p.s) {
		p.fail()
	}
	if p.depth++; p.depth > 5000 {
		p.rt.Throw("RangeError", "JSON is nested too deeply")
	}
	defer func() { p.depth-- }()
	switch c := p.s[p.i]; {
	case c == '{':
		p.i++
		o := p.rt.Object()
		if p.ws(); p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			return objValue(o)
		}
		for {
			if p.ws(); p.i >= len(p.s) || p.s[p.i] != '"' {
				p.fail()
			}
			k := strKey(p.str())
			p.expect(':')
			v := p.value()
			o.define(k, prop{v, fAll})
			if !p.comma('}') {
				return objValue(o)
			}
		}
	case c == '[':
		p.i++
		var out []Value
		if p.ws(); p.i < len(p.s) && p.s[p.i] == ']' {
			p.i++
			return objValue(p.rt.NewArray(nil))
		}
		for {
			out = append(out, p.value())
			if !p.comma(']') {
				return objValue(p.rt.NewArray(out))
			}
		}
	case c == '"':
		return Str(p.str())
	case c == '-' || c >= '0' && c <= '9':
		start := p.i
		if c == '-' {
			p.i++
		}
		digits := func() {
			s := p.i
			for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
				p.i++
			}
			if p.i == s {
				p.fail()
			}
		}
		if p.i < len(p.s) && p.s[p.i] == '0' {
			p.i++
		} else {
			digits()
		}
		if p.i < len(p.s) && p.s[p.i] == '.' {
			p.i++
			digits()
		}
		if p.i < len(p.s) && p.s[p.i]|0x20 == 'e' {
			p.i++
			if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
				p.i++
			}
			digits()
		}
		f, _ := strconv.ParseFloat(p.s[start:p.i], 64)
		return Number(f)
	}
	for w, v := range map[string]Value{"true": True, "false": False, "null": Null} {
		if strings.HasPrefix(p.s[p.i:], w) {
			p.i += len(w)
			return v
		}
	}
	p.fail()
	return Undefined
}

func (p *jsonParser) expect(c byte) {
	if p.ws(); p.i >= len(p.s) || p.s[p.i] != c {
		p.fail()
	}
	p.i++
}

func (p *jsonParser) comma(end byte) bool {
	if p.ws(); p.i < len(p.s) && p.s[p.i] == end {
		p.i++
		return false
	}
	p.expect(',')
	return true
}

func (p *jsonParser) str() string {
	p.i++
	start := p.i
	for p.i < len(p.s) && p.s[p.i] != '"' && p.s[p.i] != '\\' && p.s[p.i] >= 0x20 {
		p.i++
	}
	if p.i < len(p.s) && p.s[p.i] == '"' {
		p.i++
		return p.s[start : p.i-1]
	}
	var b strBuf
	b.str(p.s[start:p.i])
	for {
		if p.i >= len(p.s) || p.s[p.i] < 0x20 {
			p.fail()
		}
		c := p.s[p.i]
		p.i++
		switch c {
		case '"':
			return b.String()
		case '\\':
			if p.i >= len(p.s) {
				p.fail()
			}
			e := p.s[p.i]
			p.i++
			switch e {
			case '"', '\\', '/':
				b.byte(e)
			case 'b':
				b.byte('\b')
			case 'f':
				b.byte('\f')
			case 'n':
				b.byte('\n')
			case 'r':
				b.byte('\r')
			case 't':
				b.byte('\t')
			case 'u':
				l := lexer{src: p.s, pos: p.i}
				r, ok := l.hex(4)
				if !ok {
					p.fail()
				}
				p.i = l.pos
				b.rune(r)
			default:
				p.i--
				p.fail()
			}
		default:
			b.byte(c)
		}
	}
}

// ParseJSON parses JSON text, throwing SyntaxError on malformed input.
func (rt *Runtime) ParseJSON(s string) Value {
	p := &jsonParser{rt: rt, s: s}
	v := p.value()
	if p.ws(); p.i < len(s) {
		p.fail()
	}
	return v
}

func jsonQuote(b *strBuf, s string) {
	b.byte('"')
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		surrogate := c == 0xed && i+2 < len(s) && s[i+1] >= 0xa0
		if c >= 0x20 && c != '"' && c != '\\' && !surrogate {
			continue
		}
		b.str(s[start:i])
		start = i + 1
		switch c {
		case '"', '\\':
			b.byte('\\')
			b.byte(c)
		case '\n':
			b.str(`\n`)
		case '\r':
			b.str(`\r`)
		case '\t':
			b.str(`\t`)
		case '\b':
			b.str(`\b`)
		case '\f':
			b.str(`\f`)
		default:
			r := rune(c)
			if surrogate {
				r, _ = decodeRune(s[i:])
				i += 2
				start = i + 1
			}
			h := strconv.FormatInt(int64(r)+0x10000, 16)
			b.str(`\u` + h[1:])
		}
	}
	b.str(s[start:])
	b.byte('"')
}

type jsonWriter struct {
	rt     *Runtime
	b      strBuf
	fn     Value
	allow  map[string]bool
	indent string
	cur    string
	stack  []*Object
}

func (w *jsonWriter) write(holder *Object, key string, v Value) bool {
	rt := w.rt
	if v.k == KObject {
		if f := rt.getV(v, strKey("toJSON")); f.IsCallable() {
			v = rt.Call(f, v, Str(key))
		}
	}
	if w.fn.k != KUndefined {
		if holder == nil {
			holder = rt.Object()
			holder.Set(rt, key, v)
		}
		v = rt.Call(w.fn, objValue(holder), Str(key), v)
	}
	if d, ok := dataOf[Value](v); ok && v.Object().class != "Symbol" {
		v = d
	}
	switch v.k {
	case KNull:
		w.b.str("null")
	case KBool:
		w.b.str(rt.ToString(v))
	case KNumber:
		if v.n != v.n || math.IsInf(v.n, 0) {
			w.b.str("null")
		} else {
			w.b.str(numberToString(v.n))
		}
	case KString:
		jsonQuote(&w.b, v.str())
	case KObject:
		o := v.Object()
		if o.callable() {
			return false
		}
		for _, s := range w.stack {
			if s == o {
				rt.Throw("TypeError", "Converting circular structure to JSON")
			}
		}
		if len(w.stack) > 2000 {
			rt.overflow()
		}
		w.stack = append(w.stack, o)
		outer := w.cur
		w.cur += w.indent
		if rt.isArray(v) {
			n := rt.length(o)
			w.b.byte('[')
			for i := range n {
				w.sep(i == 0)
				if !w.write(o, strconv.Itoa(i), rt.index(o, i)) {
					w.b.str("null")
				}
			}
			w.end(outer, n == 0)
			w.b.byte(']')
		} else {
			w.b.byte('{')
			first := true
			for _, k := range rt.enumKeys(o) {
				if w.allow != nil && !w.allow[k] {
					continue
				}
				mark := len(w.b.b)
				w.sep(first)
				jsonQuote(&w.b, k)
				w.b.byte(':')
				if w.indent != "" {
					w.b.byte(' ')
				}
				if !w.write(o, k, rt.get(o, strKey(k), v)) {
					w.b.b = w.b.b[:mark]
					continue
				}
				first = false
			}
			w.end(outer, first)
			w.b.byte('}')
		}
		w.cur = outer
		w.stack = w.stack[:len(w.stack)-1]
	default:
		return false
	}
	return true
}

func (w *jsonWriter) sep(first bool) {
	if !first {
		w.b.byte(',')
	}
	if w.indent != "" {
		w.b.str("\n" + w.cur)
	}
}

func (w *jsonWriter) end(outer string, none bool) {
	if w.indent != "" && !none {
		w.b.str("\n" + outer)
	}
}

// JSON serialises a value; ok is false when it has no JSON form.
func (rt *Runtime) JSON(v Value) (s string, ok bool) {
	w := &jsonWriter{rt: rt}
	ok = w.write(nil, "", v)
	return w.b.String(), ok
}

func (rt *Runtime) initJSON() {
	j := rt.Object()
	rt.tag(j, "JSON")
	rt.Global.Define(rt, "JSON", objValue(j))
	j.Method(rt, "parse", 2, func(rt *Runtime, _ Value, a []Value) Value {
		v := rt.ParseJSON(rt.ToString(Arg(a, 0)))
		f := Arg(a, 1)
		if !f.IsCallable() {
			return v
		}
		var walk func(holder *Object, key string) Value
		walk = func(holder *Object, key string) Value {
			v := holder.Get(rt, key)
			if o := v.Object(); o != nil {
				for _, k := range rt.enumKeys(o) {
					if n := walk(o, k); n.k == KUndefined {
						rt.deleteProp(o, strKey(k))
					} else {
						rt.defineOwn(o, strKey(k), prop{n, fAll})
					}
				}
			}
			return rt.Call(f, objValue(holder), Str(key), v)
		}
		root := rt.Object()
		root.Set(rt, "", v)
		return walk(root, "")
	})
	j.Method(rt, "stringify", 3, func(rt *Runtime, _ Value, a []Value) Value {
		w := &jsonWriter{rt: rt}
		if r := Arg(a, 1); r.IsCallable() {
			w.fn = r
		} else if rt.isArray(r) {
			w.allow = map[string]bool{}
			for _, k := range rt.listArgs(r) {
				w.allow[rt.ToString(k)] = true
			}
		}
		switch s := Arg(a, 2); s.k {
		case KNumber:
			w.indent = strings.Repeat(" ", max(0, min(10, int(s.n))))
		case KString:
			w.indent = s.str()[:min(10, len(s.str()))]
		}
		if !w.write(nil, "", Arg(a, 0)) {
			return Undefined
		}
		return Str(w.b.String())
	})
}
