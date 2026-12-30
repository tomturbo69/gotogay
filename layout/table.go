package layout

import (
	"math"

	"gotogay/css"
)

type tcell struct {
	b            *Box
	r, c, rs, cs int
}

type tableInfo struct {
	rows     []*Box
	groups   []*Box
	captions []*Box
	cells    []*tcell
	cols     int
	lo, hi   []float64
	fixed    []float64 // specified widths, or 0
	pct      []float64
	sx, sy   float64
}

func attrInt(b *Box, name string, def, limit int) int {
	if b.Node == nil {
		return def
	}
	if v := int(attrNum(b, name)); v > 0 {
		return min(v, limit)
	}
	return def
}

func (t *Tree) tableSetup(b *Box) *tableInfo {
	if b.tbl != nil {
		return b.tbl
	}
	in := &tableInfo{}
	b.tbl = in
	collapse := b.Style.BorderCollapse == "collapse"
	if !collapse {
		in.sx, in.sy = b.Style.BorderSpacing[0].V, b.Style.BorderSpacing[1].V
	}
	var head, body, foot []*Box
	var colBoxes []*Box
	for _, c := range b.Children {
		switch {
		case c.Kind == TableCaption:
			in.captions = append(in.captions, c)
		case c.Kind == TableGroup && c.Style.Display == "table-header-group":
			head = append(head, c)
		case c.Kind == TableGroup && c.Style.Display == "table-footer-group":
			foot = append(foot, c)
		case c.Kind == TableGroup:
			body = append(body, c)
		case c.Style.Display == "table-column":
			colBoxes = append(colBoxes, c)
		case c.Style.Display == "table-column-group":
			if len(c.Children) > 0 {
				colBoxes = append(colBoxes, c.Children...)
			} else {
				colBoxes = append(colBoxes, c)
			}
		}
	}
	in.groups = append(append(head, body...), foot...)
	taken := map[[2]int]*tcell{}
	for _, g := range in.groups {
		first := len(in.rows)
		for _, r := range g.Children {
			if r.Kind == TableRow {
				in.rows = append(in.rows, r)
			}
		}
		for i, r := range in.rows[first:] {
			ri, c := first+i, 0
			for _, cell := range r.Children {
				if cell.Kind != TableCell {
					continue
				}
				for taken[[2]int{ri, c}] != nil {
					c++
				}
				tc := &tcell{cell, ri, c, min(attrInt(cell, "rowspan", 1, 1000), len(in.rows)-ri), attrInt(cell, "colspan", 1, 1000)}
				for y := range tc.rs {
					for x := range tc.cs {
						taken[[2]int{ri + y, c + x}] = tc
					}
				}
				in.cells = append(in.cells, tc)
				c += tc.cs
				in.cols = max(in.cols, c)
			}
		}
	}
	if collapse {
		t.collapseBorders(b, in, taken)
	}
	n := in.cols
	in.lo, in.hi, in.fixed, in.pct = make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n)
	ci := 0
	for _, c := range colBoxes {
		for range attrInt(c, "span", 1, 1000) {
			if ci < n {
				if w := c.Style.Width; w.U == css.Pct_ {
					in.pct[ci] = w.V
				} else if w.Definite() {
					in.fixed[ci] = w.V
				}
			}
			ci++
		}
	}
	for _, c := range in.cells {
		lo, hi := t.intrinsic(c.b)
		if c.cs == 1 {
			in.lo[c.c], in.hi[c.c] = math.Max(in.lo[c.c], lo), math.Max(in.hi[c.c], hi)
			if w := c.b.Style.Width; w.U == css.Pct_ {
				in.pct[c.c] = math.Max(in.pct[c.c], w.V)
			} else if w.Definite() {
				v, _ := t.borderW(c.b, w, 0)
				in.fixed[c.c] = math.Max(in.fixed[c.c], v)
			}
		}
	}
	for i := range n {
		if in.fixed[i] > 0 {
			in.hi[i] = math.Max(in.lo[i], in.fixed[i])
		}
	}
	for _, c := range in.cells {
		if c.cs == 1 {
			continue
		}
		lo, hi := t.intrinsic(c.b)
		gap := in.sx * float64(c.cs-1)
		sl, sh := gap, gap
		for i := c.c; i < c.c+c.cs; i++ {
			sl += in.lo[i]
			sh += in.hi[i]
		}
		for i := c.c; i < c.c+c.cs; i++ {
			share := 1 / float64(c.cs)
			if sh > gap {
				share = in.hi[i] / (sh - gap)
			}
			if lo > sl {
				in.lo[i] += (lo - sl) * share
			}
			if hi > sh {
				in.hi[i] += (hi - sh) * share
			}
			in.hi[i] = math.Max(in.hi[i], in.lo[i])
		}
	}
	return in
}

// collapseBorders resolves shared borders. Each inner edge is drawn by the
// cell below or to the right of it.
func (t *Tree) collapseBorders(b *Box, in *tableInfo, taken map[[2]int]*tcell) {
	none := css.BorderSide{Style: "none"}
	wins := func(a, z css.BorderSide) css.BorderSide {
		if a.Style == "hidden" || z.Style == "hidden" {
			return none
		}
		if z.W() > a.W() {
			return z
		}
		return a
	}
	for _, c := range in.cells {
		s := c.b.Style.Border
		row := in.rows[c.r].Style.Border
		if c.r > 0 {
			if up := taken[[2]int{c.r - 1, c.c}]; up != nil {
				s[top] = wins(s[top], up.b.Style.Border[bottom])
			}
			s[top] = wins(wins(s[top], row[top]), in.rows[c.r-1].Style.Border[bottom])
		} else {
			s[top] = wins(wins(s[top], row[top]), b.Style.Border[top])
		}
		if c.c > 0 {
			if l := taken[[2]int{c.r, c.c - 1}]; l != nil {
				s[left] = wins(s[left], l.b.Style.Border[right])
			}
		} else {
			s[left] = wins(wins(s[left], row[left]), b.Style.Border[left])
		}
		if c.c+c.cs < in.cols && taken[[2]int{c.r, c.c + c.cs}] != nil {
			s[right] = none
		} else {
			s[right] = wins(wins(s[right], row[right]), b.Style.Border[right])
		}
		if c.r+c.rs < len(in.rows) {
			s[bottom] = none
		} else {
			s[bottom] = wins(wins(s[bottom], in.rows[c.r+c.rs-1].Style.Border[bottom]), b.Style.Border[bottom])
		}
		c.b.Sides = &s
	}
	if len(in.cells) > 0 {
		b.Sides = &[4]css.BorderSide{none, none, none, none}
		b.Border = [4]float64{}
	}
}

func (t *Tree) tableIntrinsic(b *Box) (lo, hi float64) {
	in := t.tableSetup(b)
	t.edges(b, 0)
	pctScale := 0.0
	left := 100.0
	rest := 0.0
	for i := range in.cols {
		lo += in.lo[i]
		hi += in.hi[i]
		if in.pct[i] > 0 {
			pctScale = math.Max(pctScale, in.hi[i]*100/in.pct[i])
			left -= in.pct[i]
		} else {
			rest += in.hi[i]
		}
	}
	if rest > 0 && left > 0 && left < 100 {
		pctScale = math.Max(pctScale, rest*100/left)
	}
	hi = math.Max(hi, math.Min(pctScale, 1e6))
	sp := b.hpb()
	if in.cols > 0 {
		sp += in.sx * float64(in.cols+1)
	}
	lo, hi = lo+sp, hi+sp
	for _, c := range in.captions {
		a, _ := t.outer(c)
		lo = math.Max(lo, a)
	}
	return lo, math.Max(lo, hi)
}

func (in *tableInfo) widths(avail float64, fixed bool) []float64 {
	n := in.cols
	w := make([]float64, n)
	if fixed {
		used, free := 0.0, 0
		seen := make([]bool, n)
		for i := range n {
			if in.pct[i] > 0 {
				w[i], seen[i] = in.pct[i]*avail/100, true
			} else if in.fixed[i] > 0 {
				w[i], seen[i] = in.fixed[i], true
			}
			used += w[i]
			if !seen[i] {
				free++
			}
		}
		for i := range n {
			if !seen[i] {
				w[i] = math.Max(0, avail-used) / float64(free)
			}
		}
		if free > 0 || used >= avail || used == 0 {
			return w
		}
		for i := range n {
			w[i] *= avail / used
		}
		return w
	}
	target := make([]float64, n)
	sumLo, sumT := 0.0, 0.0
	for i := range n {
		target[i] = in.hi[i]
		if in.pct[i] > 0 {
			target[i] = math.Max(in.lo[i], in.pct[i]*avail/100)
		}
		sumLo += in.lo[i]
		sumT += target[i]
	}
	if sumT > avail {
		k := 0.0
		if sumT > sumLo {
			k = math.Max(0, avail-sumLo) / (sumT - sumLo)
		}
		for i := range n {
			w[i] = in.lo[i] + (target[i]-in.lo[i])*k
		}
		return w
	}
	// Give extra space to automatic columns first.
	for _, pick := range []func(i int) bool{
		func(i int) bool { return in.pct[i] == 0 && in.fixed[i] == 0 },
		func(i int) bool { return in.pct[i] == 0 },
		func(i int) bool { return true },
	} {
		sum, cnt := 0.0, 0
		for i := range n {
			if pick(i) {
				sum += target[i]
				cnt++
			}
		}
		if cnt == 0 {
			continue
		}
		for i := range n {
			w[i] = target[i]
			if pick(i) {
				if sum > 0 {
					w[i] += (avail - sumT) * target[i] / sum
				} else {
					w[i] += (avail - sumT) / float64(cnt)
				}
			}
		}
		break
	}
	return w
}

func (t *Tree) table(b *Box, innerW, innerH float64) float64 {
	in := t.tableSetup(b)
	y := b.contentY()
	start := y
	caption := func(where string) {
		for _, c := range in.captions {
			if c.Style.CaptionSide == "bottom" != (where == "bottom") {
				continue
			}
			t.edges(c, innerW)
			y += c.Margin[top]
			t.layout(c, innerW, -1, innerW-c.Margin[left]-c.Margin[right], -1, nil, 0, 0)
			c.X, c.Y = b.contentX()+c.Margin[left], y
			y += c.H + c.Margin[bottom]
		}
	}
	caption("top")
	if in.cols > 0 {
		w := in.widths(math.Max(0, innerW-in.sx*float64(in.cols+1)), b.Style.TableLayout == "fixed" && !b.Style.Width.IsAuto())
		xs := make([]float64, in.cols+1)
		x := in.sx
		for i, v := range w {
			xs[i] = x
			x += v + in.sx
		}
		xs[in.cols] = x
		cellW := func(c *tcell) float64 { return xs[c.c+c.cs] - in.sx - xs[c.c] }
		n := len(in.rows)
		h, base := make([]float64, n), make([]float64, n)
		for i, r := range in.rows {
			t.edges(r, innerW)
			if v := r.Style.Height; v.Definite() && !v.HasPct() {
				h[i] = v.V
			}
		}
		nat := make([]size, len(in.cells))
		for i, c := range in.cells {
			nat[i] = t.measure(c.b, cellW(c), -1, cellW(c), -1)
			if c.b.Style.VAlign == "baseline" && !math.IsNaN(nat[i].first) && c.rs == 1 {
				base[c.r] = math.Max(base[c.r], nat[i].first)
			}
		}
		for i, c := range in.cells {
			need := nat[i].h
			if c.b.Style.VAlign == "baseline" && !math.IsNaN(nat[i].first) && c.rs == 1 {
				need += base[c.r] - nat[i].first
			}
			if c.rs == 1 {
				h[c.r] = math.Max(h[c.r], need)
			}
		}
		for i, c := range in.cells {
			if c.rs > 1 {
				sum := in.sy * float64(c.rs-1)
				for r := c.r; r < c.r+c.rs; r++ {
					sum += h[r]
				}
				if nat[i].h > sum {
					h[c.r+c.rs-1] += nat[i].h - sum
				}
			}
		}
		total := in.sy * float64(n+1)
		for _, v := range h {
			total += v
		}
		if want := innerH - (y - start); innerH >= 0 && total < want && n > 0 {
			for i := range h {
				h[i] += (want - total) / float64(n)
			}
			total = want
		}
		ys := make([]float64, n+1)
		ry := in.sy
		for i, v := range h {
			ys[i] = ry
			ry += v + in.sy
		}
		ys[n] = ry
		i := 0
		for _, g := range in.groups {
			t.edges(g, innerW)
			g.X, g.W = b.contentX()+in.sx, x-2*in.sx
			g.Y = y + ys[i]
			gy := ys[i]
			for _, r := range g.Children {
				if r.Kind != TableRow {
					continue
				}
				r.X, r.Y, r.W, r.H = 0, ys[i]-gy, g.W, h[i]
				i++
			}
			g.H = math.Max(0, ys[i]-in.sy-gy)
		}
		for k, c := range in.cells {
			ch := ys[c.r+c.rs] - in.sy - ys[c.r]
			d := 0.0
			switch c.b.Style.VAlign {
			case "middle":
				d = (ch - nat[k].h) / 2
			case "bottom":
				d = ch - nat[k].h
			case "baseline":
				if c.rs == 1 && !math.IsNaN(nat[k].first) {
					d = base[c.r] - nat[k].first
				}
			}
			t.layout(c.b, cellW(c), -1, cellW(c), ch, nil, 0, 0)
			if d != c.b.vshift {
				c.b.shift(d - c.b.vshift)
				c.b.vshift = d
			}
			c.b.X, c.b.Y = xs[c.c]-in.sx, 0
			if math.IsNaN(b.First) && !math.IsNaN(c.b.First) {
				b.First = y + ys[c.r] + c.b.First
				b.Last = b.First
			}
		}
		y += total
	}
	caption("bottom")
	return y - start
}
