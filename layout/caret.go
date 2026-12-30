package layout

import (
	"math"
	"strings"
	"unicode/utf8"
)

// Editor returns the text box that shows the value of a text control.
func (b *Box) Editor() *Box {
	for _, c := range b.Children {
		if c.Kind == Text && c.Node != nil && c.Node == b.Node {
			return c
		}
	}
	return nil
}

func byteOffset(s string, runes int) int {
	for i := range s {
		if runes == 0 {
			return i
		}
		runes--
	}
	return len(s)
}

// fragX returns the x position of a byte offset within a text fragment.
func fragX(f *Frag, off int) float64 {
	off -= f.Start
	if f.Run == nil {
		if n := f.End - f.Start; n > 0 {
			return f.X + f.W*float64(off)/float64(n)
		}
		return f.X
	}
	word := len(f.Run.Text)
	if off <= word {
		return f.X + f.Run.Caret(off)
	}
	if n := f.End - f.Start - word; n > 0 {
		return f.X + f.Run.Width + (f.W-f.Run.Width)*float64(off-word)/float64(n)
	}
	return f.X + f.W
}

// Caret returns the caret rectangle for a rune offset in a text control, in
// the coordinates of the control's border box.
func (b *Box) Caret(pos int) (x, y, h float64) {
	e := b.Editor()
	if e == nil || len(b.Lines) == 0 {
		return b.contentX(), b.contentY(), b.ContentH()
	}
	off := 0
	if e.Pseudo == "value" {
		off = byteOffset(e.Text, pos)
	}
	var last *Frag
	for _, l := range b.Lines {
		for i := range l.Frags {
			f := &l.Frags[i]
			if f.Box != e {
				continue
			}
			nl := f.Run == nil && f.End > f.Start && e.Text[f.Start] == '\n'
			if off >= f.Start && (off < f.End || off == f.End && !nl) {
				if off == f.End && i+1 == len(l.Frags) && l != b.Lines[len(b.Lines)-1] && !nl {
					last = f // prefer the start of the next line
					continue
				}
				return fragX(f, off), f.Y, f.H
			}
			if off >= f.End {
				last = f
			}
		}
	}
	if last == nil {
		f := &b.Lines[0].Frags[0]
		return f.X, f.Y, f.H
	}
	return fragX(last, last.End), last.Y, last.H
}

// OffsetAt returns the rune offset closest to a point in the coordinates of
// the control's border box (including its scroll offset).
func (b *Box) OffsetAt(x, y float64) int {
	e := b.Editor()
	if e == nil || e.Pseudo != "value" || len(b.Lines) == 0 {
		return 0
	}
	line := b.Lines[len(b.Lines)-1]
	for _, l := range b.Lines {
		if y < l.Y+l.H {
			line = l
			break
		}
	}
	best, dist := 0, math.Inf(1)
	for i := range line.Frags {
		f := &line.Frags[i]
		if f.Box != e {
			continue
		}
		for o := f.Start; o <= f.End; o++ {
			if o < len(e.Text) && !utf8.RuneStart(e.Text[o]) || o == f.End && f.Run == nil && f.End > f.Start && e.Text[f.Start] == '\n' {
				continue
			}
			if d := math.Abs(fragX(f, o) - x); d < dist {
				best, dist = o, d
			}
		}
	}
	return utf8.RuneCountInString(strings.TrimSuffix(e.Text[:best], "\u200b"))
}

// Selection returns the rectangles covering a range of rune offsets.
func (b *Box) Selection(from, to int) [][4]float64 {
	e := b.Editor()
	if e == nil || e.Pseudo != "value" || from == to {
		return nil
	}
	a, z := byteOffset(e.Text, min(from, to)), byteOffset(e.Text, max(from, to))
	var out [][4]float64
	for _, l := range b.Lines {
		for i := range l.Frags {
			f := &l.Frags[i]
			if f.Box != e || f.End <= a || f.Start >= z {
				continue
			}
			x0, x1 := fragX(f, max(a, f.Start)), fragX(f, min(z, f.End))
			if f.Run == nil && x1 == x0 {
				x1 += 4 // show selected line breaks
			}
			out = append(out, [4]float64{x0, l.Y, x1 - x0, l.H})
		}
	}
	return out
}

// Origin returns the position of b's border box relative to the root's
// containing block, ignoring transforms. Scroll offsets of inner scrollers
// are applied.
func (t *Tree) Origin(b *Box) (x, y float64) {
	for ; b != nil; b = b.Owner {
		x += b.X + b.DX
		y += b.Y + b.DY
		if b == t.Root {
			return
		}
		if o := b.Owner; o != nil && o.Scrolls() && o.Node != nil && o != t.Root {
			x -= o.Node.ScrollX
			y -= o.Node.ScrollY
		}
	}
	return
}
