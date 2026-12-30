package css

import (
	"math"
	"strconv"
	"strings"
)

// Unit classifies a Length. After computation only Px, Pct, CalcU and the
// keyword units remain.
type Unit uint8

const (
	Px Unit = iota
	Pct_
	Auto
	NoneU
	MinContent
	MaxContent
	FitContent
	CalcU
	Fr
	NumU // unitless, inside calc()
	Em
	Rem
	Ex
	Ch
	Lh
	Vw
	Vh
	Vmin
	Vmax
)

type Length struct {
	V    float64
	U    Unit
	Calc *Calc
}

// Calc is a math expression: a leaf when Op is 0.
type Calc struct {
	Op   byte // '+', '-', '*', '/', 'm' min, 'M' max, 'c' clamp
	Args []*Calc
	Leaf Length
}

func L(px float64) Length { return Length{V: px} }

func (l Length) IsAuto() bool { return l.U == Auto }

// Definite reports whether the length resolves given a definite base.
func (l Length) Definite() bool { return l.U == Px || l.U == Pct_ || l.U == CalcU }

func (l Length) HasPct() bool { return l.U == Pct_ || l.U == CalcU }

// Resolve returns the used value relative to base; keywords yield 0.
func (l Length) Resolve(base float64) float64 {
	switch l.U {
	case Px:
		return l.V
	case Pct_:
		return l.V * base / 100
	case CalcU:
		return l.Calc.eval(base)
	}
	return 0
}

func (c *Calc) eval(base float64) float64 {
	if c.Op == 0 {
		if c.Leaf.U == NumU {
			return c.Leaf.V
		}
		return c.Leaf.Resolve(base)
	}
	r := c.Args[0].eval(base)
	switch c.Op {
	case 'c':
		return math.Max(r, math.Min(c.Args[1].eval(base), c.Args[2].eval(base)))
	}
	for _, a := range c.Args[1:] {
		v := a.eval(base)
		switch c.Op {
		case '+':
			r += v
		case '-':
			r -= v
		case '*':
			r *= v
		case '/':
			r /= v
		case 'm':
			r = math.Min(r, v)
		case 'M':
			r = math.Max(r, v)
		}
	}
	return r
}

func (c *Calc) hasPct() bool {
	if c.Op == 0 {
		return c.Leaf.U == Pct_
	}
	for _, a := range c.Args {
		if a.hasPct() {
			return true
		}
	}
	return false
}

func (c *Calc) compute(x *context) *Calc {
	if c.Op == 0 {
		return &Calc{Leaf: c.Leaf.compute(x)}
	}
	n := &Calc{Op: c.Op}
	for _, a := range c.Args {
		n.Args = append(n.Args, a.compute(x))
	}
	return n
}

// context supplies the reference values for relative units.
type context struct {
	em, rem, lh, vw, vh float64
	weight              int // inherited font-weight
}

func (l Length) compute(x *context) Length {
	switch l.U {
	case Em:
		return L(l.V * x.em)
	case Rem:
		return L(l.V * x.rem)
	case Ex, Ch:
		return L(l.V * x.em * 0.5)
	case Lh:
		return L(l.V * x.lh)
	case Vw:
		return L(l.V * x.vw / 100)
	case Vh:
		return L(l.V * x.vh / 100)
	case Vmin:
		return L(l.V * math.Min(x.vw, x.vh) / 100)
	case Vmax:
		return L(l.V * math.Max(x.vw, x.vh) / 100)
	case CalcU:
		c := l.Calc.compute(x)
		if !c.hasPct() {
			return L(finite(c.eval(0)))
		}
		return Length{U: CalcU, Calc: c}
	}
	return l
}

func finite(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return math.Max(-1e7, math.Min(1e7, v))
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func lerpLength(a, b Length, t float64) Length {
	switch {
	case a.U == b.U && (a.U == Px || a.U == Pct_):
		return Length{V: lerp(a.V, b.V, t), U: a.U}
	case a.Definite() && b.Definite():
		leaf := func(l Length) *Calc {
			if l.U == CalcU {
				return l.Calc
			}
			return &Calc{Leaf: l}
		}
		scale := func(l Length, k float64) *Calc {
			return &Calc{Op: '*', Args: []*Calc{leaf(l), {Leaf: Length{V: k, U: NumU}}}}
		}
		return Length{U: CalcU, Calc: &Calc{Op: '+', Args: []*Calc{scale(a, 1-t), scale(b, t)}}}
	case t < 0.5:
		return a
	}
	return b
}

var unitNames = map[string]struct {
	u Unit
	k float64
}{
	"px": {Px, 1}, "em": {Em, 1}, "rem": {Rem, 1}, "ex": {Ex, 1}, "ch": {Ch, 1}, "lh": {Lh, 1},
	"pt": {Px, 96.0 / 72}, "pc": {Px, 16}, "in": {Px, 96}, "cm": {Px, 96 / 2.54}, "mm": {Px, 9.6 / 2.54}, "q": {Px, 2.4 / 2.54},
	"vw": {Vw, 1}, "vh": {Vh, 1}, "vmin": {Vmin, 1}, "vmax": {Vmax, 1}, "fr": {Fr, 1},
	"svw": {Vw, 1}, "svh": {Vh, 1}, "dvw": {Vw, 1}, "dvh": {Vh, 1}, "lvw": {Vw, 1}, "lvh": {Vh, 1}, "vi": {Vw, 1}, "vb": {Vh, 1},
}

func fnum(v float64) string {
	v = math.Round(v*1e4) / 1e4
	if v == 0 {
		v = 0 // drop negative zero
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func (l Length) String() string {
	switch l.U {
	case Px:
		return fnum(l.V) + "px"
	case Pct_:
		return fnum(l.V) + "%"
	case Fr:
		return fnum(l.V) + "fr"
	case NumU:
		return fnum(l.V)
	case NoneU:
		return "none"
	case MinContent:
		return "min-content"
	case MaxContent:
		return "max-content"
	case FitContent:
		return "fit-content"
	case CalcU:
		return "calc(" + l.Calc.String() + ")"
	}
	return "auto"
}

func (c *Calc) String() string {
	if c.Op == 0 {
		return c.Leaf.String()
	}
	var parts []string
	for _, a := range c.Args {
		s := a.String()
		if a.Op != 0 && strings.IndexByte("+-*/", a.Op) >= 0 {
			s = "(" + s + ")"
		}
		parts = append(parts, s)
	}
	switch c.Op {
	case 'm':
		return "min(" + strings.Join(parts, ", ") + ")"
	case 'M':
		return "max(" + strings.Join(parts, ", ") + ")"
	case 'c':
		return "clamp(" + strings.Join(parts, ", ") + ")"
	}
	return strings.Join(parts, " "+string(c.Op)+" ")
}

// parseNumeric parses a number, dimension, percentage or math function. A
// plain number yields U == NumU.
func parseNumeric(t Token) (Length, bool) {
	switch t.Kind {
	case Num:
		return Length{V: t.Num, U: NumU}, true
	case Pct:
		return Length{V: t.Num, U: Pct_}, true
	case Dim:
		u, ok := unitNames[t.Unit]
		return Length{V: t.Num * u.k, U: u.u}, ok
	case Func:
		c, ok := parseMath(t)
		if !ok {
			return Length{}, false
		}
		if c.Op == 0 {
			return c.Leaf, true
		}
		if c.unitless() {
			return Length{V: finite(c.eval(0)), U: NumU}, true
		}
		return Length{U: CalcU, Calc: c}, true
	}
	return Length{}, false
}

func (c *Calc) unitless() bool {
	if c.Op == 0 {
		return c.Leaf.U == NumU
	}
	for _, a := range c.Args {
		if !a.unitless() {
			return false
		}
	}
	return true
}

func parseMath(t Token) (*Calc, bool) {
	switch t.Text {
	case "calc", "-webkit-calc", "":
		return parseSum(words(t.Args))
	case "min", "max", "clamp":
		c := &Calc{Op: map[string]byte{"min": 'm', "max": 'M', "clamp": 'c'}[t.Text]}
		for _, a := range split(t.Args, Comma) {
			v, ok := parseSum(words(a))
			if !ok {
				return nil, false
			}
			c.Args = append(c.Args, v)
		}
		if t.Text == "clamp" && len(c.Args) != 3 {
			return nil, false
		}
		return c, true
	}
	return nil, false
}

func parseSum(ts []Token) (*Calc, bool) {
	pos := 0
	operand := func() (*Calc, bool) {
		if pos >= len(ts) {
			return nil, false
		}
		t := ts[pos]
		pos++
		if t.Kind == Paren {
			return parseSum(words(t.Args))
		}
		if t.Kind == Ident && strings.EqualFold(t.Text, "pi") {
			return &Calc{Leaf: Length{V: math.Pi, U: NumU}}, true
		}
		l, ok := parseNumeric(t)
		if l.U == CalcU {
			return l.Calc, ok
		}
		return &Calc{Leaf: l}, ok
	}
	product := func() (*Calc, bool) {
		l, ok := operand()
		for ok && pos < len(ts) && (ts[pos].delim("*") || ts[pos].delim("/")) {
			op := ts[pos].Text[0]
			pos++
			var r *Calc
			if r, ok = operand(); ok {
				if op == '/' && !r.unitless() {
					return nil, false
				}
				l = &Calc{Op: op, Args: []*Calc{l, r}}
			}
		}
		return l, ok
	}
	l, ok := product()
	for ok && pos < len(ts) {
		if !ts[pos].delim("+") && !ts[pos].delim("-") {
			return nil, false
		}
		op := ts[pos].Text[0]
		pos++
		var r *Calc
		if r, ok = product(); ok {
			l = &Calc{Op: op, Args: []*Calc{l, r}}
		}
	}
	return l, ok
}

// ---- colour

// Color is non-premultiplied sRGB. Current marks the currentcolor keyword.
type Color struct {
	R, G, B, A uint8
	Current    bool
}

var Transparent = Color{}
var Black = Color{A: 255}

func (c Color) String() string {
	if c.Current {
		return "currentcolor"
	}
	if c.A == 255 {
		return "rgb(" + strconv.Itoa(int(c.R)) + ", " + strconv.Itoa(int(c.G)) + ", " + strconv.Itoa(int(c.B)) + ")"
	}
	return "rgba(" + strconv.Itoa(int(c.R)) + ", " + strconv.Itoa(int(c.G)) + ", " + strconv.Itoa(int(c.B)) + ", " +
		strconv.FormatFloat(math.Round(float64(c.A)/255*100)/100, 'f', -1, 64) + ")"
}

func lerpColor(a, b Color, t float64) Color {
	if a.Current || b.Current {
		if t < 0.5 {
			return a
		}
		return b
	}
	// Interpolate premultiplied so that fading to transparent keeps its hue.
	aa, ba := float64(a.A), float64(b.A)
	alpha := lerp(aa, ba, t)
	if alpha <= 0 {
		return Color{}
	}
	ch := func(x, y uint8) uint8 { return clamp8(lerp(float64(x)*aa, float64(y)*ba, t) / alpha) }
	return Color{R: ch(a.R, b.R), G: ch(a.G, b.G), B: ch(a.B, b.B), A: clamp8(alpha)}
}

func clamp8(v float64) uint8 {
	return uint8(math.Max(0, math.Min(255, math.Round(v))))
}

// ParseColor parses a CSS colour string.
func ParseColor(s string) (Color, bool) {
	ts := trim(Tokenize(s))
	if len(ts) != 1 {
		return Color{}, false
	}
	return parseColor(ts[0])
}

func parseColor(t Token) (Color, bool) {
	switch t.Kind {
	case Ident:
		n := strings.ToLower(t.Text)
		switch n {
		case "transparent":
			return Transparent, true
		case "currentcolor":
			return Color{Current: true}, true
		}
		if v, ok := namedColors[n]; ok {
			return Color{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, true
		}
	case Hash:
		return parseHex(t.Text)
	case Func:
		return parseColorFunc(t)
	}
	return Color{}, false
}

func parseHex(s string) (Color, bool) {
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return Color{}, false
	}
	x := func(sh uint) uint8 { return uint8(v>>sh&15) * 17 }
	switch len(s) {
	case 3:
		return Color{R: x(8), G: x(4), B: x(0), A: 255}, true
	case 4:
		return Color{R: x(12), G: x(8), B: x(4), A: x(0)}, true
	case 6:
		return Color{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, true
	case 8:
		return Color{R: uint8(v >> 24), G: uint8(v >> 16), B: uint8(v >> 8), A: uint8(v)}, true
	}
	return Color{}, false
}

func parseColorFunc(t Token) (Color, bool) {
	if t.Text == "color-mix" {
		return colorMix(t)
	}
	var v []Length
	var hueUnit [4]float64
	for _, a := range words(t.Args) {
		if a.Kind == Comma || a.delim("/") {
			continue
		}
		if len(v) == 4 {
			return Color{}, false
		}
		if a.is("none") {
			v = append(v, Length{U: NumU})
			continue
		}
		if deg, ok := parseAngle(a); ok && a.Kind == Dim {
			hueUnit[len(v)] = 1
			v = append(v, Length{V: deg, U: NumU})
			continue
		}
		l, ok := parseNumeric(a)
		if !ok || l.U != NumU && l.U != Pct_ {
			return Color{}, false
		}
		v = append(v, l)
	}
	if len(v) < 3 {
		return Color{}, false
	}
	// val scales percentages so that 100% equals full.
	val := func(i int, full float64) float64 {
		if v[i].U == Pct_ {
			return v[i].V / 100 * full
		}
		return v[i].V
	}
	alpha := 1.0
	if len(v) == 4 {
		alpha = math.Max(0, math.Min(1, val(3, 1)))
	}
	mk := func(r, g, b float64) (Color, bool) {
		return Color{R: clamp8(r * 255), G: clamp8(g * 255), B: clamp8(b * 255), A: clamp8(alpha * 255)}, true
	}
	switch t.Text {
	case "rgb", "rgba":
		return mk(val(0, 255)/255, val(1, 255)/255, val(2, 255)/255)
	case "hsl", "hsla":
		h, s, l := v[0].V, v[1].V/100, v[2].V/100
		f := func(n float64) float64 {
			k := math.Mod(n+h/30, 12)
			if k < 0 {
				k += 12
			}
			return l - s*math.Min(l, 1-l)*math.Max(-1, math.Min(math.Min(k-3, 9-k), 1))
		}
		return mk(f(0), f(8), f(4))
	case "hwb":
		w, b := v[1].V/100, v[2].V/100
		if w+b >= 1 {
			g := w / (w + b)
			return mk(g, g, g)
		}
		f := func(n float64) float64 {
			k := math.Mod(n+v[0].V/30, 12)
			if k < 0 {
				k += 12
			}
			return (0.5-0.5*math.Max(-1, math.Min(math.Min(k-3, 9-k), 1)))*(1-w-b) + w
		}
		return mk(f(0), f(8), f(4))
	case "oklab", "oklch":
		l, a, b := val(0, 1), val(1, 0.4), val(2, 0.4)
		if t.Text == "oklch" {
			a, b = polar(a, v[2].V)
		}
		return mk(oklab(l, a, b))
	case "lab", "lch":
		l, a, b := val(0, 100), val(1, 125), val(2, 125)
		if t.Text == "lch" {
			c := val(1, 150)
			a, b = polar(c, v[2].V)
		}
		return mk(cielab(l, a, b))
	}
	return Color{}, false
}

func polar(c, deg float64) (float64, float64) {
	s, k := math.Sincos(deg * math.Pi / 180)
	return c * k, c * s
}

func gamma(v float64) float64 {
	if v <= 0.0031308 {
		return 12.92 * v
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func oklab(L, a, b float64) (float64, float64, float64) {
	l := math.Pow(L+0.3963377774*a+0.2158037573*b, 3)
	m := math.Pow(L-0.1055613458*a-0.0638541728*b, 3)
	s := math.Pow(L-0.0894841775*a-1.2914855480*b, 3)
	return gamma(4.0767416621*l - 3.3077115913*m + 0.2309699292*s),
		gamma(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s),
		gamma(-0.0041960863*l - 0.7034186147*m + 1.7076147010*s)
}

func cielab(L, a, b float64) (float64, float64, float64) {
	fy := (L + 16) / 116
	inv := func(f float64) float64 {
		if c := f * f * f; c > 216.0/24389 {
			return c
		}
		return (116*f - 16) * 27 / 24389
	}
	x, y, z := inv(fy+a/500)*0.96422, inv(fy), inv(fy-b/200)*0.82521 // D50
	return gamma(3.1338561*x - 1.6168667*y - 0.4906146*z),
		gamma(-0.9787684*x + 1.9161415*y + 0.0334540*z),
		gamma(0.0719453*x - 0.2289914*y + 1.4052427*z)
}

// colorMix implements color-mix(), always interpolating in sRGB.
func colorMix(t Token) (Color, bool) {
	args := split(t.Args, Comma)
	if len(args) != 3 {
		return Color{}, false
	}
	var c [2]Color
	p := [2]float64{-1, -1}
	for i, a := range args[1:] {
		found := false
		for _, w := range words(a) {
			if w.Kind == Pct {
				p[i] = w.Num / 100
			} else if x, ok := parseColor(w); ok {
				c[i], found = x, true
			}
		}
		if !found {
			return Color{}, false
		}
	}
	switch {
	case p[0] < 0 && p[1] < 0:
		p = [2]float64{0.5, 0.5}
	case p[0] < 0:
		p[0] = 1 - p[1]
	case p[1] < 0:
		p[1] = 1 - p[0]
	}
	sum := p[0] + p[1]
	if sum <= 0 {
		return Color{}, false
	}
	m := lerpColor(c[0], c[1], p[1]/sum)
	if sum < 1 {
		m.A = clamp8(float64(m.A) * sum)
	}
	return m, true
}

// parseAngle returns degrees.
func parseAngle(t Token) (float64, bool) {
	if t.Kind == Num && t.Num == 0 {
		return 0, true
	}
	if t.Kind == Func && t.Text == "calc" {
		// Evaluate by treating degrees as plain numbers.
		args := append([]Token(nil), t.Args...)
		for i := range args {
			if d, ok := parseAngle(args[i]); ok && args[i].Kind == Dim {
				args[i] = Token{Kind: Num, Num: d}
			}
		}
		if c, ok := parseSum(words(args)); ok && c.unitless() {
			return c.eval(0), true
		}
	}
	if t.Kind != Dim {
		return 0, false
	}
	switch t.Unit {
	case "deg":
		return t.Num, true
	case "rad":
		return t.Num * 180 / math.Pi, true
	case "turn":
		return t.Num * 360, true
	case "grad":
		return t.Num * 0.9, true
	}
	return 0, false
}

// parseTime returns seconds.
func parseTime(t Token) (float64, bool) {
	if t.Kind != Dim {
		return 0, false
	}
	switch t.Unit {
	case "s":
		return t.Num, true
	case "ms":
		return t.Num / 1000, true
	}
	return 0, false
}

// ---- images

type ImageKind uint8

const (
	NoImage ImageKind = iota
	URLImage
	LinearGradient
	RadialGradient
	ConicGradient
)

type Stop struct {
	Color  Color
	Pos    Length
	HasPos bool
}

type Image struct {
	Kind      ImageKind
	URL       string
	Repeating bool
	Angle     float64 // degrees; for linear gradients 0 points up
	ToX, ToY  int     // "to <corner>" direction, overrides Angle when non-zero
	Circle    bool
	Extent    string // closest-side etc., "" when Size is given
	Size      [2]Length
	Pos       [2]Length
	Stops     []Stop
	src       string
}

func parseImage(t Token) (Image, bool) {
	switch {
	case t.is("none"):
		return Image{}, true
	case t.Kind == URL:
		return Image{Kind: URLImage, URL: t.Text, src: Serialize([]Token{t})}, true
	case t.Kind != Func:
		return Image{}, false
	}
	im := Image{src: Serialize([]Token{t})}
	name := strings.TrimPrefix(t.Text, "-webkit-")
	if rest, ok := strings.CutPrefix(name, "repeating-"); ok {
		im.Repeating, name = true, rest
	}
	args := split(t.Args, Comma)
	first := words(args[0])
	if len(first) == 0 {
		return im, false
	}
	center := [2]Length{{V: 50, U: Pct_}, {V: 50, U: Pct_}}
	// Split off "at <position>".
	at := func() bool {
		im.Pos = center
		for i := range first {
			if first[i].is("at") {
				p, ok := parsePosition(first[i+1:])
				im.Pos = p
				first = first[:i]
				return ok
			}
		}
		return true
	}
	switch name {
	case "linear-gradient":
		im.Kind, im.Angle = LinearGradient, 180
		if a, ok := parseAngle(first[0]); ok {
			im.Angle = a
			args = args[1:]
		} else if first[0].is("to") {
			for _, w := range first[1:] {
				switch strings.ToLower(w.Text) {
				case "left":
					im.ToX = -1
				case "right":
					im.ToX = 1
				case "top":
					im.ToY = -1
				case "bottom":
					im.ToY = 1
				}
			}
			args = args[1:]
		}
	case "radial-gradient":
		im.Kind, im.Extent = RadialGradient, "farthest-corner"
		if _, ok := parseColor(first[0]); ok {
			im.Pos = center
			break
		}
		if !at() {
			return im, false
		}
		n := 0
		for _, w := range first {
			switch s := strings.ToLower(w.Text); {
			case w.is("circle"):
				im.Circle = true
			case w.is("ellipse"):
			case w.Kind == Ident && (strings.HasPrefix(s, "closest-") || strings.HasPrefix(s, "farthest-")):
				im.Extent = s
			default:
				l, ok := parseLen(w)
				if !ok || n == 2 {
					return im, false
				}
				im.Extent = ""
				im.Size[n] = l
				n++
			}
		}
		if n == 1 {
			im.Circle = true
			im.Size[1] = im.Size[0]
		}
		args = args[1:]
	case "conic-gradient":
		im.Kind = ConicGradient
		if _, ok := parseColor(first[0]); ok {
			im.Pos = center
			break
		}
		if !at() {
			return im, false
		}
		if len(first) == 2 && first[0].is("from") {
			a, ok := parseAngle(first[1])
			if !ok {
				return im, false
			}
			im.Angle = a
		}
		args = args[1:]
	default:
		return im, false
	}
	for _, a := range args {
		w := words(a)
		if len(w) == 0 {
			return im, false
		}
		c, ok := parseColor(w[0])
		if !ok {
			return im, false // includes interpolation hints
		}
		s := Stop{Color: c}
		if len(w) == 1 {
			im.Stops = append(im.Stops, s)
		}
		for _, p := range w[1:] {
			if d, ok := parseAngle(p); ok && p.Kind == Dim {
				s.Pos = Length{V: d / 3.6, U: Pct_}
			} else if s.Pos, ok = parseLen(p); !ok {
				return im, false
			}
			s.HasPos = true
			im.Stops = append(im.Stops, s)
		}
	}
	return im, len(im.Stops) >= 1
}

func (im Image) compute(x *context) Image {
	for i := range im.Pos {
		im.Pos[i] = im.Pos[i].compute(x)
		im.Size[i] = im.Size[i].compute(x)
	}
	if im.Stops != nil {
		st := append([]Stop(nil), im.Stops...)
		for i := range st {
			st[i].Pos = st[i].Pos.compute(x)
		}
		im.Stops = st
	}
	return im
}

func (im Image) String() string {
	if im.Kind == NoImage {
		return "none"
	}
	return im.src
}

func parsePosition(ts []Token) ([2]Length, bool) {
	p := [2]Length{{V: 50, U: Pct_}, {V: 50, U: Pct_}}
	if len(ts) == 0 || len(ts) > 4 {
		return p, false
	}
	set := [2]bool{}
	for i := 0; i < len(ts); i++ {
		t := ts[i]
		axis, v := -1, 0.0
		switch {
		case t.is("left"):
			axis = 0
		case t.is("right"):
			axis, v = 0, 100
		case t.is("top"):
			axis = 1
		case t.is("bottom"):
			axis, v = 1, 100
		case t.is("center"):
			if len(ts) == 2 && i == 0 && (ts[1].is("left") || ts[1].is("right")) {
				axis = 1
			} else if set[0] {
				axis = 1
			} else {
				axis = 0
			}
			v = 50
		default:
			l, ok := parseLen(t)
			if !ok {
				return p, false
			}
			axis = 0
			if set[0] {
				axis = 1
			}
			p[axis] = l
			set[axis] = true
			continue
		}
		l := Length{V: v, U: Pct_}
		// "right 10px" offsets from that edge.
		if len(ts) > 2 && i+1 < len(ts) && !t.is("center") {
			if o, ok := parseLen(ts[i+1]); ok {
				i++
				if v == 100 {
					l = Length{U: CalcU, Calc: &Calc{Op: '-', Args: []*Calc{{Leaf: l}, asCalc(o)}}}
				} else {
					l = o
				}
			}
		}
		p[axis] = l
		set[axis] = true
	}
	return p, true
}

func asCalc(l Length) *Calc {
	if l.U == CalcU {
		return l.Calc
	}
	return &Calc{Leaf: l}
}

// ---- transforms

type TransformOp struct {
	Fn   string // translate, scale, rotate, skew, matrix
	Len  [2]Length
	Args [6]float64
}

func parseTransform(ts []Token) ([]TransformOp, bool) {
	if len(ts) == 1 && ts[0].is("none") {
		return nil, true
	}
	var out []TransformOp
	for _, t := range ts {
		if t.Kind != Func {
			return nil, false
		}
		var lens []Length
		var nums []float64
		for _, a := range split(t.Args, Comma) {
			if len(a) != 1 {
				return nil, false
			}
			if d, ok := parseAngle(a[0]); ok && a[0].Kind != Num {
				lens, nums = append(lens, Length{}), append(nums, d)
				continue
			}
			l, ok := parseNumeric(a[0])
			if !ok {
				return nil, false
			}
			n := l.V
			if l.U == Pct_ && strings.HasPrefix(t.Text, "scale") {
				n /= 100
			}
			if l.U == NumU {
				l.U = Px
			}
			lens, nums = append(lens, l), append(nums, n)
		}
		n := len(nums)
		op := TransformOp{}
		switch t.Text {
		case "translate", "translate3d":
			op.Fn, op.Len[0] = "translate", lens[0]
			if n > 1 {
				op.Len[1] = lens[1]
			}
		case "translatex":
			op.Fn, op.Len[0] = "translate", lens[0]
		case "translatey":
			op.Fn, op.Len[1] = "translate", lens[0]
		case "translatez", "perspective", "rotatex", "rotatey", "scalez":
			continue // no 3D rendering
		case "scale", "scale3d":
			op.Fn, op.Args[0], op.Args[1] = "scale", nums[0], nums[0]
			if n > 1 {
				op.Args[1] = nums[1]
			}
		case "scalex":
			op.Fn, op.Args[0], op.Args[1] = "scale", nums[0], 1
		case "scaley":
			op.Fn, op.Args[0], op.Args[1] = "scale", 1, nums[0]
		case "rotate", "rotatez":
			op.Fn, op.Args[0] = "rotate", nums[0]
		case "rotate3d":
			if n < 4 {
				return nil, false
			}
			op.Fn, op.Args[0] = "rotate", nums[3]
		case "skew":
			op.Fn, op.Args[0] = "skew", nums[0]
			if n > 1 {
				op.Args[1] = nums[1]
			}
		case "skewx":
			op.Fn, op.Args[0] = "skew", nums[0]
		case "skewy":
			op.Fn, op.Args[1] = "skew", nums[0]
		case "matrix":
			if n != 6 {
				return nil, false
			}
			op.Fn = "matrix"
			copy(op.Args[:], nums)
		default:
			return nil, false
		}
		out = append(out, op)
	}
	return out, true
}

// lerpTransform interpolates matching lists; "none" acts as the identity.
func lerpTransform(a, b []TransformOp, t float64) []TransformOp {
	identity := func(o TransformOp) TransformOp {
		n := TransformOp{Fn: o.Fn}
		if o.Fn == "scale" {
			n.Args = [6]float64{1, 1}
		} else if o.Fn == "matrix" {
			n.Args = [6]float64{1, 0, 0, 1, 0, 0}
		}
		return n
	}
	n := max(len(a), len(b))
	out := make([]TransformOp, n)
	for i := range n {
		var x, y TransformOp
		switch {
		case i >= len(a):
			y = b[i]
			x = identity(y)
		case i >= len(b):
			x = a[i]
			y = identity(x)
		default:
			x, y = a[i], b[i]
		}
		if x.Fn != y.Fn {
			if t < 0.5 {
				return a
			}
			return b
		}
		out[i].Fn = x.Fn
		for k := range x.Args {
			out[i].Args[k] = lerp(x.Args[k], y.Args[k], t)
		}
		for k := range x.Len {
			out[i].Len[k] = lerpLength(x.Len[k], y.Len[k], t)
		}
	}
	return out
}

// ---- timing functions

// Easing maps progress to output; the zero value is linear.
type Easing struct {
	Bezier *[4]float64
	Steps  int
	Start  bool
}

var easings = map[string]Easing{
	"linear": {}, "ease": {Bezier: &[4]float64{0.25, 0.1, 0.25, 1}}, "ease-in": {Bezier: &[4]float64{0.42, 0, 1, 1}},
	"ease-out": {Bezier: &[4]float64{0, 0, 0.58, 1}}, "ease-in-out": {Bezier: &[4]float64{0.42, 0, 0.58, 1}},
	"step-start": {Steps: 1, Start: true}, "step-end": {Steps: 1},
}

func parseEasing(t Token) (Easing, bool) {
	if t.Kind == Ident {
		e, ok := easings[strings.ToLower(t.Text)]
		return e, ok
	}
	if t.Kind != Func {
		return Easing{}, false
	}
	args := split(t.Args, Comma)
	switch t.Text {
	case "cubic-bezier":
		var b [4]float64
		if len(args) != 4 {
			return Easing{}, false
		}
		for i, a := range args {
			if len(a) != 1 || a[0].Kind != Num {
				return Easing{}, false
			}
			b[i] = a[0].Num
		}
		return Easing{Bezier: &b}, true
	case "steps":
		if len(args[0]) != 1 || args[0][0].Kind != Num || args[0][0].Num < 1 {
			return Easing{}, false
		}
		e := Easing{Steps: int(args[0][0].Num)}
		if len(args) > 1 && len(args[1]) == 1 {
			e.Start = args[1][0].is("start") || args[1][0].is("jump-start")
		}
		return e, true
	}
	return Easing{}, false
}

func (e Easing) At(t float64) float64 {
	if e.Steps > 0 {
		k := math.Floor(t * float64(e.Steps))
		if e.Start {
			k++
		}
		return math.Min(k/float64(e.Steps), 1)
	}
	if e.Bezier == nil || t <= 0 || t >= 1 {
		return t
	}
	b := e.Bezier
	f := func(p1, p2, u float64) float64 {
		v := 1 - u
		return 3*v*v*u*p1 + 3*v*u*u*p2 + u*u*u
	}
	lo, hi := 0.0, 1.0
	for range 24 { // x is monotonic in the parameter
		m := (lo + hi) / 2
		if f(b[0], b[2], m) < t {
			lo = m
		} else {
			hi = m
		}
	}
	return f(b[1], b[3], (lo+hi)/2)
}
