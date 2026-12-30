package js

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const msDay = 86400000

// localOffset returns the local zone's offset in ms at a UTC or local time.
func localOffset(ms float64, isLocal bool) float64 {
	if ms != ms || math.Abs(ms) > 8.64e15 {
		return 0
	}
	at := func(m float64) float64 {
		_, off := time.UnixMilli(int64(m)).Zone()
		return float64(off) * 1000
	}
	if !isLocal {
		return at(ms)
	}
	guess := at(ms)
	return at(ms - guess)
}

func daysFromCivil(y, m, d float64) float64 {
	y += math.Floor(m / 12)
	m = math.Mod(m, 12)
	if m < 0 {
		m += 12
	}
	if math.Abs(y) > 400000 {
		return math.NaN()
	}
	return float64(time.Date(int(y), time.Month(int(m)+1), 1, 0, 0, 0, 0, time.UTC).Unix())/86400 + d - 1
}

func makeTime(f [7]float64) float64 {
	for i := range f {
		if f[i] != f[i] || math.IsInf(f[i], 0) {
			return math.NaN()
		}
		f[i] = math.Trunc(f[i])
	}
	return daysFromCivil(f[0], f[1], f[2])*msDay + f[3]*3600000 + f[4]*60000 + f[5]*1000 + f[6]
}

// fields splits a time value into year, month, day, h, m, s, ms.
func timeFields(ms float64) [7]float64 {
	t := time.UnixMilli(int64(ms)).UTC()
	return [7]float64{float64(t.Year()), float64(t.Month() - 1), float64(t.Day()), float64(t.Hour()), float64(t.Minute()), float64(t.Second()),
		math.Mod(math.Mod(ms, 1000)+1000, 1000)}
}

func timeClip(ms float64) float64 {
	if ms != ms || math.Abs(ms) > 8.64e15 {
		return math.NaN()
	}
	return math.Trunc(ms) + 0
}

func parseDate(s string) float64 {
	s = strings.TrimSpace(s)
	// Date-only ISO forms are UTC, date-times without a zone are local.
	for _, l := range []string{"2006-01-02", "2006-01", "2006"} {
		if t, err := time.Parse(l, s); err == nil {
			return float64(t.UnixMilli())
		}
	}
	for _, l := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05Z0700", "2006-01-02 15:04:05Z07:00",
		time.RFC1123Z, time.RFC1123, time.RFC850, "Mon, 2 Jan 2006 15:04:05 MST", "Mon Jan 02 2006 15:04:05 GMT-0700", "Mon Jan 2 2006 15:04:05 GMT-0700"} {
		in := s
		if i := strings.IndexByte(s, '('); i > 0 && strings.Contains(l, "GMT-") {
			in = strings.TrimSpace(s[:i])
		}
		if t, err := time.Parse(l, in); err == nil {
			return float64(t.UnixMilli())
		}
	}
	for _, l := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "Jan 2, 2006 15:04:05", "Jan 2, 2006",
		"January 2, 2006 15:04:05", "January 2, 2006", "2 January 2006", "2 Jan 2006", "2 Jan 2006 15:04:05", "1/2/2006", "1/2/2006 15:04:05", "1/2/2006, 3:04:05 PM",
		"2006/1/2", "2006/1/2 15:04:05", "2006/1/2 15:04", "Mon Jan 2 2006", "Mon Jan 2 15:04:05 2006"} {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return float64(t.UnixMilli())
		}
	}
	return math.NaN()
}

func (rt *Runtime) initDate() {
	type date struct{ ms float64 }
	now := func() float64 { return float64(time.Now().UnixMilli()) }
	utcFromArgs := func(a []Value) float64 {
		f := [7]float64{0, 0, 1}
		for i := range min(len(a), 7) {
			f[i] = rt.ToNumber(a[i])
		}
		if y := math.Trunc(f[0]); y >= 0 && y <= 99 {
			f[0] = 1900 + y
		}
		return makeTime(f)
	}
	str := func(ms float64) string {
		if ms != ms {
			return "Invalid Date"
		}
		t := time.UnixMilli(int64(ms))
		return t.Format("Mon Jan 02 2006 15:04:05 GMT-0700") + " (" + t.Format("MST") + ")"
	}
	var proto *Object
	c, proto := rt.NewClass("Date", 7, nil, func(rt *Runtime, a []Value, nt *Object) Value {
		o := rt.NewObject(rt.protoFrom(nt, rt.protos.Date))
		d := &date{}
		o.class, o.data = "Date", d
		switch len(a) {
		case 0:
			d.ms = now()
		case 1:
			if src, ok := dataOf[*date](a[0]); ok {
				d.ms = src.ms
				break
			}
			v := rt.toPrimitive(a[0], "default")
			if v.k == KString {
				d.ms = parseDate(v.str())
			} else {
				d.ms = timeClip(rt.ToNumber(v))
			}
		default:
			l := utcFromArgs(a)
			d.ms = timeClip(l - localOffset(l, true))
		}
		return objValue(o)
	}, func(*Runtime, Value, []Value) Value { return Str(str(now())) })
	rt.protos.Date = proto
	c.Method(rt, "now", 0, func(*Runtime, Value, []Value) Value { return Number(now()) })
	c.Method(rt, "parse", 1, func(rt *Runtime, _ Value, a []Value) Value { return Number(parseDate(rt.ToString(Arg(a, 0)))) })
	c.Method(rt, "UTC", 7, func(rt *Runtime, _ Value, a []Value) Value { return Number(timeClip(utcFromArgs(a))) })
	self := func(v Value) *date {
		d, ok := dataOf[*date](v)
		if !ok {
			rt.Throw("TypeError", "this is not a Date object.")
		}
		return d
	}
	for i, name := range []string{"FullYear", "Month", "Date", "Hours", "Minutes", "Seconds", "Milliseconds"} {
		for _, utc := range []bool{false, true} {
			pre := ""
			if utc {
				pre = "UTC"
			}
			proto.Method(rt, "get"+pre+name, 0, func(_ *Runtime, this Value, _ []Value) Value {
				ms := self(this).ms
				if ms != ms {
					return nan
				}
				if !utc {
					ms += localOffset(ms, false)
				}
				return Number(timeFields(ms)[i])
			})
			proto.Method(rt, "set"+pre+name, 1, func(rt *Runtime, this Value, a []Value) Value {
				d := self(this)
				ms := d.ms
				if ms != ms {
					if i != 0 {
						return nan
					}
					ms = 0
				}
				if !utc {
					ms += localOffset(ms, false)
				}
				f := timeFields(ms)
				limit := 3 // date setters take up to (y, m, d), time setters the rest
				if i >= 3 {
					limit = 7
				}
				if len(a) == 0 {
					f[i] = math.NaN()
				}
				for k := 0; k < len(a) && i+k < limit; k++ {
					f[i+k] = rt.ToNumber(a[k])
				}
				ms = makeTime(f)
				if !utc {
					ms -= localOffset(ms, true)
				}
				d.ms = timeClip(ms)
				return Number(d.ms)
			})
		}
	}
	day := func(ms float64) Value {
		if ms != ms {
			return nan
		}
		return Number(math.Mod(math.Mod(math.Floor(ms/msDay)+4, 7)+7, 7))
	}
	proto.Method(rt, "getDay", 0, func(_ *Runtime, this Value, _ []Value) Value {
		ms := self(this).ms
		return day(ms + localOffset(ms, false))
	})
	proto.Method(rt, "getUTCDay", 0, func(_ *Runtime, this Value, _ []Value) Value { return day(self(this).ms) })
	for _, n := range []string{"getTime", "valueOf"} {
		proto.Method(rt, n, 0, func(_ *Runtime, this Value, _ []Value) Value { return Number(self(this).ms) })
	}
	proto.Method(rt, "setTime", 1, func(rt *Runtime, this Value, a []Value) Value {
		d := self(this)
		d.ms = timeClip(rt.ToNumber(Arg(a, 0)))
		return Number(d.ms)
	})
	proto.Method(rt, "getTimezoneOffset", 0, func(_ *Runtime, this Value, _ []Value) Value {
		return Number(-localOffset(self(this).ms, false) / 60000)
	})
	iso := func(ms float64) string {
		t := time.UnixMilli(int64(ms)).UTC()
		if y := t.Year(); y < 0 || y > 9999 {
			return fmt.Sprintf("%+07d", y) + t.Format("-01-02T15:04:05.000Z")
		}
		return t.Format("2006-01-02T15:04:05.000Z")
	}
	proto.Method(rt, "toISOString", 0, func(rt *Runtime, this Value, _ []Value) Value {
		ms := self(this).ms
		if ms != ms {
			rt.Throw("RangeError", "Invalid time value")
		}
		return Str(iso(ms))
	})
	proto.Method(rt, "toJSON", 1, func(_ *Runtime, this Value, _ []Value) Value {
		ms := self(this).ms
		if ms != ms {
			return Null
		}
		return Str(iso(ms))
	})
	proto.Method(rt, "toString", 0, func(_ *Runtime, this Value, _ []Value) Value { return Str(str(self(this).ms)) })
	format := func(name, layout string, utc bool) {
		proto.Method(rt, name, 0, func(_ *Runtime, this Value, _ []Value) Value {
			ms := self(this).ms
			if ms != ms {
				return Str("Invalid Date")
			}
			t := time.UnixMilli(int64(ms))
			if utc {
				t = t.UTC()
			}
			return Str(t.Format(layout))
		})
	}
	format("toDateString", "Mon Jan 02 2006", false)
	format("toTimeString", "15:04:05 GMT-0700 (MST)", false)
	format("toUTCString", "Mon, 02 Jan 2006 15:04:05 GMT", true)
	format("toGMTString", "Mon, 02 Jan 2006 15:04:05 GMT", true)

	locale := func(name string, date, clock bool) {
		proto.Method(rt, name, 0, func(rt *Runtime, this Value, a []Value) Value {
			ms := self(this).ms
			if ms != ms {
				return Str("Invalid Date")
			}
			return Str(rt.localeDate(time.UnixMilli(int64(ms)), Arg(a, 1), date, clock))
		})
	}
	locale("toLocaleDateString", true, false)
	locale("toLocaleTimeString", false, true)
	locale("toLocaleString", true, true)
	proto.define(symKey(symToPrimitive), prop{objValue(rt.NewFunc("[Symbol.toPrimitive]", 1, func(rt *Runtime, this Value, a []Value) Value {
		if h := Arg(a, 0); h.k == KString && h.str() == "number" {
			return Number(self(this).ms)
		}
		return Str(str(self(this).ms))
	})), fConfigurable})
}

// localeDate formats in the en-US style with the common Intl options.
func (rt *Runtime) localeDate(t time.Time, opt Value, date, clock bool) string {
	o := opt.Object()
	get := func(n string) string {
		if o == nil {
			return ""
		}
		if v := o.Get(rt, n); v.k != KUndefined {
			return rt.ToString(v)
		}
		return ""
	}
	if tz := get("timeZone"); tz != "" {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			rt.Throw("RangeError", "Invalid time zone specified: "+tz)
		}
		t = t.In(loc)
	}
	wd, y, m, d := get("weekday"), get("year"), get("month"), get("day")
	h, mi, s := get("hour"), get("minute"), get("second")
	if wd+y+m+d != "" || h+mi+s != "" {
		date, clock = wd+y+m+d != "", h+mi+s != ""
	} else {
		if date {
			y, m, d = "numeric", "numeric", "numeric"
		}
		if clock {
			h, mi, s = "numeric", "2-digit", "2-digit"
		}
	}
	var out []string
	if date {
		pick := func(v, long, short, num, two string) string {
			switch v {
			case "":
				return ""
			case "long":
				return t.Format(long)
			case "short":
				return t.Format(short)
			case "2-digit":
				return t.Format(two)
			}
			return t.Format(num)
		}
		ys, ds := pick(y, "2006", "2006", "2006", "06"), pick(d, "2", "2", "2", "02")
		w := pick(wd, "Monday", "Mon", "Mon", "Mon")
		var res string
		if m == "long" || m == "short" {
			res = strings.TrimSpace(pick(m, "January", "Jan", "", "") + " " + ds)
			if ys != "" {
				if ds != "" {
					res += ","
				}
				res += " " + ys
			}
		} else {
			var p []string
			for _, x := range []string{pick(m, "", "", "1", "01"), ds, ys} {
				if x != "" {
					p = append(p, x)
				}
			}
			res = strings.Join(p, "/")
		}
		if w != "" {
			if res != "" {
				w += ", "
			}
			res = w + res
		}
		out = append(out, res)
	}
	if clock {
		h12 := get("hour12") != "false" && get("hourCycle") != "h23"
		var p []string
		if h != "" {
			l := "15"
			if h12 {
				l = "3"
				if h == "2-digit" {
					l = "03"
				}
			}
			p = append(p, t.Format(l))
		}
		if mi != "" {
			p = append(p, t.Format("04"))
		}
		if s != "" {
			p = append(p, t.Format("05"))
		}
		c := strings.Join(p, ":")
		if h != "" && h12 {
			c += t.Format(" PM")
		}
		out = append(out, c)
	}
	return strings.Join(out, ", ")
}
