package layout

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"gotogay/css"
	"gotogay/text"
)

type itemKind uint8

const (
	iText itemKind = iota
	iTab
	iOpen
	iClose
	iAtomic
	iNewline
	iFloat
	iAbs
	iBlock // block-level box inside an inline
)

// item is a unit of inline content. Text items hold a word and the space
// that follows it.
type item struct {
	kind       itemKind
	box        *Box
	run        *text.Run
	w, sw      float64 // width of the word and of trailing space
	start, end int     // byte range including the space
	wordEnd    int
	brk        bool // a line may end after this item
	collapsed  bool // trailing space disappears at a line end
}

func wraps(ws string) bool { return ws != "nowrap" && ws != "pre" }

func isCJK(r rune) bool {
	return r >= 0x2e80 && r < 0xa000 || r >= 0xac00 && r < 0xd7b0 || r >= 0xf900 && r < 0xfb00 || r >= 0xff00 && r < 0xffef || r >= 0x20000 && r < 0x40000
}

// inlineItems flattens the inline content of b.
func (t *Tree) inlineItems(b *Box) []item {
	if b.hasItems {
		return b.items
	}
	var out []item
	var walk func(b *Box)
	walk = func(b *Box) {
		for _, c := range b.Children {
			switch {
			case c.Kind == Text:
				t.textItems(c, &out)
			case c.outOfFlow():
				out = append(out, item{kind: iAbs, box: c})
			case c.floating():
				out = append(out, item{kind: iFloat, box: c})
			case c.Kind == Break:
				out = append(out, item{kind: iNewline, box: c, brk: true})
			case c.Kind == Inline:
				out = append(out, item{kind: iOpen, box: c})
				walk(c)
				i := len(out)
				out = append(out, item{kind: iClose, box: c})
				// A break before the close tag moves after it.
				if i > 0 && out[i-1].brk && out[i-1].kind != iNewline {
					out[i-1].brk = false
					out[i].brk = true
				}
			case c.atomic:
				if n := len(out); n > 0 && (out[n-1].kind == iText || out[n-1].kind == iClose || out[n-1].kind == iAtomic) && wraps(b.Style.WhiteSpace) {
					out[n-1].brk = true
				}
				out = append(out, item{kind: iAtomic, box: c, brk: wraps(b.Style.WhiteSpace)})
			default:
				if n := len(out); n > 0 {
					out[n-1].brk = true
				}
				out = append(out, item{kind: iBlock, box: c, brk: true})
			}
		}
	}
	walk(b)
	b.items, b.hasItems = out, true
	return out
}

func (t *Tree) textItems(b *Box, out *[]item) {
	s := b.Text
	f := t.font(b.Style)
	ws := b.Style.WhiteSpace
	wrap := wraps(ws)
	keep := ws == "pre" || ws == "pre-wrap" || ws == "break-spaces"
	all := wrap && b.Style.WordBreak == "break-all"
	// Text directly following text without a space cannot break in between,
	// except next to ideographs.
	if r, _ := utf8.DecodeRuneInString(s); wrap && isCJK(r) {
		if n := len(*out); n > 0 && (*out)[n-1].kind == iText {
			(*out)[n-1].brk = true
		}
	}
	for i := 0; i < len(s); {
		switch s[i] {
		case '\n':
			*out = append(*out, item{kind: iNewline, box: b, start: i, end: i + 1, wordEnd: i, brk: true})
			i++
			continue
		case '\t':
			*out = append(*out, item{kind: iTab, box: b, start: i, end: i + 1, wordEnd: i, brk: wrap})
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] != ' ' && s[j] != '\n' && s[j] != '\t' {
			j++
		}
		k := j
		for k < len(s) && s[k] == ' ' {
			k++
		}
		word := s[i:j]
		start := i
		cut := func(end int, last bool) {
			it := item{kind: iText, box: b, start: start, end: end, wordEnd: end, brk: wrap && !last}
			if last {
				it.end = k
				it.sw = float64(k-j) * f.space
				it.brk = wrap && k > j
				it.collapsed = !keep
			}
			if start < it.wordEnd {
				it.run = t.Env.Fonts.Shape(s[start:it.wordEnd], f.spec)
				it.w = it.run.Width
			}
			*out = append(*out, it)
			start = end
		}
		if wrap && len(word) > 1 {
			var br []int
			if all {
				br = t.Env.Fonts.Graphemes(word)
				br = br[1 : len(br)-1]
			} else if strings.ContainsFunc(word, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) || r > 0x7f }) {
				br = t.Env.Fonts.Breaks(word)
			}
			for _, o := range br {
				cut(i+o, false)
			}
		}
		cut(j, true)
		i = k
	}
}

// edge returns the inline-start or inline-end space of an inline box.
func edge(b *Box, side int) float64 { return b.Margin[side] + b.Border[side] + b.Padding[side] }

// inlineIntrinsic returns min- and max-content widths of inline content.
func (t *Tree) inlineIntrinsic(b *Box) (lo, hi float64) {
	line, chunk, trail := 0.0, 0.0, 0.0
	floats := 0.0
	end := func() {
		lo = math.Max(lo, chunk-trail)
		hi = math.Max(hi, line-trail+floats)
		line, chunk, trail, floats = 0, 0, 0, 0
	}
	indent := b.Style.TextIndent.Resolve(0)
	line, chunk = indent, indent
	for _, it := range t.inlineItems(b) {
		w := 0.0
		switch it.kind {
		case iText:
			w = it.w + it.sw
			if it.w > 0 || !it.collapsed {
				trail = 0
			}
			if it.collapsed {
				trail += it.sw
			}
		case iTab:
			w = t.font(it.box.Style).space * it.box.Style.TabSize
			trail = 0
		case iOpen, iClose:
			t.edges(it.box, 0)
			w = edge(it.box, map[itemKind]int{iOpen: left, iClose: right}[it.kind])
			if w != 0 {
				trail = 0
			}
		case iAtomic:
			a, z := t.outer(it.box)
			lo = math.Max(lo, a)
			w = z
			trail = 0
			line += w
			chunk += a
			if it.brk {
				lo = math.Max(lo, chunk)
				chunk = 0
			}
			continue
		case iFloat:
			a, z := t.outer(it.box)
			lo = math.Max(lo, a)
			floats += z
			continue
		case iBlock:
			end()
			a, z := t.outer(it.box)
			lo, hi = math.Max(lo, a), math.Max(hi, z)
			continue
		case iNewline:
			end()
			continue
		}
		line += w
		chunk += w
		if it.brk {
			lo = math.Max(lo, chunk-trail)
			chunk = 0
		}
	}
	end()
	return
}

type placed struct {
	item
	x     float64
	extra float64
}

// inline lays out inline content into lines and returns its height.
func (t *Tree) inline(b *Box, width float64, fc *bfc, ox, oy float64) float64 {
	items := t.inlineItems(b)
	b.Lines = nil
	b.First, b.Last = math.NaN(), math.NaN()
	cx, y := b.contentX(), b.contentY()
	startY := y
	strut := t.font(b.Style)
	var line []placed
	var stack []*Box // inline boxes open at the start of the current line
	x := 0.0
	lineL, lineR := 0.0, width
	first := true
	setLimits := func(h float64) {
		lineL, lineR = 0, width
		if len(fc.floats) > 0 {
			l, r := fc.span(oy+y, h, ox+cx, ox+cx+width)
			lineL, lineR = l-ox-cx, r-ox-cx
		}
		if first {
			lineL += b.Style.TextIndent.Resolve(width)
		}
	}
	setLimits(strut.lineHeight)
	clamp := b.Style.LineClamp
	stop := false
	flush := func(last, hard bool) {
		if h, ok := t.finish(b, line, &stack, lineL, lineR, y, strut, last, hard); ok {
			y += h
			first = false
			if clamp > 0 && len(b.Lines) >= clamp && !last {
				stop = true
				t.ellipsize(b, b.Lines[len(b.Lines)-1], cx+lineR, true)
			}
		}
		line = line[:0]
		x = 0
		setLimits(strut.lineHeight)
	}
	measure := func(it *item) float64 {
		switch it.kind {
		case iOpen:
			t.edges(it.box, width)
			return edge(it.box, left)
		case iClose:
			return edge(it.box, right)
		case iAtomic:
			t.layout(it.box, width, b.definiteH(), -1, -1, nil, 0, 0)
			return it.box.W + it.box.Margin[left] + it.box.Margin[right]
		}
		return it.w
	}
	for i := 0; i < len(items) && !stop; {
		// Gather an unbreakable chunk.
		switch it := &items[i]; it.kind {
		case iAbs:
			it.box.sx, it.box.sy = cx+lineL+x, y
			if !strings.HasPrefix(displayBefore(it.box), "inline") {
				it.box.sx = cx
				if len(line) > 0 {
					it.box.sy = y + strut.lineHeight
				}
			}
			i++
			continue
		case iFloat:
			fy := y
			t.layout(it.box, width, b.definiteH(), -1, -1, nil, 0, 0)
			fw := it.box.W + it.box.Margin[left] + it.box.Margin[right]
			if len(line) > 0 && x+fw > lineR-lineL {
				fy = y + strut.lineHeight
			}
			t.placeFloat(it.box, fc, ox+cx, ox+cx+width, oy+fy)
			it.box.X -= ox
			it.box.Y -= oy
			setLimits(strut.lineHeight)
			i++
			continue
		case iBlock:
			if len(line) > 0 {
				flush(false, true)
			}
			t.edges(it.box, width)
			y += it.box.Margin[top]
			t.layout(it.box, width, b.definiteH(), -1, -1, fc, ox+cx+it.box.Margin[left], oy+y)
			it.box.X, it.box.Y = cx+it.box.Margin[left], y
			y += it.box.H + it.box.Margin[bottom]
			setLimits(strut.lineHeight)
			i++
			continue
		}
		j, w, trail := i, 0.0, 0.0
		for j < len(items) {
			it := &items[j]
			if j > i && (it.kind == iBlock || it.kind == iFloat || it.kind == iAbs) {
				break
			}
			it.w = measure(it)
			w += trail + it.w
			trail = it.sw
			j++
			if it.brk {
				break
			}
		}
		if len(line) > 0 && x+w > lineR-lineL+0.01 && !onlyClose(items[i:j]) {
			if canWrapAt(line) {
				flush(false, false)
				if stop {
					break
				}
			}
		}
		// Next to floats an oversized chunk moves down.
		for len(line) == 0 && w > lineR-lineL+0.01 && len(fc.floats) > 0 {
			ny := fc.nextBottom(oy + y)
			if math.IsInf(ny, 1) {
				break
			}
			y = ny - oy
			setLimits(strut.lineHeight)
		}
		for ; i < j; i++ {
			it := items[i]
			if it.kind == iText && len(line) == 0 && it.collapsed && it.run == nil {
				continue // space at the start of a line
			}
			if it.kind == iText && it.run != nil && x+it.w > lineR-lineL+0.01 && breakable(it.box.Style) {
				// Split an overlong word at character boundaries.
				for x+it.w > lineR-lineL+0.01 {
					a, z, ok := t.split(it, lineR-lineL-x, len(line) == 0)
					if !ok {
						if len(line) == 0 {
							break
						}
						flush(false, false)
						continue
					}
					line = append(line, placed{item: a, x: x})
					flush(false, false)
					it = z
				}
			}
			if it.kind == iTab {
				sp := t.font(it.box.Style).space * it.box.Style.TabSize
				if sp > 0 {
					it.w = (math.Floor((x+0.01)/sp)+1)*sp - x
				}
			}
			line = append(line, placed{item: it, x: x})
			x += it.w + it.sw
			if it.kind == iNewline {
				flush(false, true)
			}
		}
	}
	if len(line) > 0 && !stop {
		flush(true, true)
	}
	if b.Style.TextOverflow == "ellipsis" && b.Style.Overflow[0] != "visible" {
		for _, l := range b.Lines {
			if l.X+l.W > cx+width+0.5 {
				t.ellipsize(b, l, cx+width, false)
			}
		}
	}
	return y - startY
}

func displayBefore(b *Box) string {
	if b.Node != nil && b.Pseudo == "" && b.Node.Tag != "" {
		switch b.Node.Tag {
		case "span", "a", "b", "i", "em", "strong", "img", "input", "button", "label", "small", "code":
			return "inline"
		}
	}
	if b.Pseudo != "" {
		return "inline"
	}
	return b.Style.Display
}

func breakable(s *css.Style) bool {
	return wraps(s.WhiteSpace) && (s.OverflowWrap == "break-word" || s.OverflowWrap == "anywhere" || s.WordBreak == "break-word" || s.WordBreak == "break-all")
}

func onlyClose(l []item) bool {
	for _, it := range l {
		if it.kind != iClose || it.w != 0 {
			return false
		}
	}
	return true
}

func canWrapAt(line []placed) bool {
	for i := len(line) - 1; i >= 0; i-- {
		if line[i].brk {
			return true
		}
		if line[i].kind != iOpen {
			return line[i].brk
		}
	}
	return false
}

// split divides a word so that the first part fits into avail.
func (t *Tree) split(it item, avail float64, force bool) (a, z item, ok bool) {
	s := it.run.Text
	g := t.Env.Fonts.Graphemes(s)
	n := 0
	for k := 1; k < len(g)-1; k++ {
		if it.run.Caret(g[k]) > avail {
			break
		}
		n = k
	}
	if n == 0 {
		if !force || len(g) < 3 {
			return it, it, false
		}
		n = 1
	}
	f := t.font(it.box.Style)
	a, z = it, it
	a.run = t.Env.Fonts.Shape(s[:g[n]], f.spec)
	a.w, a.sw, a.end, a.wordEnd, a.brk = a.run.Width, 0, it.start+g[n], it.start+g[n], true
	z.run = t.Env.Fonts.Shape(s[g[n]:], f.spec)
	z.w, z.start = z.run.Width, it.start+g[n]
	return a, z, true
}

// valign returns the baseline shift (down is positive) of an inline-level
// box relative to its parent's baseline.
func (t *Tree) valign(s *css.Style, parent *css.Style) float64 {
	pf := t.font(parent)
	switch s.VAlign {
	case "sub":
		return parent.FontSize * 0.2
	case "super":
		return -parent.FontSize * 0.34
	case "text-top":
		return t.font(s).asc - pf.m.Ascent
	case "text-bottom":
		return pf.m.Descent - t.font(s).desc
	case "middle":
		f := t.font(s)
		return -pf.m.XHeight/2 + (f.asc-f.desc)/2
	case "":
		return -s.VAlignLen.Resolve(t.font(s).lineHeight)
	}
	return 0
}

// finish positions the items of a line. ok is false if the line is empty and
// takes no space.
func (t *Tree) finish(b *Box, line []placed, stack *[]*Box, l, r, y float64, strut *fontInfo, last, hard bool) (float64, bool) {
	// Remove trailing collapsible space.
	content := false
	for i := range line {
		switch line[i].kind {
		case iText:
			content = content || line[i].run != nil || !line[i].collapsed
		case iAtomic, iNewline, iTab:
			content = true
		case iOpen, iClose:
			content = content || line[i].w != 0
		}
	}
	if !content {
		for _, p := range line { // keep the inline stack up to date
			switch p.kind {
			case iOpen:
				*stack = append(*stack, p.box)
				t.emptyFrag(b, p.box, b.contentX()+l, y)
			case iClose:
				*stack = (*stack)[:len(*stack)-1]
			}
		}
		return 0, false
	}
	width := 0.0
	for i := len(line) - 1; i >= 0; i-- {
		p := &line[i]
		if p.kind == iText {
			if p.collapsed || wraps(p.box.Style.WhiteSpace) && !last {
				p.sw = 0
				p.end = p.wordEnd
			}
			if p.run == nil && p.sw == 0 {
				continue
			}
		} else if (p.kind == iOpen || p.kind == iClose) && p.w == 0 || p.kind == iNewline {
			continue
		}
		break
	}
	for i := range line {
		width += line[i].w + line[i].sw
	}
	reorder(line)
	// Horizontal alignment.
	free := r - l - width
	align := b.Style.TextAlign
	ltr := b.Style.Direction != "rtl"
	switch align {
	case "start", "match-parent":
		align = map[bool]string{true: "left", false: "right"}[ltr]
	case "end":
		align = map[bool]string{true: "right", false: "left"}[ltr]
	case "justify":
		if spaces := countSpaces(line); !hard && !last && free > 0 && spaces > 0 {
			extra := free / float64(spaces)
			for i := range line {
				if line[i].kind == iText && line[i].sw > 0 {
					n := float64(line[i].end - line[i].wordEnd)
					line[i].sw += extra * n
					line[i].extra = extra
				}
			}
			width, free = r-l, 0
		} else if !ltr {
			align = "right"
		}
	}
	off := l
	if free > 0 {
		switch align {
		case "right", "-webkit-right":
			off += free
		case "center", "-webkit-center":
			off += free / 2
		}
	}
	x := b.contentX() + off

	// Vertical alignment: compute shifts and the line's extent.
	type open struct {
		box   *Box
		shift float64
		frag  int
	}
	ln := &Line{X: x, Y: y, W: width}
	asc, desc := strut.asc, strut.desc
	if len(line) == 1 && line[0].kind == iAtomic && b.Style.LineHeight.Normal && false {
		asc, desc = 0, 0
	}
	var opens []open
	shift := func() float64 {
		if len(opens) == 0 {
			return 0
		}
		return opens[len(opens)-1].shift
	}
	style := func() *css.Style {
		if len(opens) == 0 {
			return b.Style
		}
		return opens[len(opens)-1].box.Style
	}
	grow := func(sh, a, d float64) {
		asc, desc = math.Max(asc, a-sh), math.Max(desc, d+sh)
	}
	push := func(bx *Box, atX float64, first bool) {
		s := shift()
		if bx.Style.VAlign != "top" && bx.Style.VAlign != "bottom" {
			s += t.valign(bx.Style, style())
		}
		f := t.font(bx.Style)
		grow(s, f.asc, f.desc)
		m := 0.0
		if first {
			m = bx.Margin[left]
		}
		opens = append(opens, open{bx, s, len(ln.Frags)})
		ln.Frags = append(ln.Frags, Frag{Box: bx, X: atX + m, Base: s, First: first})
	}
	for _, o := range *stack {
		push(o, x, false)
	}
	tallest := 0.0 // of boxes aligned to the line's top or bottom
	for i := range line {
		p := &line[i]
		switch p.kind {
		case iOpen:
			push(p.box, x, true)
			*stack = append(*stack, p.box)
		case iClose:
			if n := len(opens); n > 0 {
				f := &ln.Frags[opens[n-1].frag]
				f.W, f.Last = x+p.w-p.box.Margin[right]-f.X, true
				opens = opens[:n-1]
				*stack = (*stack)[:len(*stack)-1]
			}
		case iText, iTab:
			f := t.font(p.box.Style)
			grow(shift(), f.asc, f.desc)
			ln.Frags = append(ln.Frags, Frag{Box: p.box, X: x, W: p.w + p.sw, Base: shift(), Run: p.run, Start: p.start, End: p.end, Extra: p.extra})
		case iNewline:
			ln.Frags = append(ln.Frags, Frag{Box: p.box, X: x, Base: shift(), Start: p.start, End: p.end})
		case iAtomic:
			c := p.box
			h := c.H + c.Margin[top] + c.Margin[bottom]
			base := c.H + c.Margin[bottom] + c.Margin[top] // distance from margin top to baseline
			if !math.IsNaN(c.Last) && !(c.Kind == Block && c.Scrolls() && !c.center) {
				base = c.Margin[top] + c.Last
			}
			s := shift()
			switch c.Style.VAlign {
			case "top", "bottom":
				tallest = math.Max(tallest, h)
			case "middle":
				s += -t.font(style()).m.XHeight/2 - h/2 + base
				grow(s, base, h-base)
			case "text-top":
				s += -t.font(style()).m.Ascent + base
				grow(s, base, h-base)
			case "text-bottom":
				s += t.font(style()).m.Descent - h + base
				grow(s, base, h-base)
			default:
				s += t.valign(c.Style, style())
				grow(s, base, h-base)
			}
			ln.Frags = append(ln.Frags, Frag{Box: c, X: x + c.Margin[left], W: c.W, H: c.H, Base: s - base + c.Margin[top]})
		}
		x += p.w + p.sw
	}
	for i := len(opens) - 1; i >= 0; i-- { // continue on the next line
		f := &ln.Frags[opens[i].frag]
		f.W = x - f.X
	}
	if h := asc + desc; tallest > h {
		desc += tallest - h
	}
	ln.H = asc + desc
	ln.Baseline = y + asc
	for i := range ln.Frags {
		f := &ln.Frags[i]
		switch {
		case f.Box.Kind == Text || f.Box.Kind == Break:
			m := t.font(f.Box.Style).m
			f.Base += ln.Baseline
			f.Y, f.H = f.Base-m.Ascent, m.Ascent+m.Descent
		case f.Box.Kind == Inline:
			m := t.font(f.Box.Style).m
			f.Base += ln.Baseline
			f.Y = f.Base - m.Ascent - f.Box.Padding[top] - f.Box.Border[top]
			f.H = m.Ascent + m.Descent + f.Box.Padding[top] + f.Box.Padding[bottom] + f.Box.Border[top] + f.Box.Border[bottom]
		default:
			c := f.Box
			switch c.Style.VAlign {
			case "top":
				f.Y = y + c.Margin[top]
			case "bottom":
				f.Y = y + ln.H - c.H - c.Margin[bottom]
			default:
				f.Y = ln.Baseline + f.Base
			}
			c.X, c.Y = f.X, f.Y
		}
	}
	// Relative positioning of inline boxes moves their content.
	for i := range ln.Frags {
		dx, dy := 0.0, 0.0
		for p := ln.Frags[i].Box; p != nil && p != b; p = p.Parent {
			if p.Kind == Inline && p.Style.Position == "relative" {
				t.relative(p, b.ContentW(), -1)
				dx += p.DX
				dy += p.DY
			}
		}
		if dx != 0 || dy != 0 {
			f := &ln.Frags[i]
			f.X, f.Y, f.Base = f.X+dx, f.Y+dy, f.Base+dy
			if f.Box.atomic {
				f.Box.X, f.Box.Y = f.X, f.Y
			}
		}
	}
	if math.IsNaN(b.First) {
		b.First = ln.Baseline
	}
	b.Last = ln.Baseline
	b.Lines = append(b.Lines, ln)
	return ln.H, true
}

// emptyFrag records the position of an inline box without content so that
// its rectangle can be queried.
func (t *Tree) emptyFrag(b, in *Box, x, y float64) {
	in.X, in.Y = x, y
}

func countSpaces(line []placed) int {
	n := 0
	for _, p := range line {
		if p.kind == iText && p.sw > 0 {
			n += p.end - p.wordEnd
		}
	}
	return n
}

// reorder reverses sequences of right-to-left words. This handles simple
// mixed text; the full bidirectional algorithm is not implemented.
func reorder(line []placed) {
	for i := 0; i < len(line); i++ {
		if line[i].run == nil || !line[i].run.RTL {
			continue
		}
		j := i
		for k := i; k < len(line) && line[k].kind == iText; k++ {
			if line[k].run != nil && !line[k].run.RTL && strings.ContainsFunc(line[k].run.Text, unicode.IsLetter) {
				break
			}
			if line[k].run != nil && line[k].run.RTL {
				j = k
			}
		}
		for a, z := i, j; a < z; a, z = a+1, z-1 {
			line[a], line[z] = line[z], line[a]
		}
		if i < j && line[i].sw == 0 { // the line's last word had no space
			line[i].sw, line[j].sw = line[j].sw, line[i].sw
			line[i].end, line[j].end = line[i].wordEnd+1, line[j].wordEnd
		}
		i = j
	}
}

// ellipsize shortens a line to end at the given x with an ellipsis.
func (t *Tree) ellipsize(b *Box, l *Line, limit float64, always bool) {
	f := t.font(b.Style)
	dots := t.Env.Fonts.Shape("…", f.spec)
	room := limit - dots.Width
	n := len(l.Frags)
	for n > 1 && l.Frags[n-1].X >= room {
		n--
	}
	l.Frags = l.Frags[:n]
	x := room
	box := b
	base := l.Baseline
	for i := range l.Frags {
		fr := &l.Frags[i]
		if fr.Box.Kind == Inline {
			fr.W = math.Min(fr.W, limit-fr.X)
		}
	}
	fr := &l.Frags[n-1]
	if fr.Run != nil {
		box, base = fr.Box, fr.Base
		if fr.X+fr.Run.Width > room {
			txt := fr.Run.Text
			g := t.Env.Fonts.Graphemes(txt)
			k := len(g) - 1
			for k > 0 && fr.Run.Caret(g[k]) > room-fr.X {
				k--
			}
			fr.Run = t.Env.Fonts.Shape(txt[:g[k]], t.font(fr.Box.Style).spec)
			fr.W = fr.Run.Width
			fr.End = fr.Start + g[k]
		}
		x = fr.X + fr.Run.Width
	} else if fr.Box.Kind != Inline {
		x = math.Min(room, fr.X+fr.W)
	}
	tb := box
	if box.Kind != Text {
		tb = &Box{Kind: Text, Style: b.Style, Parent: b, Owner: b}
	}
	l.Frags = append(l.Frags, Frag{Box: tb, X: x, W: dots.Width, Y: base - f.m.Ascent, H: f.m.Ascent + f.m.Descent, Base: base, Run: dots})
	l.W = x + dots.Width - l.X
}
