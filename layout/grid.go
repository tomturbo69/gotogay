package layout

import (
	"math"
	"sort"
	"strings"

	"gotogay/css"
)

type gridItem struct {
	b              *Box
	r, c           int // zero-based track indices
	rs, cs         int // spans
	rAuto, cAuto   bool
	lo, hi, height float64
}

type track struct {
	def      css.Track
	base     float64
	limit    float64
	repeated bool // from an auto-fit repeat
	empty    bool
}

func fixedTrack(l css.Length, avail float64) (float64, bool) {
	if !l.Definite() || l.HasPct() && avail < 0 {
		return 0, false
	}
	return math.Max(0, l.Resolve(avail)), true
}

// expand turns a template into tracks and line names.
func expand(g css.GridTemplate, avail, gap float64) ([]track, map[string][]int) {
	var out []track
	names := map[string][]int{}
	name := func(l []string) {
		for _, n := range l {
			if k := names[n]; len(k) == 0 || k[len(k)-1] != len(out) {
				names[n] = append(names[n], len(out))
			}
		}
	}
	at := func(i int, l [][]string) []string {
		if i < len(l) {
			return l[i]
		}
		return nil
	}
	repeat := func() {
		size, used := 0.0, 0.0
		px := func(t css.Track) float64 {
			if v, ok := fixedTrack(t.Max, avail); ok {
				if m, ok := fixedTrack(t.Min, avail); ok {
					v = math.Max(v, m)
				}
				return v
			}
			v, _ := fixedTrack(t.Min, avail)
			return v
		}
		for _, t := range g.Auto {
			size += px(t) + gap
		}
		for _, t := range g.Tracks {
			used += px(t) + gap
		}
		n := 1
		if avail >= 0 && size > 0 {
			n = min(1000, max(1, int(math.Floor((avail+gap-used+0.01)/size))))
		}
		for range n {
			for i, t := range g.Auto {
				name(at(i, g.AutoNames))
				out = append(out, track{def: t, repeated: g.AutoFit})
			}
			name(at(len(g.Auto), g.AutoNames))
		}
	}
	for i, t := range g.Tracks {
		if len(g.Auto) > 0 && i == g.AutoAt {
			repeat()
		}
		name(at(i, g.Names))
		out = append(out, track{def: t})
	}
	if len(g.Auto) > 0 && g.AutoAt >= len(g.Tracks) {
		repeat()
	}
	name(at(len(g.Tracks), g.Names))
	return out, names
}

// resolveLines converts a pair of grid lines to a start track and span.
func resolveLines(l [2]css.GridLine, names map[string][]int, n int) (start, span int, auto bool) {
	find := func(g css.GridLine, end bool) (int, bool) {
		switch {
		case g.Auto || g.Span:
			return 0, false
		case g.Name != "":
			list := names[g.Name]
			if len(list) == 0 {
				if end {
					list = names[g.Name+"-end"]
				} else {
					list = names[g.Name+"-start"]
				}
			}
			k := g.N
			if k == 0 {
				k = 1
			}
			if k < 0 {
				k += len(list) + 1
			}
			if k >= 1 && k <= len(list) {
				return list[k-1], true
			}
			return n + max(0, k-len(list)-1), true
		case g.N > 0:
			return g.N - 1, true
		case g.N < 0:
			return n + 1 + g.N, true
		}
		return 0, false
	}
	a, okA := find(l[0], false)
	z, okZ := find(l[1], true)
	sp := 1
	for _, g := range l {
		if g.Span {
			sp = max(1, g.N)
		}
	}
	sp = min(sp, 1000)
	a, z = max(-1000, min(a, 10000)), max(-1000, min(z, 10000))
	switch {
	case okA && okZ:
		if a > z {
			a, z = z, a
		}
		return a, max(1, z-a), false
	case okA:
		return a, sp, false
	case okZ:
		return z - sp, sp, false
	}
	return 0, sp, true
}

// place assigns grid cells to all items and returns the track counts and
// the number of implicit tracks added before the first line.
func (t *Tree) place(b *Box, cn, rn map[string][]int, nc, nr int) (items []*gridItem, cols, rows, preC, preR int) {
	for _, c := range b.flowItems() {
		it := &gridItem{b: c}
		it.r, it.rs, it.rAuto = resolveLines(c.Style.GridRow, rn, nr)
		it.c, it.cs, it.cAuto = resolveLines(c.Style.GridCol, cn, nc)
		if !it.rAuto {
			preR = max(preR, -it.r)
		}
		if !it.cAuto {
			preC = max(preC, -it.c)
		}
		items = append(items, it)
	}
	cols, rows = nc+preC, nr+preR
	for _, it := range items {
		it.r += preR
		it.c += preC
		if !it.rAuto {
			rows = max(rows, it.r+it.rs)
		}
		if !it.cAuto {
			cols = max(cols, it.c+it.cs)
		} else {
			cols = max(cols, it.cs)
		}
	}
	cols, rows = max(cols, 1), max(rows, 0)
	flow := b.Style.GridFlow
	column := strings.Contains(flow, "column")
	dense := strings.Contains(flow, "dense")
	if column {
		for _, it := range items {
			if it.rAuto {
				rows = max(rows, it.rs)
			}
		}
		rows = max(rows, 1)
	}
	used := map[[2]int]bool{}
	free := func(it *gridItem, r, c int) bool {
		for i := r; i < r+it.rs; i++ {
			for j := c; j < c+it.cs; j++ {
				if used[[2]int{i, j}] {
					return false
				}
			}
		}
		return true
	}
	put := func(it *gridItem, r, c int) {
		it.r, it.c = r, c
		for i := r; i < r+it.rs; i++ {
			for j := c; j < c+it.cs; j++ {
				used[[2]int{i, j}] = true
			}
		}
		rows, cols = max(rows, r+it.rs), max(cols, c+it.cs)
	}
	for _, it := range items {
		if !it.rAuto && !it.cAuto {
			put(it, it.r, it.c)
		}
	}
	for _, it := range items { // locked to the major axis
		if column && it.rAuto && !it.cAuto {
			r := 0
			for !free(it, r, it.c) {
				r++
			}
			put(it, r, it.c)
		} else if !column && it.cAuto && !it.rAuto {
			c := 0
			for !free(it, it.r, c) {
				c++
			}
			put(it, it.r, c)
		}
	}
	major, minor := 0, 0
	for _, it := range items {
		if !column && !it.cAuto && it.rAuto { // fixed column, row flows
			if dense {
				major = 0
			} else if it.c < minor {
				major++
			}
			for !free(it, major, it.c) {
				major++
			}
			minor = it.c
			put(it, major, it.c)
			continue
		}
		if column && !it.rAuto && it.cAuto {
			if dense {
				major = 0
			} else if it.r < minor {
				major++
			}
			for !free(it, it.r, major) {
				major++
			}
			minor = it.r
			put(it, it.r, major)
			continue
		}
		if !it.rAuto || !it.cAuto {
			continue
		}
		if dense {
			major, minor = 0, 0
		}
		for {
			if column {
				if minor+it.rs > rows {
					major, minor = major+1, 0
					continue
				}
				if free(it, minor, major) {
					put(it, minor, major)
					minor += it.rs
					break
				}
			} else {
				if minor+it.cs > cols {
					major, minor = major+1, 0
					continue
				}
				if free(it, major, minor) {
					put(it, major, minor)
					minor += it.cs
					break
				}
			}
			minor++
		}
	}
	return
}

type contribution struct {
	at, span int
	lo, hi   float64
}

func isIntrinsic(l css.Length, avail float64) bool {
	_, ok := fixedTrack(l, avail)
	return !ok && l.U != css.Fr
}

// sizeTracks runs the track sizing algorithm. avail is -1 when indefinite.
func sizeTracks(tr []track, items []contribution, avail, gap float64, stretch bool) {
	gaps := 0.0
	n := 0
	for i := range tr {
		t := &tr[i]
		if t.empty {
			continue
		}
		n++
		t.base, _ = fixedTrack(t.def.Min, avail)
		if v, ok := fixedTrack(t.def.Max, avail); ok {
			t.limit = math.Max(v, t.base)
		} else {
			t.limit = math.Inf(1)
		}
	}
	if n > 1 {
		gaps = gap * float64(n-1)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].span < items[j].span })
	grown := make([]float64, len(tr)) // intrinsic limits
	for _, it := range items {
		set := tr[it.at : it.at+it.span]
		if it.span == 1 {
			t := &set[0]
			if isIntrinsic(t.def.Min, avail) {
				v := it.lo
				if t.def.Min.U == css.MaxContent {
					v = it.hi
				}
				if m, ok := fixedTrack(t.def.Max, avail); ok && t.def.Min.U == css.Auto {
					v = math.Min(v, m)
				}
				t.base = math.Max(t.base, v)
			}
			if isIntrinsic(t.def.Max, avail) {
				v := it.hi
				if t.def.Max.U == css.MinContent {
					v = it.lo
				}
				if t.def.Max.U == css.FitContent {
					if m, ok := fixedTrack(t.def.Fit, avail); ok {
						v = math.Min(v, math.Max(m, it.lo))
					}
				}
				grown[it.at] = math.Max(grown[it.at], v)
			} else if t.def.Max.U == css.Fr {
				grown[it.at] = math.Max(grown[it.at], it.hi)
			}
			continue
		}
		flexible := false
		have, haveHi := gap*float64(it.span-1), gap*float64(it.span-1)
		var open []int
		for i := range set {
			flexible = flexible || set[i].def.Max.U == css.Fr
			have += set[i].base
			if math.IsInf(set[i].limit, 1) {
				haveHi += math.Max(grown[it.at+i], set[i].base)
			} else {
				haveHi += set[i].limit
			}
			if isIntrinsic(set[i].def.Min, avail) {
				open = append(open, i)
			}
		}
		if flexible {
			continue
		}
		if len(open) > 0 && it.lo > have {
			for _, i := range open {
				set[i].base += (it.lo - have) / float64(len(open))
			}
		}
		var openHi []int
		for i := range set {
			if isIntrinsic(set[i].def.Max, avail) {
				openHi = append(openHi, i)
			}
		}
		if len(openHi) > 0 && it.hi > haveHi {
			for _, i := range openHi {
				grown[it.at+i] = math.Max(grown[it.at+i], set[i].base) + (it.hi-haveHi)/float64(len(openHi))
			}
		}
	}
	sum := gaps
	for i := range tr {
		t := &tr[i]
		if t.empty {
			t.base, t.limit = 0, 0
			continue
		}
		if math.IsInf(t.limit, 1) && t.def.Max.U != css.Fr {
			t.limit = math.Max(grown[i], t.base)
		}
		t.limit = math.Max(t.limit, t.base)
		sum += t.base
	}
	// Maximise.
	if avail < 0 {
		for i := range tr {
			if tr[i].def.Max.U != css.Fr {
				sum += tr[i].limit - tr[i].base
				tr[i].base = tr[i].limit
			}
		}
	} else {
		for free := avail - sum; free > 0.01; {
			open := 0
			for i := range tr {
				if tr[i].def.Max.U != css.Fr && tr[i].limit > tr[i].base+0.001 {
					open++
				}
			}
			if open == 0 {
				break
			}
			each := free / float64(open)
			for i := range tr {
				if tr[i].def.Max.U != css.Fr && tr[i].limit > tr[i].base+0.001 {
					d := math.Min(each, tr[i].limit-tr[i].base)
					tr[i].base += d
					free -= d
					sum += d
				}
			}
		}
	}
	// Flexible tracks.
	factor := 0.0
	for i := range tr {
		if tr[i].def.Max.U == css.Fr && !tr[i].empty {
			factor += tr[i].def.Max.V
		}
	}
	if factor > 0 {
		fr := 0.0
		if avail < 0 {
			for i := range tr {
				if f := tr[i].def.Max; f.U == css.Fr && !tr[i].empty {
					fr = math.Max(fr, math.Max(tr[i].base, grown[i])/math.Max(1, f.V))
				}
			}
		} else {
			rigid := make([]bool, len(tr))
			for again := true; again; {
				again = false
				space, f := avail-gaps, 0.0
				for i := range tr {
					if tr[i].def.Max.U == css.Fr && !rigid[i] && !tr[i].empty {
						f += tr[i].def.Max.V
					} else {
						space -= tr[i].base
					}
				}
				if f == 0 {
					fr = 0
					break
				}
				fr = math.Max(0, space/math.Max(1, f))
				for i := range tr {
					if tr[i].def.Max.U == css.Fr && !rigid[i] && tr[i].base > fr*tr[i].def.Max.V+0.001 {
						rigid[i], again = true, true
					}
				}
			}
		}
		for i := range tr {
			if tr[i].def.Max.U == css.Fr && !tr[i].empty {
				tr[i].base = math.Max(tr[i].base, fr*tr[i].def.Max.V)
			}
		}
		return
	}
	if stretch && avail >= 0 && sum < avail {
		autos := 0
		for i := range tr {
			if tr[i].def.Max.U == css.Auto && !tr[i].empty {
				autos++
			}
		}
		for i := range tr {
			if tr[i].def.Max.U == css.Auto && !tr[i].empty {
				tr[i].base += (avail - sum) / float64(autos)
			}
		}
	}
}

// addImplicit extends tracks to n, with pre of them before the explicit grid.
func addImplicit(tr []track, auto []css.Track, n, pre int) []track {
	if len(auto) == 0 {
		auto = []css.Track{{Min: css.Length{U: css.Auto}, Max: css.Length{U: css.Auto}}}
	}
	var out []track
	for i := range pre {
		out = append(out, track{def: auto[(len(auto)-pre%len(auto)+i)%len(auto)]})
	}
	out = append(out, tr...)
	for i := 0; len(out) < n; i++ {
		out = append(out, track{def: auto[i%len(auto)]})
	}
	return out
}

type gridSetup struct {
	items      []*gridItem
	cols, rows []track
}

func (t *Tree) gridSetup(b *Box, availW, availH, colGap, rowGap float64) gridSetup {
	s := b.Style
	cols, cn := expand(s.GridCols, availW, colGap)
	rows, rn := expand(s.GridRows, availH, rowGap)
	for r, line := range s.GridAreas {
		for c, name := range line {
			if name == "." || r > 0 && c < len(s.GridAreas[r-1]) && s.GridAreas[r-1][c] == name || c > 0 && line[c-1] == name {
				continue
			}
			r2, c2 := r, c
			for r2 < len(s.GridAreas) && c < len(s.GridAreas[r2]) && s.GridAreas[r2][c] == name {
				r2++
			}
			for c2 < len(line) && line[c2] == name {
				c2++
			}
			rn[name+"-start"], rn[name+"-end"] = append([]int{r}, rn[name+"-start"]...), append([]int{r2}, rn[name+"-end"]...)
			cn[name+"-start"], cn[name+"-end"] = append([]int{c}, cn[name+"-start"]...), append([]int{c2}, cn[name+"-end"]...)
		}
	}
	if n := len(s.GridAreas); n > 0 {
		w := 0
		for _, l := range s.GridAreas {
			w = max(w, len(l))
		}
		cols, rows = addImplicit(cols, s.GridAutoCols, w, 0), addImplicit(rows, s.GridAutoRows, n, 0)
	}
	items, nc, nr, preC, preR := t.place(b, cn, rn, len(cols), len(rows))
	g := gridSetup{items, addImplicit(cols, s.GridAutoCols, nc, preC), addImplicit(rows, s.GridAutoRows, nr, preR)}
	fit := func(tr []track, at func(*gridItem) (int, int)) {
		used := make([]bool, len(tr))
		for _, it := range items {
			a, n := at(it)
			for i := a; i < a+n && i < len(used); i++ {
				used[i] = true
			}
		}
		for i := range tr {
			tr[i].empty = tr[i].repeated && !used[i]
		}
	}
	fit(g.cols, func(it *gridItem) (int, int) { return it.c, it.cs })
	fit(g.rows, func(it *gridItem) (int, int) { return it.r, it.rs })
	return g
}

func (g *gridSetup) colContributions(t *Tree) []contribution {
	var out []contribution
	for _, it := range g.items {
		lo, hi := t.outer(it.b)
		if it.b.Scrolls() && it.b.Style.MinW.IsAuto() && it.b.Style.Width.IsAuto() {
			lo = it.b.Margin[left] + it.b.Margin[right]
		}
		out = append(out, contribution{it.c, it.cs, lo, hi})
	}
	return out
}

func sumTracks(tr []track, gap float64) float64 {
	s, n := 0.0, 0
	for _, t := range tr {
		if !t.empty {
			s += t.base
			n++
		}
	}
	return s + gap*math.Max(0, float64(n-1))
}

func (t *Tree) gridIntrinsic(b *Box) (lo, hi float64) {
	gap := b.Style.ColGap.Resolve(0)
	g := t.gridSetup(b, -1, -1, gap, 0)
	con := g.colContributions(t)
	sizeTracks(g.cols, con, -1, gap, false)
	hi = sumTracks(g.cols, gap)
	for i := range con {
		con[i].hi = con[i].lo
	}
	sizeTracks(g.cols, con, -1, gap, false)
	return sumTracks(g.cols, gap), hi
}

// offsets returns the start of each track.
func offsets(tr []track, gap, start, between float64) []float64 {
	out := make([]float64, len(tr))
	x := start
	for i, t := range tr {
		out[i] = x
		if !t.empty {
			x += t.base + gap + between
		}
	}
	return out
}

func (t *Tree) grid(b *Box, innerW, innerH, minH float64) float64 {
	s := b.Style
	colGap, rowGap := s.ColGap.Resolve(innerW), s.RowGap.Resolve(math.Max(0, innerH))
	for _, c := range b.Children {
		if c.outOfFlow() {
			c.sx, c.sy = b.contentX(), b.contentY()
		}
	}
	g := t.gridSetup(b, innerW, innerH, colGap, rowGap)
	stretchy := func(v string) bool { return v == "normal" || v == "stretch" }
	sizeTracks(g.cols, g.colContributions(t), innerW, colGap, stretchy(s.JustifyContent))
	count := func(tr []track) (n int) {
		for _, t := range tr {
			if !t.empty {
				n++
			}
		}
		return
	}
	start, between := distribute(s.JustifyContent, innerW-sumTracks(g.cols, colGap), count(g.cols), false)
	xs := offsets(g.cols, colGap, start, between)

	area := func(tr []track, off []float64, a, n int) float64 {
		return off[a+n-1] + tr[a+n-1].base - off[a]
	}
	justify := func(it *gridItem) string {
		v := it.b.Style.JustifySelf
		if v == "auto" || v == "" {
			v = s.JustifyItems
		}
		return alignOf(v, "stretch")
	}
	itemW := func(it *gridItem) float64 {
		c := it.b
		w := area(g.cols, xs, it.c, it.cs)
		t.edges(c, w)
		if c.Kind == Replaced || !c.Style.Width.IsAuto() {
			return -1
		}
		lo, hi := t.minMaxW(c, w)
		room := w - c.Margin[left] - c.Margin[right]
		if justify(it) == "stretch" && !c.Style.Margin[left].IsAuto() && !c.Style.Margin[right].IsAuto() && c.Style.AspectRatio == 0 {
			return clampSize(room, lo, hi)
		}
		a, z := t.intrinsicAuto(c)
		if c.Style.AspectRatio > 0 {
			return clampSize(room, lo, hi)
		}
		return clampSize(math.Min(z, math.Max(a, room)), lo, hi)
	}
	var con []contribution
	for _, it := range g.items {
		w := area(g.cols, xs, it.c, it.cs)
		h := t.measure(it.b, w, -1, itemW(it), -1).h
		t.edges(it.b, w)
		h += it.b.Margin[top] + it.b.Margin[bottom]
		con = append(con, contribution{it.r, it.rs, h, h})
	}
	avail := innerH
	sizeTracks(g.rows, con, avail, rowGap, stretchy(s.AlignContent))
	if avail < 0 && sumTracks(g.rows, rowGap) < minH {
		avail = minH
		sizeTracks(g.rows, con, avail, rowGap, stretchy(s.AlignContent))
	}
	total := sumTracks(g.rows, rowGap)
	start, between = 0, 0
	if avail >= 0 {
		start, between = distribute(s.AlignContent, avail-total, count(g.rows), false)
	}
	ys := offsets(g.rows, rowGap, start, between)

	for _, it := range g.items {
		c := it.b
		w, h := area(g.cols, xs, it.c, it.cs), area(g.rows, ys, it.r, it.rs)
		fw := itemW(it)
		align := alignOf(c.Style.AlignSelf, s.AlignItems)
		fh := -1.0
		if align == "stretch" && c.Style.Height.IsAuto() && !c.Style.Margin[top].IsAuto() && !c.Style.Margin[bottom].IsAuto() &&
			!(c.Kind == Replaced && t.ratio(c) > 0) && c.Style.AspectRatio == 0 {
			lo, hi := t.minMaxH(c, h)
			fh = clampSize(math.Max(0, h-c.Margin[top]-c.Margin[bottom]), lo, hi)
		}
		t.layout(c, w, h, fw, fh, nil, 0, 0)
		offset := func(room float64, how string, a, z int) float64 {
			am, zm := c.Style.Margin[a].IsAuto(), c.Style.Margin[z].IsAuto()
			switch {
			case am && zm:
				return math.Max(0, room/2)
			case am:
				return math.Max(0, room)
			case zm:
				return 0
			case how == "center":
				return room / 2
			case how == "flex-end":
				return room
			}
			return 0
		}
		c.X = b.contentX() + xs[it.c] + c.Margin[left] + offset(w-c.W-c.Margin[left]-c.Margin[right], justify(it), left, right)
		c.Y = b.contentY() + ys[it.r] + c.Margin[top] + offset(h-c.H-c.Margin[top]-c.Margin[bottom], align, top, bottom)
		if math.IsNaN(b.First) && !math.IsNaN(c.First) {
			b.First = c.Y + c.First
			b.Last = b.First
		}
	}
	return total
}
