package text

import (
	"math"
	"testing"
)

func lib(t testing.TB) *Library {
	l, err := New()
	if err != nil {
		t.Skip(err)
	}
	return l
}

func TestShape(t *testing.T) {
	l := lib(t)
	s := Spec{Family: "Arial, sans-serif", Size: 16, Weight: 400}
	r := l.Shape("Hello", s)
	if len(r.Glyphs) != 5 || r.Width < 25 || r.Width > 50 {
		t.Fatalf("%d glyphs, width %v", len(r.Glyphs), r.Width)
	}
	if got := r.Index(r.Caret(3)); got != 3 {
		t.Errorf("caret round trip: %d", got)
	}
	s.Letter = 2
	if w := l.Shape("Hello", s).Width; math.Abs(w-r.Width-10) > 0.01 {
		t.Errorf("letter spacing: %v vs %v", w, r.Width)
	}
	if m := l.Metrics(s); m.Ascent < 10 || m.Ascent > 20 || m.Descent < 2 || m.Descent > 8 {
		t.Errorf("metrics %+v", m)
	}
	g := r.Glyphs[0]
	if im := l.Raster(g.Font, g.ID, 32, 0); im.Mask == nil || im.Mask.Rect.Dy() < 18 || im.Top > -18 {
		t.Errorf("raster %+v", im)
	}
	for _, txt := range []string{"😀👍🏽", "日本語", "שלום", "\x00\u200d", "e\u0301"} {
		for _, g := range l.Shape(txt, s).Glyphs {
			l.Raster(g.Font, g.ID, 20, 1)
		}
	}
	bold := s
	bold.Weight = 700
	if l.Shape("Hello", bold).Width <= l.Shape("Hello", s).Width {
		t.Error("bold is not wider")
	}
}

func TestBreaks(t *testing.T) {
	l := lib(t)
	b := l.Breaks("hello big-world 日本")
	want := []int{6, 10, 16, 19}
	if len(b) != len(want) {
		t.Fatal(b)
	}
	for i := range b {
		if b[i] != want[i] {
			t.Fatal(b)
		}
	}
}
