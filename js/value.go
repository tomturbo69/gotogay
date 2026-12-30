package js

import (
	"math"
	"strconv"
	"strings"
	"unsafe"
)

type Kind uint8

const (
	KUndefined Kind = iota
	KNull
	KBool
	KNumber
	KString
	KSymbol
	KObject
	kEmpty // array hole or uninitialised binding; never visible to scripts
)

// Value is a JavaScript value. For strings, p points at the bytes and n holds
// the length.
type Value struct {
	k Kind
	n float64
	p unsafe.Pointer
}

type Symbol struct {
	desc    string
	private bool // a class private name
}

var (
	Undefined = Value{}
	Null      = Value{k: KNull}
	True      = Value{k: KBool, n: 1}
	False     = Value{k: KBool}
	empty     = Value{k: kEmpty}
	nan       = Number(math.NaN())
)

func Number(f float64) Value { return Value{k: KNumber, n: f} }
func Int(i int) Value        { return Value{k: KNumber, n: float64(i)} }
func Bool(b bool) Value {
	if b {
		return True
	}
	return False
}
func String_(s string) Value {
	return Value{k: KString, n: float64(len(s)), p: unsafe.Pointer(unsafe.StringData(s))}
}

// Str makes a string value.
func Str(s string) Value { return String_(s) }

func symValue(s *Symbol) Value { return Value{k: KSymbol, p: unsafe.Pointer(s)} }

func (v Value) Kind() Kind        { return v.k }
func (v Value) IsUndefined() bool { return v.k == KUndefined }
func (v Value) IsNullish() bool   { return v.k <= KNull }
func (v Value) IsObject() bool    { return v.k == KObject }
func (v Value) IsString() bool    { return v.k == KString }
func (v Value) IsNumber() bool    { return v.k == KNumber }

// Object returns the object, or nil for primitives.
func (v Value) Object() *Object {
	if v.k == KObject {
		return (*Object)(v.p)
	}
	return nil
}
func (v Value) str() string  { return unsafe.String((*byte)(v.p), int(v.n)) }
func (v Value) sym() *Symbol { return (*Symbol)(v.p) }

// IsCallable reports whether v is a function.
func (v Value) IsCallable() bool {
	o := v.Object()
	return o != nil && o.callable()
}

func (v Value) Truthy() bool {
	switch v.k {
	case KBool:
		return v.n != 0
	case KNumber:
		return v.n != 0 && v.n == v.n
	case KString:
		return v.n != 0
	case KSymbol, KObject:
		return true
	}
	return false
}

func typeOf(v Value) string {
	switch v.k {
	case KUndefined:
		return "undefined"
	case KBool:
		return "boolean"
	case KNumber:
		return "number"
	case KString:
		return "string"
	case KSymbol:
		return "symbol"
	case KObject:
		if v.Object().callable() {
			return "function"
		}
	}
	return "object"
}

// ---- number formatting and parsing

func numberToString(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	switch {
	case f != f:
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	s := strconv.FormatFloat(f, 'e', -1, 64)
	neg := ""
	if s[0] == '-' {
		neg, s = "-", s[1:]
	}
	e := strings.IndexByte(s, 'e')
	exp, _ := strconv.Atoi(s[e+1:])
	d := strings.Replace(s[:e], ".", "", 1)
	n := exp + 1 // position of the decimal point
	k := len(d)
	switch {
	case k <= n && n <= 21:
		return neg + d + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return neg + d[:n] + "." + d[n:]
	case -6 < n && n <= 0:
		return neg + "0." + strings.Repeat("0", -n) + d
	}
	sign := "+"
	if exp < 0 {
		sign, exp = "-", -exp
	}
	if k > 1 {
		d = d[:1] + "." + d[1:]
	}
	return neg + d + "e" + sign + strconv.Itoa(exp)
}

func stringToNumber(s string) float64 {
	s = trimJS(s)
	if s == "" {
		return 0
	}
	if len(s) > 2 && s[0] == '0' {
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[s[1]|0x20]
		if base != 0 {
			for i := 2; i < len(s); i++ {
				if h := hexVal(s[i]); h < 0 || h >= base {
					return math.NaN()
				}
			}
			return parseRadix(s[2:], base)
		}
	}
	switch s {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	// strconv accepts forms that JavaScript does not.
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c == '.' || c == '+' || c == '-' || c|0x20 == 'e') {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !math.IsInf(f, 0) {
		return math.NaN()
	}
	return f
}

// ---- conversions

func (rt *Runtime) ToNumber(v Value) float64 {
	switch v.k {
	case KNumber, KBool:
		return v.n
	case KNull:
		return 0
	case KString:
		return stringToNumber(v.str())
	case KSymbol:
		rt.Throw("TypeError", "Cannot convert a Symbol value to a number")
	case KObject:
		return rt.ToNumber(rt.toPrimitive(v, "number"))
	}
	return math.NaN()
}

func (rt *Runtime) ToString(v Value) string {
	switch v.k {
	case KString:
		return v.str()
	case KNumber:
		return numberToString(v.n)
	case KUndefined:
		return "undefined"
	case KNull:
		return "null"
	case KBool:
		if v.n != 0 {
			return "true"
		}
		return "false"
	case KSymbol:
		rt.Throw("TypeError", "Cannot convert a Symbol value to a string")
	case KObject:
		return rt.ToString(rt.toPrimitive(v, "string"))
	}
	return ""
}

func toInt32(f float64) int32 {
	if i := int32(f); float64(i) == f {
		return i
	}
	if f != f || math.IsInf(f, 0) {
		return 0
	}
	f = math.Mod(math.Trunc(f), 1<<32)
	if f < 0 {
		f += 1 << 32
	}
	return int32(uint32(f))
}

func (rt *Runtime) toInt32(v Value) int32 {
	if v.k == KNumber {
		return toInt32(v.n)
	}
	return toInt32(rt.ToNumber(v))
}

// ToInt converts to an integer, saturating at the bounds of int32-safe use.
func (rt *Runtime) ToInt(v Value) int { return clampInt(rt.ToNumber(v)) }

func clampInt(f float64) int {
	switch {
	case f != f:
		return 0
	case f > 1<<53:
		return 1 << 53
	case f < -(1 << 53):
		return -(1 << 53)
	}
	return int(f)
}

func (rt *Runtime) toPrimitive(v Value, hint string) Value {
	o := v.Object()
	if o == nil {
		return v
	}
	if f := rt.get(o, symKey(symToPrimitive), v); !f.IsNullish() {
		r := rt.Call(f, v, Str(hint))
		if r.k == KObject {
			rt.Throw("TypeError", "Cannot convert object to primitive value")
		}
		return r
	}
	order := [2]string{"valueOf", "toString"}
	if hint == "string" {
		order = [2]string{"toString", "valueOf"}
	}
	for _, m := range order {
		if f := rt.get(o, strKey(m), v); f.IsCallable() {
			if r := rt.Call(f, v); r.k != KObject {
				return r
			}
		}
	}
	rt.Throw("TypeError", "Cannot convert object to primitive value")
	return Undefined
}

// ToObject boxes primitives and throws for null and undefined.
func (rt *Runtime) ToObject(v Value) *Object {
	switch v.k {
	case KObject:
		return v.Object()
	case KUndefined, KNull:
		rt.Throw("TypeError", "Cannot convert undefined or null to object")
	}
	o := rt.NewObject(rt.protoOf(v))
	o.data = v
	switch v.k {
	case KString:
		o.class = "String"
		o.ex = stringExotic(v.str())
	case KNumber:
		o.class = "Number"
	case KBool:
		o.class = "Boolean"
	case KSymbol:
		o.class = "Symbol"
	}
	return o
}

// protoOf returns the prototype used for property access on a primitive.
func (rt *Runtime) protoOf(v Value) *Object {
	switch v.k {
	case KString:
		return rt.protos.String
	case KNumber:
		return rt.protos.Number
	case KBool:
		return rt.protos.Boolean
	case KSymbol:
		return rt.protos.Symbol
	}
	return nil
}

// ---- equality

func strictEquals(a, b Value) bool {
	if a.k != b.k {
		return false
	}
	switch a.k {
	case KNumber, KBool:
		return a.n == b.n
	case KString:
		return a.n == b.n && (a.p == b.p || a.str() == b.str())
	case KSymbol, KObject:
		return a.p == b.p
	}
	return true
}

func sameValueZero(a, b Value) bool {
	return strictEquals(a, b) || a.k == KNumber && b.k == KNumber && a.n != a.n && b.n != b.n
}

func sameValue(a, b Value) bool {
	if a.k == KNumber && b.k == KNumber && a.n == 0 && b.n == 0 {
		return math.Signbit(a.n) == math.Signbit(b.n)
	}
	return sameValueZero(a, b)
}

func (rt *Runtime) looseEquals(a, b Value) bool {
	switch {
	case a.k == b.k:
		return strictEquals(a, b)
	case a.k <= KNull && b.k <= KNull:
		return true
	case a.k <= KNull || b.k <= KNull:
		return false
	case a.k == KObject:
		return rt.looseEquals(rt.toPrimitive(a, "default"), b)
	case b.k == KObject:
		return rt.looseEquals(a, rt.toPrimitive(b, "default"))
	case a.k == KSymbol || b.k == KSymbol:
		return false
	}
	return rt.ToNumber(a) == rt.ToNumber(b)
}
