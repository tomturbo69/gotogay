package layout

import (
	"math"

	"gotogay/css"
)

// margins is a set of adjoining margins being collapsed.
type margins struct{ pos, neg float64 }

func (m margins) with(v float64) margins {
	return margins{math.Max(m.pos, v), math.Min(m.neg, v)}
}
func (m margins) join(o margins) margins {
	return margins{math.Max(m.pos, o.pos), math.Min(m.neg, o.neg)}
}
func (m margins) v() float64 { return m.pos + m.neg }

// ---- floats

type floatBox struct {
	l, t, r, b float64
	left       bool
}

// bfc is a block formatting context; coordinates are relative to the border
// box of the box that establishes it.
type bfc struct {
	floats []floatBox
	last   float64 // top of the most recent float
}

// span returns the free horizontal range at y for a band of height h.
func (fc *bfc) span(y, h, l, r float64) (float64, float64) {
	for _, f := range fc.floats {
		if f.b > y+0.01 && f.t < y+math.Max(h, 0.02)-0.01 && f.b > f.t {
			if f.left {
				l = math.Max(l, f.r)
			} else {
				r = math.Min(r, f.l)
			}
		}
	}
	return l, r
}

func (fc *bfc) nextBottom(y float64) float64 {
	n := math.Inf(1)
	for _, f := range fc.floats {
		if f.b > y+0.01 {
			n = math.Min(n, f.b)
		}
	}
	return n
}

func (fc *bfc) clear(side string, y float64) float64 {
	for _, f := range fc.floats {
		if side == "both" || side == "left" && f.left || side == "right" && !f.left {
			y = math.Max(y, f.b)
		}
	}
	return y
}

func (fc *bfc) bottom() float64 {
	b := math.Inf(-1)
	for _, f := range fc.floats {
		b = math.Max(b, f.b)
	}
	return b
}

// placeFloat positions a laid-out float between l and r at or below y.
func (t *Tree) placeFloat(b *Box, fc *bfc, l, r, y float64) {
	y = math.Max(y, fc.last)
	if b.Style.Clear != "none" {
		y = fc.clear(b.Style.Clear, y)
	}
	w, h := b.W+b.Margin[left]+b.Margin[right], b.H+b.Margin[top]+b.Margin[bottom]
	for {
		a, z := fc.span(y, h, l, r)
		if z-a >= w-0.01 || a == l && z == r {
			x := a
			isLeft := b.Style.Float != "right"
			if !isLeft {
				x = z - w
			}
			fc.floats = append(fc.floats, floatBox{x, y, x + w, y + h, isLeft})
			fc.last = y
			b.X, b.Y = x+b.Margin[left], y+b.Margin[top]
			return
		}
		y = fc.nextBottom(y)
	}
}

// ---- box sizes

func clampSize(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func (t *Tree) edges(b *Box, cbW float64) {
	s := b.Style
	for i := range 4 {
		b.Margin[i] = s.Margin[i].Resolve(cbW)
		b.Padding[i] = math.Max(0, s.Padding[i].Resolve(cbW))
		if b.Sides != nil {
			b.Border[i] = b.Sides[i].W()
		} else {
			b.Border[i] = s.Border[i].W()
		}
	}
	if b.Kind == TableCell || b.Kind == TableRow || b.Kind == TableGroup {
		b.Margin = [4]float64{}
	}
	if b.Kind == TableRow || b.Kind == TableGroup {
		b.Padding, b.Border = [4]float64{}, [4]float64{}
	}
}

func (b *Box) hpb() float64 {
	return b.Border[left] + b.Border[right] + b.Padding[left] + b.Padding[right]
}
func (b *Box) vpb() float64 {
	return b.Border[top] + b.Border[bottom] + b.Padding[top] + b.Padding[bottom]
}

// borderW converts a specified width to a border-box width. ok is false for
// automatic and indefinite values.
func (t *Tree) borderW(b *Box, l css.Length, cbW float64) (float64, bool) {
	switch l.U {
	case css.MinContent, css.MaxContent, css.FitContent:
		lo, hi := t.intrinsicAuto(b)
		switch l.U {
		case css.MinContent:
			return lo, true
		case css.MaxContent:
			return hi, true
		}
		return math.Min(hi, math.Max(lo, cbW-b.Margin[left]-b.Margin[right])), true
	}
	if !l.Definite() || l.HasPct() && cbW < 0 {
		return 0, false
	}
	v := l.Resolve(cbW)
	if b.Style.BoxSizing == "content-box" {
		v += b.hpb()
	}
	return math.Max(v, b.hpb()), true
}

func (t *Tree) borderH(b *Box, l css.Length, cbH float64) (float64, bool) {
	if !l.Definite() || l.HasPct() && cbH < 0 {
		return 0, false
	}
	v := l.Resolve(cbH)
	if b.Style.BoxSizing == "content-box" {
		v += b.vpb()
	}
	return math.Max(v, b.vpb()), true
}

func (t *Tree) minMaxW(b *Box, cbW float64) (lo, hi float64) {
	hi = math.Inf(1)
	if v, ok := t.borderW(b, b.Style.MaxW, cbW); ok {
		hi = v
	}
	if v, ok := t.borderW(b, b.Style.MinW, cbW); ok {
		lo = v
	}
	return lo, math.Max(lo, hi)
}

func (t *Tree) minMaxH(b *Box, cbH float64) (lo, hi float64) {
	hi = math.Inf(1)
	if v, ok := t.borderH(b, b.Style.MaxH, cbH); ok {
		hi = v
	}
	if v, ok := t.borderH(b, b.Style.MinH, cbH); ok {
		lo = v
	}
	return lo, math.Max(lo, hi)
}

// ratio returns width/height for boxes with a preferred aspect ratio.
func (t *Tree) ratio(b *Box) float64 {
	if b.Kind == Replaced {
		if w, h, ok := t.natural(b); ok && h > 0 && w > 0 {
			return w / h
		}
	}
	return b.Style.AspectRatio
}

func attrNum(b *Box, name string) float64 {
	v := 0.0
	for _, c := range b.Node.Get(name) {
		if c < '0' || c > '9' {
			break
		}
		v = v*10 + float64(c-'0')
	}
	return v
}

// natural returns the intrinsic content size of a replaced box.
func (t *Tree) natural(b *Box) (w, h float64, ok bool) {
	if b.URL != "" {
		w, h, ok, _ = t.Env.Image(b.URL)
		return
	}
	if b.Node == nil {
		return 0, 0, false
	}
	switch b.Node.Tag {
	case "canvas", "video", "svg", "embed", "object":
		w, h = 300, 150
		if v := attrNum(b, "width"); v > 0 {
			w = v
		}
		if v := attrNum(b, "height"); v > 0 {
			h = v
		}
		return w, h, true
	case "audio":
		return 300, 40, true
	}
	return 0, 0, false
}

// replacedSize returns the border-box size of a replaced element.
func (t *Tree) replacedSize(b *Box, cbW, cbH, fw, fh float64) (float64, float64) {
	hp, vp := b.hpb(), b.vpb()
	w, h := fw, fh
	if w < 0 {
		if v, ok := t.borderW(b, b.Style.Width, cbW); ok && b.Style.Width.Definite() {
			w = v
		}
	}
	if h < 0 {
		if v, ok := t.borderH(b, b.Style.Height, cbH); ok {
			h = v
		}
	}
	nw, nh, _ := t.natural(b)
	r := t.ratio(b)
	if b.Style.AspectRatio > 0 && nw == 0 {
		r = b.Style.AspectRatio
	}
	loW, hiW := t.minMaxW(b, cbW)
	loH, hiH := t.minMaxH(b, cbH)
	autoW, autoH := w < 0, h < 0
	switch {
	case autoW && autoH:
		w, h = nw+hp, nh+vp
		if r > 0 { // keep the ratio while applying limits
			if w > hiW {
				w = hiW
				h = (w-hp)/r + vp
			}
			if h > hiH {
				h = hiH
				w = (h-vp)*r + hp
			}
			if w < loW {
				w = loW
				h = (w-hp)/r + vp
			}
			if h < loH {
				h = loH
				w = (h-vp)*r + hp
			}
		}
	case autoW:
		if h = clampSize(h, loH, hiH); r > 0 {
			w = (h-vp)*r + hp
		} else {
			w = nw + hp
		}
	case autoH:
		if fw < 0 {
			w = clampSize(w, loW, hiW)
		}
		if r > 0 {
			h = (w-hp)/r + vp
		} else {
			h = nh + vp
		}
	}
	if fw < 0 {
		w = clampSize(w, loW, hiW)
	}
	if fh < 0 {
		h = clampSize(h, loH, hiH)
	}
	return w, h
}

// intrinsic returns the min- and max-content border-box widths, taking the
// width properties into account.
func (t *Tree) intrinsic(b *Box) (lo, hi float64) {
	if b.mm != nil {
		return b.mm[0], b.mm[1]
	}
	t.edges(b, 0)
	if b.Kind == Replaced {
		w, _ := t.replacedSize(b, 0, -1, -1, -1)
		lo, hi = w, w
		if b.Style.Width.HasPct() {
			lo, hi = 0, w
			if n, _, ok := t.natural(b); ok {
				hi = n + b.hpb()
			}
		} else if b.Style.MaxW.HasPct() {
			lo = 0
			if n, _, ok := t.natural(b); ok && b.Style.Width.IsAuto() {
				hi = n + b.hpb()
			}
		}
		b.mm = &[2]float64{lo, hi}
		return
	}
	if w := b.Style.Width; w.Definite() && !w.HasPct() && b.Kind != TableCell && b.Kind != Table {
		v, _ := t.borderW(b, w, 0)
		lo, hi = v, v
	} else {
		lo, hi = t.intrinsicAuto(b)
		switch w.U {
		case css.MinContent:
			hi = lo
		case css.MaxContent:
			lo = hi
		}
		if w.Definite() && !w.HasPct() { // cells and tables grow beyond their width
			v, _ := t.borderW(b, w, 0)
			lo, hi = math.Max(lo, v), math.Max(lo, v)
			if b.Kind == TableCell {
				l, _ := t.intrinsicAuto(b)
				lo = l
			}
		}
	}
	if v := b.Style.MaxW; v.Definite() && !v.HasPct() {
		m, _ := t.borderW(b, v, 0)
		lo, hi = math.Min(lo, m), math.Min(hi, m)
	}
	if v := b.Style.MinW; v.Definite() && !v.HasPct() {
		m, _ := t.borderW(b, v, 0)
		lo, hi = math.Max(lo, m), math.Max(hi, m)
	}
	b.mm = &[2]float64{lo, hi}
	return
}

// outer is intrinsic plus margins.
func (t *Tree) outer(b *Box) (lo, hi float64) {
	lo, hi = t.intrinsic(b)
	t.edges(b, 0)
	m := b.Margin[left] + b.Margin[right]
	return lo + m, hi + m
}

func (t *Tree) intrinsicAuto(b *Box) (lo, hi float64) {
	switch b.Kind {
	case Replaced:
		w, _ := t.replacedSize(b, 0, -1, -1, -1)
		return w, w
	case Flex:
		lo, hi = t.flexIntrinsic(b)
	case Grid:
		lo, hi = t.gridIntrinsic(b)
	case Table:
		lo, hi = t.tableIntrinsic(b)
		return
	default:
		if b.inlineCtx {
			lo, hi = t.inlineIntrinsic(b)
			if b.optWidth > 0 {
				lo, hi = b.optWidth, b.optWidth
			}
			break
		}
		floats := 0.0
		for _, c := range b.Children {
			if c.outOfFlow() {
				continue
			}
			a, z := t.outer(c)
			lo = math.Max(lo, a)
			if c.floating() {
				floats += z
				hi = math.Max(hi, floats)
			} else {
				hi, floats = math.Max(hi, z), 0
			}
		}
	}
	p := b.hpb()
	return lo + p, math.Max(lo, hi) + p
}

func (b *Box) shrinks() bool {
	return b.atomic || b.floating() || b.outOfFlow() || b.Kind == Table || b.Node != nil && b.Node.Tag == "legend" && b.Pseudo == ""
}

// width returns the used border-box width when nothing else forces it.
func (t *Tree) width(b *Box, cbW, cbH float64) float64 {
	if b.Kind == Replaced {
		w, _ := t.replacedSize(b, cbW, cbH, -1, -1)
		return w
	}
	avail := cbW - b.Margin[left] - b.Margin[right]
	w, ok := t.borderW(b, b.Style.Width, cbW)
	if !ok {
		if r := b.Style.AspectRatio; r > 0 {
			if h, ok2 := t.borderH(b, b.Style.Height, cbH); ok2 {
				w, ok = h*r, true
			}
		}
	}
	if ok {
		if b.Kind == Table {
			lo, _ := t.intrinsicAuto(b)
			w = math.Max(w, lo)
		}
	} else if b.shrinks() {
		lo, hi := t.intrinsicAuto(b)
		w = math.Min(hi, math.Max(lo, avail))
	} else {
		w = math.Max(avail, b.hpb())
	}
	lo, hi := t.minMaxW(b, cbW)
	return clampSize(w, lo, hi)
}

// establishes reports whether b starts a new block formatting context.
func (b *Box) establishes() bool {
	if b.Kind != Block || b.shrinks() || b.Scrolls() || b.Parent == nil {
		return true
	}
	switch b.Parent.Kind {
	case Flex, Grid:
		return true
	}
	return b.Style.Display == "flow-root"
}

func (b *Box) definiteH() float64 { return b.defH }

// ---- layout

// measure returns the size b would have, reusing earlier results.
func (t *Tree) measure(b *Box, cbW, cbH, fw, fh float64) size {
	if s, ok := b.sizes[key{cbW, cbH, fw, fh}]; ok {
		return s
	}
	t.layout(b, cbW, cbH, fw, fh, nil, 0, 0)
	return size{b.W, b.H, b.First, b.Last}
}

// layout sizes b and positions its content. cbW and cbH are the containing
// block's size, cbH being -1 when indefinite. fw and fh force the border-box
// size unless negative. fc is the surrounding formatting context, with b's
// border box at (ox, oy) in it.
func (t *Tree) layout(b *Box, cbW, cbH, fw, fh float64, fc *bfc, ox, oy float64) {
	t.edges(b, cbW)
	if b.Style.Position == "relative" {
		t.relative(b, cbW, cbH)
	}
	k := key{cbW, cbH, fw, fh}
	own := fc == nil || b.establishes()
	if b.done && b.last == k && (own || len(fc.floats) == 0 && b.pure) {
		return
	}
	b.done, b.last = true, k
	b.vshift = 0
	floats := 0
	if own {
		fc, ox, oy = &bfc{last: math.Inf(-1)}, 0, 0
	} else {
		floats = len(fc.floats)
	}
	b.outBottom = margins{}.with(b.Margin[bottom])

	if b.Kind == Replaced {
		b.W, b.H = t.replacedSize(b, cbW, cbH, fw, fh)
		b.First, b.Last = math.NaN(), math.NaN()
		t.remember(b, k)
		return
	}
	if fw >= 0 {
		b.W = math.Max(fw, b.hpb())
	} else {
		b.W = t.width(b, cbW, cbH)
	}
	vp := b.vpb()
	h := fh
	if h < 0 {
		if v, ok := t.borderH(b, b.Style.Height, cbH); ok {
			h = v
		} else if r := b.Style.AspectRatio; r > 0 {
			if b.Style.BoxSizing == "border-box" {
				h = b.W / r
			} else {
				h = b.ContentW()/r + vp
			}
		}
	}
	lo, hi := t.minMaxH(b, cbH)
	if h >= 0 && fh < 0 && b.Kind != Table && b.Kind != TableCell {
		h = clampSize(h, lo, hi)
	}
	b.defH = -1
	if h >= 0 {
		b.defH = math.Max(0, h-vp)
	}
	inner := b.ContentW()
	b.Lines = nil
	b.First, b.Last = math.NaN(), math.NaN()
	var ch float64
	switch b.Kind {
	case Flex:
		ch = t.flex(b, inner, b.defH, math.Max(0, lo-vp), hi-vp)
	case Grid:
		ch = t.grid(b, inner, b.defH, math.Max(0, lo-vp))
	case Table:
		ch = t.table(b, inner, b.defH)
	default:
		if b.inlineCtx {
			ch = t.inline(b, inner, fc, ox, oy)
		} else {
			ch = t.blocks(b, inner, fc, ox, oy, h < 0 && lo == 0)
		}
		if own {
			ch = math.Max(ch, fc.bottom()-b.contentY())
		}
	}
	switch {
	case h < 0:
		h = ch + vp
		if fh < 0 {
			h = clampSize(h, lo, hi)
		}
	case b.Kind == Table:
		h = math.Max(h, ch+vp)
	}
	b.H = math.Max(h, vp)
	if b.center {
		if d := (b.ContentH() - ch) / 2; d != 0 {
			b.shift(d)
		}
	}
	b.pure = !own && floats == 0 && len(fc.floats) == 0
	t.remember(b, k)
}

func (t *Tree) remember(b *Box, k key) {
	if b.sizes == nil || len(b.sizes) > 16 {
		b.sizes = map[key]size{}
	}
	b.sizes[k] = size{b.W, b.H, b.First, b.Last}
}

// shift moves the content of b down.
func (b *Box) shift(d float64) {
	for _, l := range b.Lines {
		l.Y += d
		l.Baseline += d
		for i := range l.Frags {
			f := &l.Frags[i]
			f.Y += d
			f.Base += d
			if f.Box.atomic {
				f.Box.Y += d
			}
		}
	}
	if !b.inlineCtx {
		for _, c := range b.Children {
			c.Y += d
		}
	}
	b.First += d
	b.Last += d
}

func (t *Tree) relative(b *Box, cbW, cbH float64) {
	in := b.Style.Inset
	b.DX, b.DY = 0, 0
	if in[left].Definite() {
		b.DX = in[left].Resolve(cbW)
	} else if in[right].Definite() {
		b.DX = -in[right].Resolve(cbW)
	}
	ok := func(l css.Length) bool { return l.Definite() && (cbH >= 0 || !l.HasPct()) }
	if ok(in[top]) {
		b.DY = in[top].Resolve(cbH)
	} else if ok(in[bottom]) {
		b.DY = -in[bottom].Resolve(cbH)
	}
}

// topMargins collects the margins that collapse at the top of b.
func (t *Tree) topMargins(b *Box, cbW float64) margins {
	t.edges(b, cbW)
	m := margins{}.with(b.Margin[top])
	if b.Kind != Block || b.inlineCtx || b.establishes() || b.Border[top]+b.Padding[top] > 0 {
		return m
	}
	inner := cbW
	for _, c := range b.Children {
		if c.outOfFlow() || c.floating() {
			continue
		}
		if c.Style.Clear != "none" {
			break
		}
		m = m.join(t.topMargins(c, inner))
		if !t.selfCollapsing(c) {
			break
		}
		m = m.with(c.Margin[bottom])
	}
	return m
}

// selfCollapsing reports whether a box has no content between its margins.
func (t *Tree) selfCollapsing(b *Box) bool {
	if b.Kind != Block || b.establishes() || b.vpb() > 0 || b.Style.AspectRatio > 0 {
		return false
	}
	if h := b.Style.Height; h.Definite() && h.V != 0 || b.Style.MinH.Definite() && b.Style.MinH.V > 0 {
		return false
	}
	if b.inlineCtx {
		for _, it := range t.inlineItems(b) {
			switch it.kind {
			case iAbs, iFloat:
			case iText:
				if it.run != nil || !it.collapsed {
					return false
				}
			case iOpen, iClose:
				t.edges(it.box, 0)
				if edge(it.box, left)+edge(it.box, right) != 0 {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	for _, c := range b.Children {
		if !c.outOfFlow() && !c.floating() {
			t.edges(c, 0)
			if !t.selfCollapsing(c) {
				return false
			}
		}
	}
	return true
}

// blocks lays out block-level children and returns the content height.
func (t *Tree) blocks(b *Box, width float64, fc *bfc, ox, oy float64, auto bool) float64 {
	cx, startY := b.contentX(), b.contentY()
	y := startY
	var prev margins
	merge := !b.establishes()
	atTop := merge && b.Border[top]+b.Padding[top] == 0
	b.Legend = nil
	align := b.Style.TextAlign
	for _, c := range b.Children {
		if c.outOfFlow() {
			c.sx, c.sy = cx, y+prev.v()
			continue
		}
		if c.floating() {
			t.layout(c, width, b.defH, -1, -1, nil, 0, 0)
			t.placeFloat(c, fc, ox+cx, ox+cx+width, oy+y+prev.v())
			c.X -= ox
			c.Y -= oy
			continue
		}
		if b.Legend == nil && y == startY && b.Node != nil && b.Node.Tag == "fieldset" && c.Node != nil && c.Node.Tag == "legend" {
			t.layout(c, width, b.defH, -1, -1, nil, 0, 0)
			c.X, c.Y = cx+c.Margin[left], 0
			b.Legend = c
			y = math.Max(startY, c.H+b.Padding[top])
			continue
		}
		m := prev.join(t.topMargins(c, width))
		cy := y
		if !atTop {
			cy += m.v()
		}
		if c.Style.Clear != "none" {
			if f := fc.clear(c.Style.Clear, math.Inf(-1)) - oy; f > cy {
				cy = f
				atTop = false
			}
		}
		avail := width
		x := cx + c.Margin[left]
		fw := -1.0
		if c.establishes() && len(fc.floats) > 0 {
			// Sit beside floats if there is room, below them otherwise.
			for {
				l, r := fc.span(oy+cy, 1, ox+cx, ox+cx+width)
				l, r = l-ox, r-ox
				if l == cx && r == cx+width {
					break
				}
				need, _ := t.intrinsic(c)
				t.edges(c, width)
				if !c.Style.Width.IsAuto() || c.shrinks() {
					need = t.width(c, width, b.defH)
				}
				if need <= r-l+0.01 {
					x = math.Max(x, l)
					if c.Style.Width.IsAuto() && !c.shrinks() {
						fw = math.Min(r, cx+width-c.Margin[right]) - x
						lo, hi := t.minMaxW(c, width)
						fw = clampSize(fw, lo, hi)
					}
					break
				}
				cy = fc.nextBottom(oy+cy) - oy
			}
		}
		t.layout(c, avail, b.defH, fw, -1, fc, ox+x, oy+cy)
		if fw < 0 {
			x = cx + t.blockX(c, width, align)
		}
		c.X, c.Y = x, cy
		if t.selfCollapsing(c) && c.H == 0 {
			prev = m.with(c.Margin[bottom])
			continue
		}
		atTop = false
		y = cy + c.H
		prev = c.outBottom
		if !math.IsNaN(c.First) && math.IsNaN(b.First) {
			b.First = c.Y + c.First
		}
		if !math.IsNaN(c.Last) {
			b.Last = c.Y + c.Last
		}
	}
	if merge && auto && b.Border[bottom]+b.Padding[bottom] == 0 {
		if !atTop {
			b.outBottom = b.outBottom.join(prev)
		}
		return y - startY
	}
	if atTop {
		return y - startY
	}
	return math.Max(0, y+prev.v()-startY)
}

// blockX resolves automatic horizontal margins.
func (t *Tree) blockX(c *Box, width float64, align string) float64 {
	s := c.Style
	free := width - c.W - c.Margin[left] - c.Margin[right]
	l, r := s.Margin[left].IsAuto(), s.Margin[right].IsAuto()
	if free > 0 {
		switch {
		case l && r:
			c.Margin[left], c.Margin[right] = free/2, free/2
		case l:
			c.Margin[left] = free
		case r:
			c.Margin[right] = free
		case align == "-webkit-center":
			return c.Margin[left] + free/2
		case align == "-webkit-right":
			return c.Margin[left] + free
		}
	}
	return c.Margin[left]
}

// Layout assigns geometry to the whole tree.
func (t *Tree) Layout() {
	r := t.Root
	if r == nil {
		return
	}
	t.edges(r, t.Env.ViewW)
	r.Parent = nil
	t.layout(r, t.Env.ViewW, t.Env.ViewH, -1, -1, nil, 0, 0)
	r.X, r.Y = t.blockX(r, t.Env.ViewW, ""), r.Margin[top]
	for _, b := range t.abs {
		t.position(b)
	}
	t.extents()
}

// position lays out an absolutely positioned box.
func (t *Tree) position(b *Box) {
	o := b.Owner
	x0, y0, w, h := o.Border[left], o.Border[top], o.W-o.Border[left]-o.Border[right], o.H-o.Border[top]-o.Border[bottom]
	if b.cb == t.Root && (!t.Root.positioned() && len(t.Root.Style.Transform) == 0 || b.Style.Position == "fixed") {
		x0, y0, w, h = -o.X, -o.Y, t.Env.ViewW, t.Env.ViewH
	} else if b.cb.Kind == Inline {
		if l, tp, r, bt, ok := b.cb.inlineBounds(); ok {
			x0, y0, w, h = l+b.cb.Border[left], tp+b.cb.Border[top], r-l-b.cb.Border[left]-b.cb.Border[right], bt-tp-b.cb.Border[top]-b.cb.Border[bottom]
		} else {
			x0, y0, w, h = b.cb.X, b.cb.Y, 0, 0
		}
	}
	// Static position in owner coordinates.
	sx, sy := b.sx, b.sy
	for p := b.sowner; p != nil && p != o; p = p.Owner {
		sx += p.X + p.DX
		sy += p.Y + p.DY
	}
	s := b.Style
	t.edges(b, w)
	in := s.Inset
	val := func(i int, base float64) (float64, bool) { return in[i].Resolve(base), in[i].Definite() }
	l, hasL := val(left, w)
	r, hasR := val(right, w)
	tp, hasT := val(top, h)
	bt, hasB := val(bottom, h)

	fw := -1.0
	if b.Kind != Replaced && b.Kind != Table && s.Width.IsAuto() {
		lo, hi := t.minMaxW(b, w)
		avail := w - l - r - b.Margin[left] - b.Margin[right]
		if hasL && hasR {
			fw = clampSize(math.Max(avail, b.hpb()), lo, hi)
		} else if s.AspectRatio == 0 {
			if !hasL && !hasR {
				avail = w - (sx - x0) - b.Margin[left] - b.Margin[right]
			}
			a, z := t.intrinsicAuto(b)
			fw = clampSize(math.Min(z, math.Max(a, avail)), lo, hi)
		}
	}
	fh := -1.0
	if b.Kind != Replaced && s.Height.IsAuto() && hasT && hasB && s.AspectRatio == 0 {
		lo, hi := t.minMaxH(b, h)
		fh = clampSize(math.Max(h-tp-bt-b.Margin[top]-b.Margin[bottom], b.vpb()), lo, hi)
	}
	t.layout(b, w, h, fw, fh, nil, 0, 0)
	auto := func(a, z int, free float64) {
		am, zm := s.Margin[a].IsAuto(), s.Margin[z].IsAuto()
		switch {
		case am && zm:
			if a == left {
				free = math.Max(0, free)
			}
			b.Margin[a], b.Margin[z] = free/2, free/2
		case am:
			b.Margin[a] = free
		case zm:
			b.Margin[z] = free
		}
	}
	if hasL && hasR {
		auto(left, right, w-l-r-b.W-b.Margin[left]-b.Margin[right])
	}
	if hasT && hasB {
		auto(top, bottom, h-tp-bt-b.H-b.Margin[top]-b.Margin[bottom])
	}
	switch {
	case hasL:
		b.X = x0 + l + b.Margin[left]
	case hasR:
		b.X = x0 + w - r - b.Margin[right] - b.W
	default:
		b.X = sx + b.Margin[left]
	}
	switch {
	case hasT:
		b.Y = y0 + tp + b.Margin[top]
	case hasB:
		b.Y = y0 + h - bt - b.Margin[bottom] - b.H
	default:
		b.Y = sy + b.Margin[top]
	}
}

// inlineBounds returns the border-box extent of an inline box's fragments in
// its container's coordinates.
func (b *Box) inlineBounds() (l, t, r, bt float64, ok bool) {
	l, t, r, bt = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	c := b.Parent
	for c.Kind == Inline {
		c = c.Parent
	}
	for _, ln := range c.Lines {
		for _, f := range ln.Frags {
			if f.Box == b {
				l, t, r, bt, ok = math.Min(l, f.X), math.Min(t, f.Y), math.Max(r, f.X+f.W), math.Max(bt, f.Y+f.H), true
			}
		}
	}
	return
}

// extents computes scrollable overflow.
func (t *Tree) extents() {
	owned := map[*Box][]*Box{}
	var walk func(b *Box)
	walk = func(b *Box) {
		for _, c := range b.Children {
			if c.Kind != Text && c.Kind != Inline && c.Kind != Break && !(c.Style.Position == "fixed" && c.cb == t.Root) {
				owned[c.Owner] = append(owned[c.Owner], c)
			}
			walk(c)
		}
	}
	walk(t.Root)
	var ext func(b *Box) (float64, float64)
	ext = func(b *Box) (float64, float64) {
		w, h := b.W-b.Border[right], b.H-b.Border[bottom]
		cw, ch := 0.0, 0.0 // extent of in-flow content, for end padding
		for _, l := range b.Lines {
			cw, ch = math.Max(cw, l.X+l.W), math.Max(ch, l.Y+l.H)
		}
		for _, c := range owned[b] {
			x, y := c.X+c.DX, c.Y+c.DY
			r, bt := x+c.W, y+c.H
			er, eb := ext(c)
			if !c.Scrolls() {
				r, bt = math.Max(r, x+er), math.Max(bt, y+eb)
			}
			w, h = math.Max(w, r), math.Max(h, bt)
			if !c.outOfFlow() {
				cw, ch = math.Max(cw, c.X+c.W+c.Margin[right]), math.Max(ch, c.Y+c.H+c.Margin[bottom])
			}
		}
		if b.Scrolls() {
			w, h = math.Max(w, cw+b.Padding[right]), math.Max(h, ch+b.Padding[bottom])
		} else {
			w, h = math.Max(w, cw), math.Max(h, ch)
		}
		b.ScrollW, b.ScrollH = w-b.Border[left], h-b.Border[top]
		return w, h
	}
	w, h := ext(t.Root)
	r := t.Root
	t.W = math.Max(r.X+w, r.X+r.W+r.Margin[right])
	t.H = math.Max(r.Y+h, r.Y+r.H+r.Margin[bottom])
}

// ScrollRange returns how far the box can be scrolled.
func (b *Box) ScrollRange() (x, y float64) {
	return math.Max(0, b.ScrollW-(b.W-b.Border[left]-b.Border[right])), math.Max(0, b.ScrollH-(b.H-b.Border[top]-b.Border[bottom]))
}

// Stick updates the offsets of sticky boxes for the current scroll
// positions; the page itself is scrolled to (px, py).
func (t *Tree) Stick(px, py float64) {
	for _, b := range t.stickies {
		if b.Kind == Inline || b.Owner == nil {
			continue
		}
		b.DX, b.DY = 0, 0
		// Find the scroll container and b's position inside it.
		x, y := b.X, b.Y
		p := b.Owner
		cx, cy, cw, ch := p.contentX(), p.contentY(), p.ContentW(), p.ContentH() // containing block in p
		ox, oy := 0.0, 0.0                                                       // of p in the scroller
		s := p
		for s != nil && !s.Scrolls() {
			ox += s.X + s.DX
			oy += s.Y + s.DY
			s = s.Owner
			if s == t.Root && !s.Scrolls() || s == nil {
				break
			}
		}
		vw, vh := t.Env.ViewW, t.Env.ViewH
		if s != nil && s != t.Root {
			px, py = s.Node.ScrollX+s.Border[left], s.Node.ScrollY+s.Border[top]
			vw, vh = s.W-s.Border[left]-s.Border[right], s.H-s.Border[top]-s.Border[bottom]
		} else if s != nil {
			ox += s.X
			oy += s.Y
		}
		in := b.Style.Inset
		if in[top].Definite() {
			want := py + in[top].Resolve(vh) - oy
			b.DY = math.Max(0, math.Min(want-y, cy+ch-b.H-b.Margin[bottom]-y))
		} else if in[bottom].Definite() {
			want := py + vh - in[bottom].Resolve(vh) - b.H - oy
			b.DY = math.Min(0, math.Max(want-y, cy+b.Margin[top]-y))
		}
		if in[left].Definite() {
			want := px + in[left].Resolve(vw) - ox
			b.DX = math.Max(0, math.Min(want-x, cx+cw-b.W-b.Margin[right]-x))
		}
	}
}
