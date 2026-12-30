package css

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// property describes one longhand.
type property struct {
	name      string
	inherited bool
	parse     func([]Token) (any, bool)
	apply     func(*Style, any, *context)
	copy      func(dst, src *Style)
	str       func(*Style) string
	equal     func(a, b *Style) bool
	// interp sets dst to the value between a and b; nil if discrete.
	interp func(dst, a, b *Style, t float64)
	// paintOnly properties never affect geometry.
	paintOnly bool
}

var properties = map[string]*property{}
var shorthands = map[string]func([]Token) ([]longDecl, bool){}

// Properties lists the canonical longhand names in registration order.
var Properties []string

type longDecl struct {
	name string
	val  []Token
}

type spec[T any] struct {
	get     func(*Style) *T
	parse   func([]Token) (T, bool)
	compute func(T, *context) T
	str     func(T) string
	lerp    func(a, b T, t float64) T
	inherit bool
	paint   bool
}

func reg[T any](name string, s spec[T]) {
	p := &property{name: name, inherited: s.inherit, paintOnly: s.paint}
	p.parse = func(ts []Token) (any, bool) { v, ok := s.parse(ts); return v, ok }
	p.apply = func(st *Style, v any, x *context) {
		t := v.(T)
		if s.compute != nil {
			t = s.compute(t, x)
		}
		*s.get(st) = t
	}
	p.copy = func(d, src *Style) { *s.get(d) = *s.get(src) }
	p.str = func(st *Style) string {
		if s.str != nil {
			return s.str(*s.get(st))
		}
		return fmt.Sprint(*s.get(st))
	}
	p.equal = func(a, b *Style) bool { return reflect.DeepEqual(*s.get(a), *s.get(b)) }
	if s.lerp != nil {
		p.interp = func(d, a, b *Style, t float64) { *s.get(d) = s.lerp(*s.get(a), *s.get(b), t) }
	}
	properties[name] = p
	Properties = append(Properties, name)
}

// keyword registers an enumerated property.
func keyword(name string, get func(*Style) *string, inherit bool, vals string) *property {
	set := newSet(vals)
	reg(name, spec[string]{get: get, inherit: inherit, parse: func(ts []Token) (string, bool) {
		if len(ts) != 1 || ts[0].Kind != Ident {
			return "", false
		}
		v := strings.ToLower(ts[0].Text)
		return v, set[v]
	}})
	return properties[name]
}

// parseLen parses a length or percentage; unitless zero is allowed.
func parseLen(t Token) (Length, bool) {
	l, ok := parseNumeric(t)
	if l.U == NumU {
		l.U = Px
		return l, ok && l.V == 0
	}
	return l, ok && l.U != Fr
}

func parseSize(t Token) (Length, bool) {
	if t.Kind == Ident {
		switch strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(t.Text), "-webkit-"), "-moz-") {
		case "auto":
			return auto, true
		case "none":
			return Length{U: NoneU}, true
		case "min-content":
			return Length{U: MinContent}, true
		case "max-content":
			return Length{U: MaxContent}, true
		case "fit-content":
			return Length{U: FitContent}, true
		case "stretch", "fill-available":
			return auto, true
		}
		return Length{}, false
	}
	if t.Kind == Func && t.Text == "fit-content" {
		return Length{U: FitContent}, true
	}
	return parseLen(t)
}

func one[T any](f func(Token) (T, bool)) func([]Token) (T, bool) {
	return func(ts []Token) (T, bool) {
		if len(ts) != 1 {
			var z T
			return z, false
		}
		return f(ts[0])
	}
}

func length(name string, get func(*Style) *Length, parse func(Token) (Length, bool), inherit, paint bool) {
	reg(name, spec[Length]{get: get, parse: one(parse), inherit: inherit, paint: paint,
		compute: Length.compute, str: Length.String, lerp: lerpLength})
}

func color(name string, get func(*Style) *Color, inherit bool) {
	reg(name, spec[Color]{get: get, parse: one(func(t Token) (Color, bool) {
		if t.is("auto") && (name == "caret-color" || name == "accent-color") {
			return *get(initial), true
		}
		return parseColor(t)
	}), inherit: inherit, paint: true, str: Color.String, lerp: lerpColor})
}

func number(name string, get func(*Style) *float64, inherit, paint bool, lo, hi float64) {
	reg(name, spec[float64]{get: get, inherit: inherit, paint: paint, str: fnum, lerp: lerp,
		parse: one(func(t Token) (float64, bool) {
			l, ok := parseNumeric(t)
			if l.U == Pct_ {
				l.V /= 100
			} else if l.U != NumU {
				return 0, false
			}
			return math.Max(lo, math.Min(hi, l.V)), ok
		})})
}

func integer(name string, get func(*Style) *int) {
	reg(name, spec[int]{get: get, parse: one(func(t Token) (int, bool) {
		l, ok := parseNumeric(t)
		return int(math.Round(l.V)), ok && l.U == NumU
	})})
}

// layers registers a comma-separated background list.
func layers[T any](name string, get func(*Style) *[]T, item func([]Token) (T, bool), comp func(T, *context) T, str func(T) string, lp func(a, b T, t float64) T) {
	s := spec[[]T]{get: get, paint: true, parse: func(ts []Token) ([]T, bool) {
		var out []T
		for _, l := range split(ts, Comma) {
			v, ok := item(words(l))
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	}}
	if comp != nil {
		s.compute = func(v []T, x *context) []T {
			out := make([]T, len(v))
			for i := range v {
				out[i] = comp(v[i], x)
			}
			return out
		}
	}
	s.str = func(v []T) string {
		var p []string
		for _, x := range v {
			if str != nil {
				p = append(p, str(x))
			} else {
				p = append(p, fmt.Sprint(x))
			}
		}
		if p == nil {
			return "none"
		}
		return strings.Join(p, ", ")
	}
	if lp != nil {
		s.lerp = func(a, b []T, t float64) []T {
			if len(a) != len(b) {
				if t < 0.5 {
					return a
				}
				return b
			}
			out := make([]T, len(a))
			for i := range a {
				out[i] = lp(a[i], b[i], t)
			}
			return out
		}
	}
	reg(name, s)
}

var sideNames = [4]string{"top", "right", "bottom", "left"}
var cornerNames = [4]string{"top-left", "top-right", "bottom-right", "bottom-left"}

func pair(v [2]Length) string {
	if v[0] == v[1] {
		return v[0].String()
	}
	return v[0].String() + " " + v[1].String()
}
func compPair(v [2]Length, x *context) [2]Length { return [2]Length{v[0].compute(x), v[1].compute(x)} }
func lerpPair(a, b [2]Length, t float64) [2]Length {
	return [2]Length{lerpLength(a[0], b[0], t), lerpLength(a[1], b[1], t)}
}
func posStr(v [2]Length) string { return v[0].String() + " " + v[1].String() }

const alignVals = "normal start end center flex-start flex-end left right stretch baseline space-between space-around space-evenly auto self-start self-end"
const borderStyles = "none hidden solid dashed dotted double groove ridge inset outset auto"

func init() {
	// font-size and color come first: other properties depend on them.
	reg("font-size", spec[float64]{get: func(s *Style) *float64 { return &s.FontSize }, inherit: true,
		str: func(v float64) string { return fnum(v) + "px" }, lerp: lerp, parse: func([]Token) (float64, bool) { return 0, false }})
	fs := properties["font-size"]
	fs.parse = func(ts []Token) (any, bool) {
		if len(ts) != 1 {
			return nil, false
		}
		t := ts[0]
		if t.Kind == Ident {
			switch strings.ToLower(t.Text) {
			case "smaller":
				return Length{V: 1 / 1.2, U: Em}, true
			case "larger":
				return Length{V: 1.2, U: Em}, true
			}
			px, ok := map[string]float64{"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18, "x-large": 24, "xx-large": 32, "xxx-large": 48}[strings.ToLower(t.Text)]
			return L(px), ok
		}
		return parseLen(t)
	}
	fs.apply = func(s *Style, v any, x *context) {
		s.FontSize = math.Max(0, math.Min(2000, v.(Length).compute(x).Resolve(x.em)))
	}
	color("color", func(s *Style) *Color { return &s.Color }, true)
	properties["color"].apply = func(s *Style, v any, _ *context) {
		if c := v.(Color); !c.Current { // currentcolor means inherit here
			s.Color = c
		}
	}

	keyword("display", func(s *Style) *string { return &s.Display }, false, `none block inline inline-block flex inline-flex grid inline-grid
		list-item table inline-table table-row table-cell table-row-group table-header-group table-footer-group table-caption
		table-column table-column-group contents flow-root -webkit-box -webkit-inline-box`)
	keyword("position", func(s *Style) *string { return &s.Position }, false, "static relative absolute fixed sticky")
	keyword("float", func(s *Style) *string { return &s.Float }, false, "none left right inline-start inline-end")
	keyword("clear", func(s *Style) *string { return &s.Clear }, false, "none left right both inline-start inline-end")
	keyword("box-sizing", func(s *Style) *string { return &s.BoxSizing }, false, "content-box border-box")
	length("width", func(s *Style) *Length { return &s.Width }, parseSize, false, false)
	length("height", func(s *Style) *Length { return &s.Height }, parseSize, false, false)
	length("min-width", func(s *Style) *Length { return &s.MinW }, parseSize, false, false)
	length("min-height", func(s *Style) *Length { return &s.MinH }, parseSize, false, false)
	length("max-width", func(s *Style) *Length { return &s.MaxW }, parseSize, false, false)
	length("max-height", func(s *Style) *Length { return &s.MaxH }, parseSize, false, false)

	nonNeg := func(t Token) (Length, bool) { l, ok := parseLen(t); return l, ok && l.V >= 0 }
	lineWidth := func(t Token) (Length, bool) {
		switch {
		case t.is("thin"):
			return L(1), true
		case t.is("medium"):
			return L(3), true
		case t.is("thick"):
			return L(5), true
		}
		l, ok := nonNeg(t)
		return l, ok && l.U != Pct_
	}
	for i, n := range sideNames {
		length("margin-"+n, func(s *Style) *Length { return &s.Margin[i] }, parseSize, false, false)
		length("padding-"+n, func(s *Style) *Length { return &s.Padding[i] }, nonNeg, false, false)
		length(n, func(s *Style) *Length { return &s.Inset[i] }, parseSize, false, false)
		length("border-"+n+"-width", func(s *Style) *Length { return &s.Border[i].Width }, lineWidth, false, false)
		keyword("border-"+n+"-style", func(s *Style) *string { return &s.Border[i].Style }, false, borderStyles)
		color("border-"+n+"-color", func(s *Style) *Color { return &s.Border[i].Color }, false)
	}
	for i, n := range cornerNames {
		reg("border-"+n+"-radius", spec[[2]Length]{get: func(s *Style) *[2]Length { return &s.Radius[i] }, paint: true,
			compute: compPair, str: pair, lerp: lerpPair, parse: func(ts []Token) ([2]Length, bool) {
				if len(ts) == 0 || len(ts) > 2 {
					return [2]Length{}, false
				}
				a, ok1 := nonNeg(ts[0])
				b, ok2 := nonNeg(ts[len(ts)-1])
				return [2]Length{a, b}, ok1 && ok2
			}})
	}
	length("outline-width", func(s *Style) *Length { return &s.Outline.Width }, lineWidth, false, true)
	keyword("outline-style", func(s *Style) *string { return &s.Outline.Style }, false, borderStyles)
	color("outline-color", func(s *Style) *Color { return &s.Outline.Color }, false)
	length("outline-offset", func(s *Style) *Length { return &s.OutlineOffset }, parseLen, false, true)
	reg("aspect-ratio", spec[float64]{get: func(s *Style) *float64 { return &s.AspectRatio }, str: fnum, parse: func(ts []Token) (float64, bool) {
		var n []float64
		for _, t := range ts {
			if t.Kind == Num {
				n = append(n, t.Num)
			} else if !t.is("auto") && !t.delim("/") {
				return 0, false
			}
		}
		switch {
		case len(n) == 2 && n[1] > 0:
			return n[0] / n[1], true
		case len(n) == 1:
			return n[0], true
		}
		return 0, len(n) == 0
	}})

	// Backgrounds.
	color("background-color", func(s *Style) *Color { return &s.BgColor }, false)
	layers("background-image", func(s *Style) *[]Image { return &s.BgImage }, one(parseImage), Image.compute, Image.String, nil)
	layers("background-position", func(s *Style) *[][2]Length { return &s.BgPos }, parsePosition, compPair, posStr, lerpPair)
	layers("background-size", func(s *Style) *[]BgSize { return &s.BgSize }, func(ts []Token) (BgSize, bool) {
		if len(ts) == 1 && (ts[0].is("cover") || ts[0].is("contain")) {
			return BgSize{Fit: strings.ToLower(ts[0].Text)}, true
		}
		if len(ts) == 0 || len(ts) > 2 {
			return BgSize{}, false
		}
		w, ok := parseSize(ts[0])
		b := BgSize{W: w, H: auto}
		if len(ts) == 2 && ok {
			b.H, ok = parseSize(ts[1])
		}
		return b, ok
	}, func(b BgSize, x *context) BgSize { b.W, b.H = b.W.compute(x), b.H.compute(x); return b },
		func(b BgSize) string {
			if b.Fit != "" {
				return b.Fit
			}
			return b.W.String() + " " + b.H.String()
		}, func(a, b BgSize, t float64) BgSize {
			if a.Fit != b.Fit || a.Fit != "" {
				return b
			}
			return BgSize{W: lerpLength(a.W, b.W, t), H: lerpLength(a.H, b.H, t)}
		})
	repeats := newSet("repeat no-repeat space round")
	layers("background-repeat", func(s *Style) *[][2]string { return &s.BgRepeat }, func(ts []Token) ([2]string, bool) {
		if len(ts) == 1 && ts[0].is("repeat-x") {
			return [2]string{"repeat", "no-repeat"}, true
		}
		if len(ts) == 1 && ts[0].is("repeat-y") {
			return [2]string{"no-repeat", "repeat"}, true
		}
		if len(ts) == 0 || len(ts) > 2 || !repeats[ts[0].Text] || !repeats[ts[len(ts)-1].Text] {
			return [2]string{}, false
		}
		return [2]string{ts[0].Text, ts[len(ts)-1].Text}, true
	}, nil, func(r [2]string) string { return r[0] + " " + r[1] }, nil)
	word := func(vals string) func([]Token) (string, bool) {
		set := newSet(vals)
		return func(ts []Token) (string, bool) {
			if len(ts) != 1 {
				return "", false
			}
			return ts[0].Text, set[ts[0].Text]
		}
	}
	layers("background-clip", func(s *Style) *[]string { return &s.BgClip }, word("border-box padding-box content-box text"), nil, nil, nil)
	layers("background-origin", func(s *Style) *[]string { return &s.BgOrigin }, word("border-box padding-box content-box"), nil, nil, nil)
	layers("background-attachment", func(s *Style) *[]string { return &s.BgAttach }, word("scroll fixed local"), nil, nil, nil)

	shadow := func(name string, get func(*Style) *[]Shadow, inherit bool) {
		reg(name, spec[[]Shadow]{get: get, inherit: inherit, paint: true, parse: parseShadow,
			compute: func(v []Shadow, x *context) []Shadow {
				out := make([]Shadow, len(v))
				for i, s := range v {
					s.X, s.Y, s.Blur, s.Spread = s.X.compute(x), s.Y.compute(x), s.Blur.compute(x), s.Spread.compute(x)
					out[i] = s
				}
				return out
			},
			str: func(v []Shadow) string {
				var p []string
				for _, s := range v {
					t := s.Color.String() + " " + s.X.String() + " " + s.Y.String() + " " + s.Blur.String()
					if name == "box-shadow" {
						t += " " + s.Spread.String()
					}
					if s.Inset {
						t += " inset"
					}
					p = append(p, t)
				}
				if p == nil {
					return "none"
				}
				return strings.Join(p, ", ")
			}, lerp: lerpShadows})
	}
	shadow("box-shadow", func(s *Style) *[]Shadow { return &s.Shadow }, false)
	shadow("text-shadow", func(s *Style) *[]Shadow { return &s.TextShadow }, true)

	number("opacity", func(s *Style) *float64 { return &s.Opacity }, false, true, 0, 1)
	for i, n := range []string{"overflow-x", "overflow-y"} {
		keyword(n, func(s *Style) *string { return &s.Overflow[i] }, false, "visible hidden scroll auto clip overlay")
	}
	reg("z-index", spec[int]{get: func(s *Style) *int { return &s.ZIndex }, parse: one(func(t Token) (int, bool) {
		if t.is("auto") {
			return math.MinInt32, true
		}
		l, ok := parseNumeric(t)
		return int(l.V), ok && l.U == NumU
	})})
	z := properties["z-index"]
	z.apply = func(s *Style, v any, _ *context) {
		s.ZIndex, s.ZAuto = v.(int), false
		if s.ZIndex == math.MinInt32 {
			s.ZIndex, s.ZAuto = 0, true
		}
	}
	z.copy = func(d, s *Style) { d.ZIndex, d.ZAuto = s.ZIndex, s.ZAuto }
	z.str = func(s *Style) string {
		if s.ZAuto {
			return "auto"
		}
		return strconv.Itoa(s.ZIndex)
	}
	reg("transform", spec[[]TransformOp]{get: func(s *Style) *[]TransformOp { return &s.Transform }, parse: parseTransform, paint: true,
		compute: func(v []TransformOp, x *context) []TransformOp {
			out := append([]TransformOp(nil), v...)
			for i := range out {
				out[i].Len = compPair(out[i].Len, x)
			}
			return out
		}, lerp: lerpTransform, str: transformStr})
	reg("transform-origin", spec[[2]Length]{get: func(s *Style) *[2]Length { return &s.Origin }, paint: true,
		parse: func(ts []Token) ([2]Length, bool) {
			if len(ts) == 3 {
				ts = ts[:2]
			}
			return parsePosition(ts)
		}, compute: compPair, str: posStr, lerp: lerpPair})
	clip := func(kind string) func(ts []Token) (Clip, bool) {
		return func(ts []Token) (c Clip, ok bool) {
			if len(ts) != 1 {
				return c, false
			}
			if ts[0].is("auto") || ts[0].is("none") {
				return c, true
			}
			if ts[0].Kind != Func || !strings.EqualFold(ts[0].Text, kind) {
				return c, false
			}
			c.Kind = kind
			var v []Length
			for _, t := range words(ts[0].Args) {
				if t.is("round") {
					break // the corners are not rounded
				}
				if t.Kind == Comma {
					continue
				}
				l, ok := parseLen(t)
				if t.is("auto") && kind == "rect" {
					l, ok = auto, true
				}
				if !ok {
					return c, false
				}
				v = append(v, l)
			}
			if len(v) == 0 || len(v) > 4 || kind == "rect" && len(v) != 4 {
				return c, false
			}
			for i := range c.V {
				c.V[i] = v[[4][4]int{{0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}[len(v)-1][i]]
			}
			return c, true
		}
	}
	compClip := func(c Clip, x *context) Clip {
		for i := range c.V {
			c.V[i] = c.V[i].compute(x)
		}
		return c
	}
	clipStr := func(none string) func(Clip) string {
		return func(c Clip) string {
			if c.Kind == "" {
				return none
			}
			sep := " "
			if c.Kind == "rect" {
				sep = ", "
			}
			return c.Kind + "(" + c.V[0].String() + sep + c.V[1].String() + sep + c.V[2].String() + sep + c.V[3].String() + ")"
		}
	}
	reg("clip", spec[Clip]{get: func(s *Style) *Clip { return &s.Clip }, parse: clip("rect"), compute: compClip, str: clipStr("auto"), paint: true})
	reg("clip-path", spec[Clip]{get: func(s *Style) *Clip { return &s.ClipPath }, parse: clip("inset"), compute: compClip, str: clipStr("none"), paint: true,
		lerp: func(a, b Clip, t float64) Clip {
			if a.Kind != b.Kind {
				return b
			}
			for i := range a.V {
				a.V[i] = lerpLength(a.V[i], b.V[i], t)
			}
			return a
		}})
	reg("mask-image", spec[bool]{get: func(s *Style) *bool { return &s.Masked }, paint: true, str: func(b bool) string {
		if b {
			return "url()"
		}
		return "none"
	}, parse: func(ts []Token) (bool, bool) {
		return len(ts) > 0 && !ts[0].is("none"), len(ts) > 0
	}})
	reg("will-change", spec[string]{get: func(s *Style) *string { return &s.WillChange }, parse: func(ts []Token) (string, bool) { return spaced(ts), true }})

	// Text and fonts.
	reg("font-family", spec[[]string]{get: func(s *Style) *[]string { return &s.FontFamily }, inherit: true, parse: parseFamily,
		str: func(v []string) string {
			var p []string
			for _, f := range v {
				if strings.ContainsAny(f, " ") {
					f = quote(f)
				}
				p = append(p, f)
			}
			return strings.Join(p, ", ")
		}})
	reg("font-weight", spec[int]{get: func(s *Style) *int { return &s.FontWeight }, inherit: true,
		lerp: func(a, b int, t float64) int { return int(lerp(float64(a), float64(b), t)) },
		parse: one(func(t Token) (int, bool) {
			switch {
			case t.is("normal"):
				return 400, true
			case t.is("bold"):
				return 700, true
			case t.is("bolder"):
				return -1, true
			case t.is("lighter"):
				return -2, true
			}
			return int(t.Num), t.Kind == Num && t.Num >= 1 && t.Num <= 1000
		})})
	properties["font-weight"].apply = func(s *Style, v any, x *context) {
		w, p := v.(int), x.weight
		switch w {
		case -1:
			w = 400
			if p >= 350 {
				w = 700
			}
			if p >= 550 {
				w = 900
			}
		case -2:
			w = 100
			if p >= 550 {
				w = 400
			}
			if p >= 750 {
				w = 700
			}
		}
		s.FontWeight = w
	}
	reg("font-style", spec[bool]{get: func(s *Style) *bool { return &s.Italic }, inherit: true,
		str: func(b bool) string {
			if b {
				return "italic"
			}
			return "normal"
		},
		parse: func(ts []Token) (bool, bool) {
			it := len(ts) > 0 && (ts[0].is("italic") || ts[0].is("oblique"))
			return it, it || len(ts) == 1 && ts[0].is("normal")
		}})
	reg("font-variant-caps", spec[bool]{get: func(s *Style) *bool { return &s.SmallCaps }, inherit: true,
		str: func(b bool) string {
			if b {
				return "small-caps"
			}
			return "normal"
		},
		parse: one(func(t Token) (bool, bool) { return t.is("small-caps"), t.is("small-caps") || t.is("normal") })})
	reg("line-height", spec[LineHeight]{get: func(s *Style) *LineHeight { return &s.LineHeight }, inherit: true,
		parse: one(func(t Token) (LineHeight, bool) {
			if t.is("normal") {
				return LineHeight{Normal: true}, true
			}
			l, ok := parseNumeric(t)
			if l.U == NumU {
				if l.V == 0 {
					return LineHeight{Len: L(0)}, ok
				}
				return LineHeight{Mul: l.V}, ok && l.V > 0
			}
			if l.U == Pct_ {
				l = Length{V: l.V / 100, U: Em}
			}
			return LineHeight{Len: l}, ok
		}), compute: func(v LineHeight, x *context) LineHeight { v.Len = v.Len.compute(x); return v },
		str: func(v LineHeight) string {
			if v.Normal {
				return "normal"
			}
			if v.Mul > 0 {
				return fnum(v.Mul)
			}
			return v.Len.String()
		}, lerp: func(a, b LineHeight, t float64) LineHeight {
			if a.Mul > 0 && b.Mul > 0 {
				return LineHeight{Mul: lerp(a.Mul, b.Mul, t)}
			}
			if !a.Normal && !b.Normal && a.Mul == 0 && b.Mul == 0 {
				return LineHeight{Len: lerpLength(a.Len, b.Len, t)}
			}
			return b
		}})
	properties["line-height"].str = func(s *Style) string {
		if s.LineHeight.Normal {
			return "normal"
		}
		return fnum(s.LineHeightPx()) + "px"
	}
	spacing := func(t Token) (Length, bool) {
		if t.is("normal") {
			return Length{}, true
		}
		return parseLen(t)
	}
	length("letter-spacing", func(s *Style) *Length { return &s.LetterSpacing }, spacing, true, false)
	length("word-spacing", func(s *Style) *Length { return &s.WordSpacing }, spacing, true, false)
	keyword("text-align", func(s *Style) *string { return &s.TextAlign }, true, "start end left right center justify -webkit-center match-parent")
	length("text-indent", func(s *Style) *Length { return &s.TextIndent }, parseLen, true, false)
	keyword("text-transform", func(s *Style) *string { return &s.TextTransform }, true, "none uppercase lowercase capitalize")
	keyword("white-space", func(s *Style) *string { return &s.WhiteSpace }, true, "normal nowrap pre pre-wrap pre-line break-spaces")
	keyword("word-break", func(s *Style) *string { return &s.WordBreak }, true, "normal break-all keep-all break-word auto-phrase")
	keyword("overflow-wrap", func(s *Style) *string { return &s.OverflowWrap }, true, "normal break-word anywhere")
	number("tab-size", func(s *Style) *float64 { return &s.TabSize }, true, false, 0, 100)
	keyword("direction", func(s *Style) *string { return &s.Direction }, true, "ltr rtl")
	keyword("unicode-bidi", func(s *Style) *string { return &s.UnicodeBidi }, false, "normal embed isolate bidi-override isolate-override plaintext")
	keyword("text-overflow", func(s *Style) *string { return &s.TextOverflow }, false, "clip ellipsis")
	reg("-webkit-line-clamp", spec[int]{get: func(s *Style) *int { return &s.LineClamp }, parse: one(func(t Token) (int, bool) {
		return int(t.Num), t.is("none") || t.Kind == Num && t.Num >= 1
	})})
	reg("text-decoration-line", spec[Decoration]{get: func(s *Style) *Decoration { return &s.TextDecoration }, paint: true,
		parse: func(ts []Token) (d Decoration, ok bool) {
			for _, t := range ts {
				switch {
				case t.is("underline"):
					d.Under = true
				case t.is("overline"):
					d.Over = true
				case t.is("line-through"):
					d.Through = true
				case t.is("none"), t.is("blink"):
				default:
					return d, false
				}
			}
			return d, len(ts) > 0
		}, str: func(d Decoration) string {
			var p []string
			for _, x := range []struct {
				b bool
				s string
			}{{d.Under, "underline"}, {d.Over, "overline"}, {d.Through, "line-through"}} {
				if x.b {
					p = append(p, x.s)
				}
			}
			if p == nil {
				return "none"
			}
			return strings.Join(p, " ")
		}})
	dl := properties["text-decoration-line"]
	dl.apply = func(s *Style, v any, _ *context) {
		d := v.(Decoration)
		s.TextDecoration.Under, s.TextDecoration.Over, s.TextDecoration.Through = d.Under, d.Over, d.Through
	}
	dl.copy = func(d, s *Style) { dl.apply(d, s.TextDecoration, nil) }
	color("text-decoration-color", func(s *Style) *Color { return &s.TextDecoration.Color }, false)
	keyword("text-decoration-style", func(s *Style) *string { return &s.TextDecoration.Style }, false, "solid double dotted dashed wavy")
	length("text-decoration-thickness", func(s *Style) *Length { return &s.TextDecoration.Thickness }, func(t Token) (Length, bool) {
		if t.is("from-font") {
			return auto, true
		}
		return parseSize(t)
	}, false, true)
	keyword("vertical-align", func(s *Style) *string { return &s.VAlign }, false, "baseline sub super top text-top middle bottom text-bottom")
	va := properties["vertical-align"]
	vaWord := va.parse
	va.parse = func(ts []Token) (any, bool) {
		if v, ok := vaWord(ts); ok {
			return v, ok
		}
		if len(ts) != 1 {
			return nil, false
		}
		return parseLen(ts[0])
	}
	va.apply = func(s *Style, v any, x *context) {
		switch v := v.(type) {
		case string:
			s.VAlign = v
		case Length:
			s.VAlign, s.VAlignLen = "", v.compute(x)
		}
	}
	va.copy = func(d, s *Style) { d.VAlign, d.VAlignLen = s.VAlign, s.VAlignLen }

	// Miscellaneous.
	keyword("visibility", func(s *Style) *string { return &s.Visibility }, true, "visible hidden collapse")
	reg("cursor", spec[string]{get: func(s *Style) *string { return &s.Cursor }, inherit: true, paint: true, parse: func(ts []Token) (string, bool) {
		if len(ts) == 0 {
			return "", false
		}
		t := ts[len(ts)-1] // url() cursors fall back to their keyword
		return strings.ToLower(t.Text), t.Kind == Ident
	}})
	keyword("pointer-events", func(s *Style) *string { return &s.PointerEvents }, true, "auto none all visible painted fill stroke")
	keyword("user-select", func(s *Style) *string { return &s.UserSelect }, true, "auto none text all contain")
	reg("list-style-type", spec[string]{get: func(s *Style) *string { return &s.ListType }, inherit: true, parse: one(func(t Token) (string, bool) {
		if t.Kind == String {
			return `"` + t.Text, true
		}
		return strings.ToLower(t.Text), t.Kind == Ident
	})})
	keyword("list-style-position", func(s *Style) *string { return &s.ListPos }, true, "inside outside")
	keyword("border-collapse", func(s *Style) *string { return &s.BorderCollapse }, true, "separate collapse")
	reg("border-spacing", spec[[2]Length]{get: func(s *Style) *[2]Length { return &s.BorderSpacing }, inherit: true, compute: compPair, str: pair,
		parse: func(ts []Token) ([2]Length, bool) {
			if len(ts) == 0 || len(ts) > 2 {
				return [2]Length{}, false
			}
			a, ok1 := nonNeg(ts[0])
			b, ok2 := nonNeg(ts[len(ts)-1])
			return [2]Length{a, b}, ok1 && ok2
		}})
	keyword("caption-side", func(s *Style) *string { return &s.CaptionSide }, true, "top bottom")
	keyword("empty-cells", func(s *Style) *string { return &s.EmptyCells }, true, "show hide")
	keyword("table-layout", func(s *Style) *string { return &s.TableLayout }, false, "auto fixed")
	color("accent-color", func(s *Style) *Color { return &s.AccentColor }, true)
	color("caret-color", func(s *Style) *Color { return &s.CaretColor }, true)
	reg("color-scheme", spec[string]{get: func(s *Style) *string { return &s.ColorScheme }, inherit: true, parse: func(ts []Token) (string, bool) { return spaced(ts), true }})
	keyword("object-fit", func(s *Style) *string { return &s.ObjectFit }, false, "fill contain cover none scale-down")
	reg("object-position", spec[[2]Length]{get: func(s *Style) *[2]Length { return &s.ObjectPos }, paint: true, parse: parsePosition, compute: compPair, str: posStr})
	keyword("image-rendering", func(s *Style) *string { return &s.ImageRendering }, true, "auto pixelated crisp-edges smooth high-quality")
	keyword("appearance", func(s *Style) *string { return &s.Appearance }, false, "none auto button textfield searchfield menulist menulist-button checkbox radio textarea push-button")
	keyword("scroll-behavior", func(s *Style) *string { return &s.ScrollBehavior }, false, "auto smooth")
	keyword("resize", func(s *Style) *string { return &s.Resize }, false, "none both horizontal vertical block inline")

	reg("content", spec[[]ContentItem]{get: func(s *Style) *[]ContentItem { return &s.Content }, parse: parseContent,
		str: func(v []ContentItem) string {
			var p []string
			for _, c := range v {
				if c.Kind == "string" {
					p = append(p, quote(c.Text))
				} else {
					p = append(p, c.Kind+"("+c.Text+")")
				}
			}
			if p == nil {
				return "normal"
			}
			return strings.Join(p, " ")
		}})
	ct := properties["content"]
	ct.apply = func(s *Style, v any, _ *context) {
		s.Content = v.([]ContentItem)
		s.ContentNone = s.Content == nil
	}
	ct.copy = func(d, s *Style) { d.Content, d.ContentNone = s.Content, s.ContentNone }
	counters := func(name string, get func(*Style) *[]Counter, def int) {
		reg(name, spec[[]Counter]{get: get, parse: func(ts []Token) (out []Counter, ok bool) {
			if len(ts) == 1 && ts[0].is("none") {
				return nil, true
			}
			for _, t := range ts {
				switch {
				case t.Kind == Ident:
					out = append(out, Counter{t.Text, def})
				case t.Kind == Num && len(out) > 0:
					out[len(out)-1].N = int(t.Num)
				default:
					return nil, false
				}
			}
			return out, len(out) > 0
		}})
	}
	counters("counter-reset", func(s *Style) *[]Counter { return &s.CounterReset }, 0)
	counters("counter-increment", func(s *Style) *[]Counter { return &s.CounterInc }, 1)

	// Flexbox and alignment.
	keyword("flex-direction", func(s *Style) *string { return &s.FlexDir }, false, "row row-reverse column column-reverse")
	keyword("flex-wrap", func(s *Style) *string { return &s.FlexWrap }, false, "nowrap wrap wrap-reverse")
	number("flex-grow", func(s *Style) *float64 { return &s.Grow }, false, false, 0, 1e6)
	number("flex-shrink", func(s *Style) *float64 { return &s.Shrink }, false, false, 0, 1e6)
	length("flex-basis", func(s *Style) *Length { return &s.Basis }, func(t Token) (Length, bool) {
		if t.is("content") {
			return Length{U: MaxContent}, true
		}
		return parseSize(t)
	}, false, false)
	integer("order", func(s *Style) *int { return &s.Order })
	align := func(name string, get func(*Style) *string) {
		p := keyword(name, get, false, alignVals)
		inner := p.parse
		p.parse = func(ts []Token) (any, bool) { // "safe center", "first baseline"
			if len(ts) == 2 && (ts[0].is("safe") || ts[0].is("unsafe") || ts[0].is("first") || ts[0].is("last") || ts[0].is("legacy")) {
				ts = ts[1:]
			}
			return inner(ts)
		}
	}
	align("justify-content", func(s *Style) *string { return &s.JustifyContent })
	align("align-content", func(s *Style) *string { return &s.AlignContent })
	align("align-items", func(s *Style) *string { return &s.AlignItems })
	align("justify-items", func(s *Style) *string { return &s.JustifyItems })
	align("align-self", func(s *Style) *string { return &s.AlignSelf })
	align("justify-self", func(s *Style) *string { return &s.JustifySelf })
	length("row-gap", func(s *Style) *Length { return &s.RowGap }, spacing, false, false)
	length("column-gap", func(s *Style) *Length { return &s.ColGap }, spacing, false, false)

	// Grid.
	template := func(name string, get func(*Style) *GridTemplate) {
		reg(name, spec[GridTemplate]{get: get, parse: parseTemplate, str: func(g GridTemplate) string {
			if g.src == "" {
				return "none"
			}
			return g.src
		}, compute: func(g GridTemplate, x *context) GridTemplate {
			g.Tracks, g.Auto = compTracks(g.Tracks, x), compTracks(g.Auto, x)
			return g
		}})
	}
	template("grid-template-columns", func(s *Style) *GridTemplate { return &s.GridCols })
	template("grid-template-rows", func(s *Style) *GridTemplate { return &s.GridRows })
	reg("grid-template-areas", spec[[][]string]{get: func(s *Style) *[][]string { return &s.GridAreas }, parse: func(ts []Token) (out [][]string, ok bool) {
		if len(ts) == 1 && ts[0].is("none") {
			return nil, true
		}
		for _, t := range ts {
			if t.Kind != String {
				return nil, false
			}
			row := strings.Fields(t.Text)
			if len(row) == 0 || len(out) > 0 && len(row) != len(out[0]) {
				return nil, false
			}
			out = append(out, row)
		}
		return out, len(out) > 0
	}})
	autoTracks := func(name string, get func(*Style) *[]Track) {
		reg(name, spec[[]Track]{get: get, compute: compTracks, parse: func(ts []Token) (out []Track, ok bool) {
			for _, t := range ts {
				tr, ok := parseTrack(t)
				if !ok {
					return nil, false
				}
				out = append(out, tr)
			}
			return out, len(out) > 0
		}})
	}
	autoTracks("grid-auto-columns", func(s *Style) *[]Track { return &s.GridAutoCols })
	autoTracks("grid-auto-rows", func(s *Style) *[]Track { return &s.GridAutoRows })
	reg("grid-auto-flow", spec[string]{get: func(s *Style) *string { return &s.GridFlow }, parse: func(ts []Token) (string, bool) {
		dir, dense := "row", ""
		for _, t := range ts {
			switch {
			case t.is("row"):
			case t.is("column"):
				dir = "column"
			case t.is("dense"):
				dense = " dense"
			default:
				return "", false
			}
		}
		return dir + dense, len(ts) > 0
	}})
	for i, n := range []string{"start", "end"} {
		line := func(name string, get func(*Style) *GridLine) {
			reg(name, spec[GridLine]{get: get, parse: parseGridLine, str: func(g GridLine) string {
				if g.Auto {
					return "auto"
				}
				s := g.Name
				if g.N != 0 {
					s = strings.TrimSpace(strconv.Itoa(g.N) + " " + s)
				}
				if g.Span {
					s = "span " + s
				}
				return s
			}})
		}
		line("grid-row-"+n, func(s *Style) *GridLine { return &s.GridRow[i] })
		line("grid-column-"+n, func(s *Style) *GridLine { return &s.GridCol[i] })
	}

	reg("transition", spec[[]Transition]{get: func(s *Style) *[]Transition { return &s.Transitions }, parse: parseTransition, str: func([]Transition) string { return "" }})
	reg("animation", spec[[]Animation]{get: func(s *Style) *[]Animation { return &s.Animations }, parse: parseAnimation, str: func([]Animation) string { return "" }})
	registerAnimationLonghands()

	for _, p := range properties {
		if strings.HasSuffix(p.name, "-color") || p.name == "outline-style" || p.name == "text-decoration-style" {
			p.paintOnly = true
		}
	}
	properties["visibility"].paintOnly = true
	registerShorthands()
}

func transformStr(v []TransformOp) string {
	var p []string
	for _, o := range v {
		switch o.Fn {
		case "translate":
			p = append(p, "translate("+o.Len[0].String()+", "+o.Len[1].String()+")")
		case "scale":
			p = append(p, "scale("+fnum(o.Args[0])+", "+fnum(o.Args[1])+")")
		case "rotate":
			p = append(p, "rotate("+fnum(o.Args[0])+"deg)")
		case "skew":
			p = append(p, "skew("+fnum(o.Args[0])+"deg, "+fnum(o.Args[1])+"deg)")
		case "matrix":
			var n []string
			for _, a := range o.Args {
				n = append(n, fnum(a))
			}
			p = append(p, "matrix("+strings.Join(n, ", ")+")")
		}
	}
	if p == nil {
		return "none"
	}
	return strings.Join(p, " ")
}

func parseShadow(ts []Token) ([]Shadow, bool) {
	if len(ts) == 1 && ts[0].is("none") {
		return nil, true
	}
	var out []Shadow
	for _, part := range split(ts, Comma) {
		s := Shadow{Color: Color{Current: true}}
		n := 0
		for _, t := range words(part) {
			if t.is("inset") {
				s.Inset = true
			} else if c, ok := parseColor(t); ok {
				s.Color = c
			} else if l, ok := parseLen(t); ok && n < 4 {
				*[]*Length{&s.X, &s.Y, &s.Blur, &s.Spread}[n] = l
				n++
			} else {
				return nil, false
			}
		}
		if n < 2 {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func lerpShadows(a, b []Shadow, t float64) []Shadow {
	n := max(len(a), len(b))
	out := make([]Shadow, n)
	for i := range n {
		var x, y Shadow
		if i < len(a) {
			x = a[i]
		} else {
			x = Shadow{Inset: b[i].Inset}
		}
		if i < len(b) {
			y = b[i]
		} else {
			y = Shadow{Inset: a[i].Inset}
		}
		if x.Inset != y.Inset {
			return b
		}
		out[i] = Shadow{lerpLength(x.X, y.X, t), lerpLength(x.Y, y.Y, t), lerpLength(x.Blur, y.Blur, t),
			lerpLength(x.Spread, y.Spread, t), lerpColor(x.Color, y.Color, t), x.Inset}
	}
	return out
}

func parseFamily(ts []Token) ([]string, bool) {
	var out []string
	for _, p := range split(ts, Comma) {
		var w []string
		for _, t := range words(p) {
			if t.Kind != Ident && t.Kind != String {
				return nil, false
			}
			w = append(w, t.Text)
		}
		if len(w) == 0 {
			return nil, false
		}
		out = append(out, strings.Join(w, " "))
	}
	return out, true
}

func parseContent(ts []Token) ([]ContentItem, bool) {
	if len(ts) == 1 && (ts[0].is("none") || ts[0].is("normal")) {
		return nil, true
	}
	out := []ContentItem{}
	for i, t := range ts {
		if t.delim("/") && i > 0 { // alternative text
			break
		}
		switch t.Kind {
		case String:
			out = append(out, ContentItem{Kind: "string", Text: t.Text})
		case URL:
			out = append(out, ContentItem{Kind: "url", Text: t.Text})
		case Ident:
			switch k := strings.ToLower(t.Text); k {
			case "open-quote", "close-quote", "no-open-quote", "no-close-quote":
				out = append(out, ContentItem{Kind: k})
			default:
				return nil, false
			}
		case Func:
			args := split(t.Args, Comma)
			if len(args[0]) != 1 {
				return nil, false
			}
			c := ContentItem{Kind: t.Text, Text: args[0][0].Text, Type: "decimal"}
			rest := args[1:]
			if t.Text == "counters" {
				if len(rest) == 0 || len(rest[0]) != 1 {
					return nil, false
				}
				c.Sep = rest[0][0].Text
				rest = rest[1:]
			} else if t.Text != "attr" && t.Text != "counter" {
				return nil, false
			}
			if len(rest) > 0 && len(rest[0]) == 1 {
				c.Type = rest[0][0].Text
			}
			out = append(out, c)
		default:
			return nil, false
		}
	}
	return out, true
}

func parseTrack(t Token) (Track, bool) {
	if t.Kind == Func {
		switch t.Text {
		case "minmax":
			a := split(t.Args, Comma)
			if len(a) != 2 || len(a[0]) != 1 || len(a[1]) != 1 {
				return Track{}, false
			}
			lo, ok1 := parseTrack(a[0][0])
			hi, ok2 := parseTrack(a[1][0])
			if lo.Min.U == Fr {
				return Track{}, false
			}
			return Track{Min: lo.Min, Max: hi.Max}, ok1 && ok2
		case "fit-content":
			a := words(t.Args)
			if len(a) != 1 {
				return Track{}, false
			}
			l, ok := parseLen(a[0])
			return Track{Min: auto, Max: Length{U: FitContent}, Fit: l}, ok
		}
	}
	if t.Kind == Dim && t.Unit == "fr" {
		return Track{Min: auto, Max: Length{V: math.Max(0, t.Num), U: Fr}}, t.Num >= 0
	}
	l, ok := parseSize(t)
	return Track{Min: l, Max: l}, ok && l.U != NoneU
}

func compTracks(v []Track, x *context) []Track {
	out := make([]Track, len(v))
	for i, t := range v {
		out[i] = Track{t.Min.compute(x), t.Max.compute(x), t.Fit.compute(x)}
	}
	return out
}

func parseTemplate(ts []Token) (GridTemplate, bool) {
	g := GridTemplate{AutoAt: -1}
	if len(ts) == 1 && ts[0].is("none") {
		return g, true
	}
	g.src = spaced(ts)
	list := func(ts []Token, tr *[]Track, names *[][]string) bool {
		*names = append(*names, nil)
		for _, t := range ts {
			if t.Kind == Space {
				continue
			}
			if t.Kind == Brack {
				for _, w := range words(t.Args) {
					n := len(*names) - 1
					(*names)[n] = append((*names)[n], w.Text)
				}
				continue
			}
			k, ok := parseTrack(t)
			if !ok {
				return false
			}
			*tr = append(*tr, k)
			*names = append(*names, nil)
		}
		return true
	}
	// Splice repeat() lists into the main list as they are met.
	join := func(tr []Track, names [][]string) {
		if g.Names == nil {
			g.Names = [][]string{nil}
		}
		last := len(g.Names) - 1
		g.Names[last] = append(append([]string(nil), g.Names[last]...), names[0]...)
		g.Tracks = append(g.Tracks, tr...)
		g.Names = append(g.Names, names[1:]...)
	}
	for _, t := range ts {
		var tr []Track
		var names [][]string
		if t.Kind == Func && t.Text == "repeat" {
			a := split(t.Args, Comma)
			if len(a) != 2 || len(a[0]) != 1 || !list(a[1], &tr, &names) || len(tr) == 0 {
				return g, false
			}
			if n := a[0][0]; n.Kind == Num && n.Num >= 1 {
				for range min(int(n.Num), 1000) {
					join(tr, names)
				}
			} else if (n.is("auto-fill") || n.is("auto-fit")) && g.Auto == nil {
				g.Auto, g.AutoNames, g.AutoAt, g.AutoFit = tr, names, len(g.Tracks), n.is("auto-fit")
			} else {
				return g, false
			}
			continue
		}
		if !list([]Token{t}, &tr, &names) {
			return g, false
		}
		join(tr, names)
	}
	if g.Names == nil {
		g.Names = [][]string{nil}
	}
	return g, true
}

func parseGridLine(ts []Token) (GridLine, bool) {
	if len(ts) == 1 && ts[0].is("auto") {
		return GridLine{Auto: true}, true
	}
	var g GridLine
	for _, t := range ts {
		switch {
		case t.is("span"):
			g.Span = true
		case t.Kind == Num:
			g.N = int(t.Num)
		case t.Kind == Ident:
			g.Name = t.Text
		default:
			return g, false
		}
	}
	if g.Span && g.N == 0 {
		g.N = 1
	}
	return g, len(ts) > 0 && (g.N != 0 || g.Name != "") && !(g.Span && g.N < 1)
}

func parseTransition(ts []Token) ([]Transition, bool) {
	if len(ts) == 1 && ts[0].is("none") {
		return nil, true
	}
	var out []Transition
	for _, p := range split(ts, Comma) {
		tr := Transition{Prop: "all", Ease: easings["ease"]}
		times := 0
		for _, t := range words(p) {
			if v, ok := parseTime(t); ok {
				if times == 0 {
					tr.Duration = v
				} else {
					tr.Delay = v
				}
				times++
			} else if e, ok := parseEasing(t); ok {
				tr.Ease = e
			} else if t.is("allow-discrete") || t.is("normal") {
			} else if t.Kind == Ident {
				tr.Prop = strings.ToLower(t.Text)
			} else {
				return nil, false
			}
		}
		out = append(out, tr)
	}
	return out, true
}

func parseAnimation(ts []Token) ([]Animation, bool) {
	if len(ts) == 1 && ts[0].is("none") {
		return nil, true
	}
	var out []Animation
	for _, p := range split(ts, Comma) {
		a := Animation{Ease: easings["ease"], Count: 1, Direction: "normal", Fill: "none"}
		times := 0
		for _, t := range words(p) {
			low := strings.ToLower(t.Text)
			if v, ok := parseTime(t); ok {
				if times == 0 {
					a.Duration = v
				} else {
					a.Delay = v
				}
				times++
			} else if e, ok := parseEasing(t); ok {
				a.Ease = e
			} else if t.Kind == Num {
				a.Count = t.Num
			} else if t.is("infinite") {
				a.Count = math.Inf(1)
			} else if t.is("normal") || t.is("reverse") || t.is("alternate") || t.is("alternate-reverse") {
				a.Direction = low
			} else if t.is("none") || t.is("forwards") || t.is("backwards") || t.is("both") {
				a.Fill = low
			} else if t.is("running") || t.is("paused") {
				a.Paused = t.is("paused")
			} else if (t.Kind == Ident || t.Kind == String) && a.Name == "" {
				a.Name = t.Text
			} else {
				return nil, false
			}
		}
		out = append(out, a)
	}
	return out, true
}

// registerAnimationLonghands adds transition-* and animation-* properties,
// each of which edits one field of the combined lists.
func registerAnimationLonghands() {
	edit := func(name string, tr func(*Transition, Token) bool, an func(*Animation, Token) bool) {
		properties[name] = &property{name: name,
			parse: func(ts []Token) (any, bool) {
				var out []Token
				for _, p := range split(ts, Comma) {
					if len(p) != 1 {
						return nil, false
					}
					if tr != nil && !tr(&Transition{}, p[0]) || an != nil && !an(&Animation{}, p[0]) {
						return nil, false
					}
					out = append(out, p[0])
				}
				return out, true
			},
			apply: func(s *Style, v any, _ *context) {
				ts := v.([]Token)
				if tr != nil {
					l := append([]Transition(nil), s.Transitions...)
					for len(l) < len(ts) {
						l = append(l, Transition{Prop: "all", Ease: easings["ease"]})
					}
					for i := range l {
						tr(&l[i], ts[i%len(ts)])
					}
					s.Transitions = l
					return
				}
				l := append([]Animation(nil), s.Animations...)
				for len(l) < len(ts) {
					l = append(l, Animation{Ease: easings["ease"], Count: 1, Direction: "normal", Fill: "none"})
				}
				for i := range l {
					an(&l[i], ts[i%len(ts)])
				}
				s.Animations = l
			},
			copy: func(d, s *Style) {}, str: func(*Style) string { return "" }, equal: func(a, b *Style) bool { return true }}
	}
	edit("transition-property", func(t *Transition, k Token) bool { t.Prop = strings.ToLower(k.Text); return k.Kind == Ident }, nil)
	edit("transition-duration", func(t *Transition, k Token) (ok bool) { t.Duration, ok = parseTime(k); return }, nil)
	edit("transition-delay", func(t *Transition, k Token) (ok bool) { t.Delay, ok = parseTime(k); return }, nil)
	edit("transition-timing-function", func(t *Transition, k Token) (ok bool) { t.Ease, ok = parseEasing(k); return }, nil)
	edit("animation-name", nil, func(a *Animation, k Token) bool {
		a.Name = k.Text
		if k.is("none") {
			a.Name = ""
		}
		return k.Kind == Ident || k.Kind == String
	})
	edit("animation-duration", nil, func(a *Animation, k Token) (ok bool) { a.Duration, ok = parseTime(k); return })
	edit("animation-delay", nil, func(a *Animation, k Token) (ok bool) { a.Delay, ok = parseTime(k); return })
	edit("animation-timing-function", nil, func(a *Animation, k Token) (ok bool) { a.Ease, ok = parseEasing(k); return })
	edit("animation-iteration-count", nil, func(a *Animation, k Token) bool {
		a.Count = k.Num
		if k.is("infinite") {
			a.Count = math.Inf(1)
			return true
		}
		return k.Kind == Num
	})
	edit("animation-direction", nil, func(a *Animation, k Token) bool { a.Direction = strings.ToLower(k.Text); return k.Kind == Ident })
	edit("animation-fill-mode", nil, func(a *Animation, k Token) bool { a.Fill = strings.ToLower(k.Text); return k.Kind == Ident })
	edit("animation-play-state", nil, func(a *Animation, k Token) bool { a.Paused = k.is("paused"); return k.Kind == Ident })
}
