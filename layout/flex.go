package layout

import (
	"math"
	"sort"
	"strings"
)

func (b *Box) flowItems() []*Box {
	var out []*Box
	for _, c := range b.Children {
		if !c.outOfFlow() {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Style.Order < out[j].Style.Order })
	return out
}

func (t *Tree) flexIntrinsic(b *Box) (lo, hi float64) {
	items := b.flowItems()
	row := strings.HasPrefix(b.Style.FlexDir, "row")
	gap := b.Style.ColGap.Resolve(0)
	for i, c := range items {
		a, z := t.outer(c)
		if bs := c.Style.Basis; row && bs.Definite() && !bs.HasPct() && bs.V > 0 {
			t.edges(c, 0)
			v, _ := t.borderW(c, bs, 0)
			z = math.Max(a, v+c.Margin[left]+c.Margin[right])
			if c.Style.Grow > 0 {
				_, m := t.outer(c)
				z = math.Max(z, m)
			}
		}
		if !row {
			lo, hi = math.Max(lo, a), math.Max(hi, z)
			continue
		}
		if i > 0 {
			hi += gap
			if b.Style.FlexWrap == "nowrap" {
				lo += gap
			}
		}
		hi += z
		if b.Style.FlexWrap == "nowrap" {
			lo += a
		} else {
			lo = math.Max(lo, a)
		}
	}
	return
}

type flexItem struct {
	b              *Box
	base, main     float64 // border-box main sizes
	lo, hi         float64
	mm             float64 // main-axis margins
	cross, cm      float64 // border-box cross size and margins
	frozen         bool
	pos, cpos, asc float64
}

func alignOf(self, items string) string {
	if self == "auto" || self == "" {
		self = items
	}
	switch self {
	case "normal", "":
		return "stretch"
	case "start", "self-start", "left":
		return "flex-start"
	case "end", "self-end", "right":
		return "flex-end"
	case "first baseline":
		return "baseline"
	}
	return self
}

// distribute returns the initial offset and spacing for free space among n
// items, according to a justify-content or align-content value.
func distribute(how string, free float64, n int, reverse bool) (start, between float64) {
	switch how {
	case "center":
		start = free / 2
	case "flex-end":
		start = free
	case "end", "right":
		if !reverse {
			start = free
		}
	case "start", "left":
		if reverse {
			start = free
		}
	case "space-between":
		if n > 1 && free > 0 {
			between = free / float64(n-1)
		}
	case "space-around":
		if free > 0 {
			between = free / float64(n)
			start = between / 2
		} else {
			start = free / 2
		}
	case "space-evenly":
		if free > 0 {
			between = free / float64(n+1)
			start = between
		} else {
			start = free / 2
		}
	}
	return
}

// flex lays out a flex container and returns its content height. innerH is
// -1 when indefinite; minH and maxH bound an automatic height.
func (t *Tree) flex(b *Box, innerW, innerH, minH, maxH float64) float64 {
	s := b.Style
	row := strings.HasPrefix(s.FlexDir, "row")
	reverse := strings.HasSuffix(s.FlexDir, "reverse")
	if s.Direction == "rtl" && row {
		reverse = !reverse
	}
	mainGap, crossGap := s.ColGap.Resolve(innerW), s.RowGap.Resolve(math.Max(0, innerH))
	main, cross := innerW, innerH
	ms, me, cs, ce := left, right, top, bottom // edge indices
	if !row {
		mainGap, crossGap = crossGap, mainGap
		main, cross = innerH, innerW
		ms, me, cs, ce = top, bottom, left, right
	}
	for _, c := range b.Children {
		if c.outOfFlow() {
			c.sx, c.sy = b.contentX(), b.contentY()
			// The static position follows centring, which pages rely on.
			t.edges(c, innerW)
			if alignOf(c.Style.AlignSelf, s.AlignItems) == "center" || s.JustifyContent == "center" {
				sz := t.measure(c, innerW, innerH, -1, -1)
				jc, ac := s.JustifyContent == "center", alignOf(c.Style.AlignSelf, s.AlignItems) == "center"
				if !row {
					jc, ac = ac, jc
				}
				if jc {
					c.sx += (innerW - sz.w) / 2
				}
				if ac && innerH >= 0 {
					c.sy += (innerH - sz.h) / 2
				}
			}
		}
	}
	boxes := b.flowItems()
	if len(boxes) == 0 {
		return 0
	}
	single := s.FlexWrap == "nowrap"
	items := make([]*flexItem, len(boxes))
	for i, c := range boxes {
		t.edges(c, innerW)
		it := &flexItem{b: c, mm: c.Margin[ms] + c.Margin[me], cm: c.Margin[cs] + c.Margin[ce]}
		items[i] = it
		cst := c.Style
		scroll := c.Scrolls()
		if row {
			lo, hi := t.minMaxW(c, innerW)
			spec, has := t.borderW(c, cst.Width, innerW)
			v, ok := 0.0, false
			if !cst.BasisContent && !cst.Basis.IsAuto() {
				v, ok = t.borderW(c, cst.Basis, innerW)
			} else if !cst.BasisContent {
				v, ok = spec, has
			}
			var mn, mx float64
			if !ok || cst.MinW.IsAuto() && !scroll {
				mn, mx = t.intrinsicAuto(c)
				if c.Kind == Replaced {
					mn, mx = t.intrinsic(c)
				}
			}
			if !ok {
				v = mx
				if cst.AspectRatio > 0 && c.Kind != Replaced {
					if h, ok := t.borderH(c, cst.Height, innerH); ok {
						v = h * cst.AspectRatio
					}
				}
			}
			if cst.MinW.IsAuto() && !scroll {
				lo = mn
				if has && spec < lo {
					lo = spec
				}
				lo = math.Min(lo, hi)
			}
			it.base, it.lo, it.hi = v, lo, hi
		} else {
			// The cross size is needed to measure the height.
			fw := -1.0
			if alignOf(cst.AlignSelf, s.AlignItems) == "stretch" && cst.Width.IsAuto() && single && !cst.Margin[left].IsAuto() && !cst.Margin[right].IsAuto() && c.Kind != Replaced {
				lo, hi := t.minMaxW(c, innerW)
				fw = clampSize(innerW-it.cm, lo, hi)
			} else if c.Kind != Replaced && cst.Width.IsAuto() {
				lo, hi := t.minMaxW(c, innerW)
				a, z := t.intrinsicAuto(c)
				fw = clampSize(math.Min(z, math.Max(a, innerW-it.cm)), lo, hi)
			}
			it.cross = fw
			lo, hi := t.minMaxH(c, innerH)
			v, ok := 0.0, false
			if !cst.BasisContent && !cst.Basis.IsAuto() {
				v, ok = t.borderH(c, cst.Basis, innerH)
			} else if !cst.BasisContent {
				v, ok = t.borderH(c, cst.Height, innerH)
			}
			autoMin := cst.MinH.IsAuto() && !scroll
			if !ok || autoMin && cst.Shrink > 0 && innerH >= 0 {
				h := t.measure(c, innerW, innerH, fw, -1).h
				if !ok {
					v = h
				}
				if autoMin {
					lo = math.Min(h, hi)
				}
			}
			it.base, it.lo, it.hi = v, lo, hi
		}
		it.main = clampSize(it.base, it.lo, it.hi)
	}

	// Lines.
	var lines [][]*flexItem
	if single {
		lines = [][]*flexItem{items}
	} else {
		limit := main
		if limit < 0 {
			limit = maxH
		}
		var cur []*flexItem
		sum := 0.0
		for _, it := range items {
			w := it.main + it.mm
			if len(cur) > 0 && sum+mainGap+w > limit+0.01 {
				lines = append(lines, cur)
				cur, sum = nil, 0
			}
			if len(cur) > 0 {
				sum += mainGap
			}
			cur = append(cur, it)
			sum += w
		}
		lines = append(lines, cur)
	}
	if main < 0 { // column with automatic height
		for _, l := range lines {
			sum := mainGap * float64(len(l)-1)
			for _, it := range l {
				sum += it.main + it.mm
			}
			main = math.Max(main, sum)
		}
		main = clampSize(main, minH, maxH)
	}
	for _, l := range lines {
		resolveFlex(l, main-mainGap*float64(len(l)-1))
	}

	// Cross sizes.
	type lineInfo struct{ size, pos, asc float64 }
	info := make([]lineInfo, len(lines))
	for i, l := range lines {
		desc := 0.0
		for _, it := range l {
			var sz size
			if row {
				sz = t.measure(it.b, innerW, innerH, it.main, -1)
				it.cross = sz.h
			} else {
				sz = t.measure(it.b, innerW, innerH, it.cross, it.main)
				it.cross = sz.w
			}
			it.asc = sz.first
			if math.IsNaN(it.asc) {
				it.asc = sz.h
			}
			it.asc += it.b.Margin[top]
			if row && alignOf(it.b.Style.AlignSelf, s.AlignItems) == "baseline" {
				info[i].asc = math.Max(info[i].asc, it.asc)
				desc = math.Max(desc, it.cross+it.cm-it.asc)
			} else {
				info[i].size = math.Max(info[i].size, it.cross+it.cm)
			}
		}
		info[i].size = math.Max(info[i].size, info[i].asc+desc)
	}
	total := crossGap * float64(len(lines)-1)
	for _, l := range info {
		total += l.size
	}
	box := cross // size available for lines
	if box < 0 {
		box = clampSize(total, minH, maxH)
	}
	if single {
		info[0].size = box
	} else {
		how := s.AlignContent
		free := box - total
		start, between := 0.0, 0.0
		if (how == "normal" || how == "stretch") && free > 0 {
			for i := range info {
				info[i].size += free / float64(len(info))
			}
		} else {
			start, between = distribute(how, free, len(lines), false)
		}
		y := start
		for i := range info {
			info[i].pos = y
			y += info[i].size + crossGap + between
		}
	}
	if s.FlexWrap == "wrap-reverse" {
		for i := range info {
			info[i].pos = box - info[i].pos - info[i].size
		}
	}

	for i, l := range lines {
		used := mainGap * float64(len(l)-1)
		autos := 0
		for _, it := range l {
			used += it.main + it.mm
			for _, e := range []int{ms, me} {
				if it.b.Style.Margin[e].IsAuto() {
					autos++
				}
			}
		}
		free := main - used
		start, between := 0.0, 0.0
		each := 0.0
		if autos > 0 && free > 0 {
			each = free / float64(autos)
		} else {
			start, between = distribute(s.JustifyContent, free, len(l), reverse)
		}
		p := start
		for _, it := range l {
			c := it.b
			cst := c.Style
			align := alignOf(cst.AlignSelf, s.AlignItems)
			autoCS, autoCE := cst.Margin[cs].IsAuto(), cst.Margin[ce].IsAuto()
			// Final layout, stretched where applicable.
			if row {
				fh := -1.0
				if align == "stretch" && cst.Height.IsAuto() && !autoCS && !autoCE && !(c.Kind == Replaced && t.ratio(c) > 0) {
					lo, hi := t.minMaxH(c, innerH)
					fh = clampSize(math.Max(0, info[i].size-it.cm), lo, hi)
				}
				t.layout(c, innerW, innerH, it.main, fh, nil, 0, 0)
				it.cross = c.H
			} else {
				fw := it.cross
				if align == "stretch" && cst.Width.IsAuto() && !autoCS && !autoCE && c.Kind != Replaced {
					lo, hi := t.minMaxW(c, innerW)
					fw = clampSize(math.Max(0, info[i].size-it.cm), lo, hi)
				}
				t.layout(c, innerW, innerH, fw, it.main, nil, 0, 0)
				it.cross = c.W
			}
			mstart, mend := c.Margin[ms], c.Margin[me]
			if reverse {
				mstart, mend = mend, mstart
			}
			if cst.Margin[ms].IsAuto() && !reverse || cst.Margin[me].IsAuto() && reverse {
				mstart += each
			}
			if cst.Margin[me].IsAuto() && !reverse || cst.Margin[ms].IsAuto() && reverse {
				mend += each
			}
			it.pos = p + mstart
			p += mstart + it.main + mend + mainGap + between
			room := info[i].size - it.cross - it.cm
			it.cpos = info[i].pos + c.Margin[cs]
			switch {
			case autoCS && autoCE:
				it.cpos += math.Max(0, room/2)
			case autoCS:
				it.cpos += math.Max(0, room)
			case autoCE:
			case align == "center":
				it.cpos += room / 2
			case align == "flex-end" && s.FlexWrap != "wrap-reverse", align == "flex-start" && s.FlexWrap == "wrap-reverse":
				it.cpos += room
			case align == "baseline" && row:
				it.cpos += info[i].asc - it.asc
			}
			if reverse {
				it.pos = main - it.pos - it.main
			}
			if row {
				c.X, c.Y = b.contentX()+it.pos, b.contentY()+it.cpos
			} else {
				c.X, c.Y = b.contentX()+it.cpos, b.contentY()+it.pos
			}
		}
	}
	if f := lines[0][0].b; !math.IsNaN(f.First) {
		b.First = f.Y + f.First
	}
	if l := items[len(items)-1].b; !math.IsNaN(l.First) {
		b.Last = b.First
	}
	if row {
		return total
	}
	return main
}

// resolveFlex distributes free space among the items of one line.
func resolveFlex(l []*flexItem, space float64) {
	sum := 0.0
	for _, it := range l {
		sum += it.main + it.mm
	}
	grow := sum < space
	for _, it := range l {
		f := it.b.Style.Shrink
		if grow {
			f = it.b.Style.Grow
		}
		it.frozen = f == 0 || grow && it.base > it.main || !grow && it.base < it.main
	}
	first := math.NaN()
	for {
		free, factors, scaled := space, 0.0, 0.0
		open := 0
		for _, it := range l {
			free -= it.mm
			if it.frozen {
				free -= it.main
				continue
			}
			open++
			free -= it.base
			if grow {
				factors += it.b.Style.Grow
			} else {
				factors += it.b.Style.Shrink
				scaled += it.b.Style.Shrink * it.base
			}
		}
		if open == 0 {
			return
		}
		if math.IsNaN(first) {
			first = free
		}
		if factors < 1 && math.Abs(first*factors) < math.Abs(free) {
			free = first * factors
		}
		violation := 0.0
		target := make([]float64, len(l))
		for i, it := range l {
			if it.frozen {
				continue
			}
			v := it.base
			if grow && factors > 0 {
				v += free * it.b.Style.Grow / factors
			} else if !grow && scaled > 0 {
				v += free * it.b.Style.Shrink * it.base / scaled
			}
			target[i] = v
			it.main = clampSize(v, it.lo, it.hi)
			violation += it.main - v
		}
		for i, it := range l {
			if !it.frozen && (violation == 0 || violation > 0 && it.main > target[i] || violation < 0 && it.main < target[i]) {
				it.frozen = true
			}
		}
	}
}
