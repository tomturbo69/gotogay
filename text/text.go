// Package text finds fonts, shapes text and rasterises glyphs.
package text

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/fontscan"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/segmenter"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

// Spec selects a font and spacing. It is comparable.
type Spec struct {
	Family       string // comma-separated, most preferred first
	Size         float64
	Weight       int
	Italic       bool
	SmallCaps    bool
	Letter, Word float64
}

// Font is one concrete face, with any style the face lacks synthesised.
type Font struct {
	ID         int
	face       *font.Face
	upem       float64
	bold, skew bool
}

// Glyph is a positioned glyph. X and Y are relative to the run's baseline
// origin with y pointing down.
type Glyph struct {
	Font    *Font
	ID      uint32
	X, Y    float64
	Adv     float64
	Size    float64
	Cluster int // byte offset into the run's text
}

// Run is shaped text on one line.
type Run struct {
	Text   string
	Glyphs []Glyph
	Width  float64
	RTL    bool
}

// Metrics are the vertical metrics of a font at some size, all positive.
type Metrics struct {
	Ascent, Descent, Gap, XHeight float64
	UnderlinePos, UnderlineSize   float64 // below the baseline
}

// Library resolves and caches fonts. It is safe for concurrent use.
type Library struct {
	mu     sync.Mutex
	fm     *fontscan.FontMap
	shaper shaping.HarfbuzzShaper
	seg    segmenter.Segmenter
	ids    map[*font.Face]*Font
	sets   map[setKey]*fontSet
	runs   map[runKey]*Run
	breaks map[string][]int
	web    map[string][]webFace
	glyphs map[glyphKey]*Glyphic
	nextID int
}

type setKey struct {
	family string
	weight int
	italic bool
}

type runKey struct {
	spec Spec
	text string
}

type fontSet struct {
	lib   *Library
	key   setKey
	query fontscan.Query
	faces map[rune]*Font
	first *Font
}

type webFace struct {
	face   *font.Face
	data   *font.Font
	lo, hi int // supported weights
	italic bool
	ranges [][2]rune
}

// New loads the system font index, which is cached on disk between runs.
func New() (*Library, error) {
	l := &Library{ids: map[*font.Face]*Font{}, web: map[string][]webFace{}}
	l.reset()
	l.fm = fontscan.NewFontMap(log.New(io.Discard, "", 0))
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "gotogay")
	_ = os.MkdirAll(dir, 0o755)
	if err := l.fm.UseSystemFonts(dir); err != nil {
		return nil, fmt.Errorf("text: no usable system fonts: %w", err)
	}
	l.fm.SetQuery(fontscan.Query{Families: []string{"sans-serif"}})
	if l.fm.ResolveFace('a') == nil {
		return nil, errors.New("text: no usable system fonts")
	}
	return l, nil
}

func (l *Library) reset() {
	l.sets = map[setKey]*fontSet{}
	l.runs = map[runKey]*Run{}
	l.breaks = map[string][]int{}
	l.glyphs = map[glyphKey]*Glyphic{}
}

// ClearWeb forgets the fonts added with AddFont.
func (l *Library) ClearWeb() {
	if len(l.web) > 0 {
		l.web = map[string][]webFace{}
		l.reset()
	}
}

// AddFont registers a downloaded font (TrueType, OpenType or WOFF 1).
func (l *Library) AddFont(family string, data []byte, minWeight, maxWeight int, italic bool, ranges [][2]rune) (err error) {
	defer func() {
		if r := recover(); r != nil { // malformed tables
			err = fmt.Errorf("text: bad font: %v", r)
		}
	}()
	if bytes.HasPrefix(data, []byte("wOF2")) {
		return errors.New("text: WOFF2 fonts are not supported")
	}
	faces, err := font.ParseTTC(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if len(faces) == 0 {
		return errors.New("text: empty font file")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	k := strings.ToLower(family)
	l.web[k] = append(l.web[k], webFace{faces[0], faces[0].Font, minWeight, maxWeight, italic, ranges})
	l.sets = map[setKey]*fontSet{}
	l.runs = map[runKey]*Run{}
	return nil
}

var generic = map[string][]string{
	"serif":      {"Times New Roman", "Liberation Serif", "DejaVu Serif", "Noto Serif", "serif"},
	"sans-serif": {"Arial", "Liberation Sans", "DejaVu Sans", "Noto Sans", "sans-serif"},
	"monospace":  {"Consolas", "DejaVu Sans Mono", "Liberation Mono", "Courier New", "monospace"},
	"system-ui":  {"Segoe UI", "Ubuntu", "Cantarell", "Noto Sans", "DejaVu Sans", "sans-serif"},
	"cursive":    {"Comic Sans MS", "cursive"},
	"fantasy":    {"Impact", "fantasy"},
	"emoji":      {"Segoe UI Emoji", "Noto Color Emoji", "emoji"},
	"math":       {"Cambria Math", "STIX Two Math", "math"},
}

func init() {
	if runtime.GOOS == "linux" {
		generic["serif"] = []string{"Liberation Serif", "DejaVu Serif", "Noto Serif", "Times New Roman", "serif"}
		generic["sans-serif"] = []string{"Liberation Sans", "DejaVu Sans", "Ubuntu", "Noto Sans", "Arial", "sans-serif"}
		generic["monospace"] = []string{"DejaVu Sans Mono", "Liberation Mono", "Ubuntu Mono", "Noto Sans Mono", "monospace"}
	}
	generic["ui-sans-serif"], generic["ui-serif"], generic["ui-monospace"] = generic["system-ui"], generic["serif"], generic["monospace"]
	generic["-apple-system"], generic["blinkmacsystemfont"], generic["ui-rounded"] = generic["system-ui"], generic["system-ui"], generic["system-ui"]
}

func (l *Library) set(s Spec) *fontSet {
	k := setKey{s.Family, s.Weight, s.Italic}
	if fs := l.sets[k]; fs != nil {
		return fs
	}
	fs := &fontSet{lib: l, key: k, faces: map[rune]*Font{}}
	for _, f := range strings.Split(s.Family, ",") {
		f = strings.TrimSpace(f)
		if g := generic[strings.ToLower(f)]; g != nil {
			fs.query.Families = append(fs.query.Families, g...)
		} else if f != "" {
			fs.query.Families = append(fs.query.Families, f)
		}
	}
	fs.query.Families = append(fs.query.Families, generic["serif"]...)
	fs.query.Aspect = font.Aspect{Style: font.StyleNormal, Weight: font.Weight(s.Weight), Stretch: font.StretchNormal}
	if s.Italic {
		fs.query.Aspect.Style = font.StyleItalic
	}
	l.sets[k] = fs
	fs.first = fs.resolve('x')
	return fs
}

// ResolveFace implements shaping.Fontmap.
func (fs *fontSet) ResolveFace(r rune) *font.Face { return fs.resolve(r).face }

func (fs *fontSet) resolve(r rune) *Font {
	if f := fs.faces[r]; f != nil {
		return f
	}
	f := fs.lookup(r)
	fs.faces[r] = f
	return f
}

func (fs *fontSet) lookup(r rune) *Font {
	l := fs.lib
	if fs.first != nil && (unicode.IsControl(r) || r == 0x200d || r >= 0xfe00 && r <= 0xfe0f || unicode.Is(unicode.Mn, r)) {
		if _, ok := fs.first.face.NominalGlyph(r); ok || !unicode.Is(unicode.Mn, r) {
			return fs.first
		}
	}
	families := strings.Split(fs.key.family, ",")
	for i, name := range families {
		w := fs.pickWeb(strings.ToLower(strings.TrimSpace(name)), r)
		if w == nil {
			continue
		}
		// An installed family listed earlier wins if it has the glyph.
		if i > 0 {
			l.fm.SetQuery(fontscan.Query{Families: families[:i], Aspect: fs.query.Aspect})
			if f := l.fm.ResolveFace(r); f != nil {
				fam, _ := l.fm.FontMetadata(f.Font)
				for _, n := range families[:i] {
					if font.NormalizeFamily(fam) == font.NormalizeFamily(n) {
						return l.wrap(f, fs.key)
					}
				}
			}
		}
		return w
	}
	q := fs.query
	if r >= 0x1f000 && r < 0x20000 || r >= 0x2600 && r < 0x2800 && fs.first != nil && !has(fs.first, r) {
		q.Families = append(append([]string(nil), generic["emoji"]...), q.Families...)
	}
	l.fm.SetQuery(q)
	l.fm.SetScript(language.LookupScript(r))
	f := l.fm.ResolveFace(r)
	if f == nil {
		if fs.first != nil {
			return fs.first
		}
		l.fm.SetQuery(fontscan.Query{Families: []string{"sans-serif"}})
		f = l.fm.ResolveFace('a')
	}
	return l.wrap(f, fs.key)
}

func has(f *Font, r rune) bool { _, ok := f.face.NominalGlyph(r); return ok }

func (fs *fontSet) pickWeb(name string, r rune) *Font {
	var best *webFace
	bestScore := math.MaxInt
	list := fs.lib.web[name]
	for i := range list {
		w := &list[i]
		if _, ok := w.data.NominalGlyph(r); !ok {
			continue
		}
		if w.ranges != nil {
			in := false
			for _, q := range w.ranges {
				in = in || r >= q[0] && r <= q[1]
			}
			if !in {
				continue
			}
		}
		score := 0
		if w.italic != fs.key.italic {
			score += 10000
		}
		switch {
		case fs.key.weight < w.lo:
			score += w.lo - fs.key.weight
		case fs.key.weight > w.hi:
			score += fs.key.weight - w.hi
		}
		if score <= bestScore {
			best, bestScore = w, score
		}
	}
	if best == nil {
		return nil
	}
	face := best.face
	weight := best.hi
	if best.lo != best.hi { // variable
		face = font.NewFace(best.data)
		weight = max(best.lo, min(best.hi, fs.key.weight))
		face.SetVariations([]font.Variation{{Tag: ot.MustNewTag("wght"), Value: float32(weight)}})
	}
	return fs.lib.font(face, fs.key.weight >= 600 && weight < 600, fs.key.italic && !best.italic)
}

func (l *Library) wrap(f *font.Face, k setKey) *Font {
	_, a := l.fm.FontMetadata(f.Font)
	return l.font(f, k.weight >= 600 && a.Weight < 600, k.italic && a.Style != font.StyleItalic)
}

func (l *Library) font(face *font.Face, bold, skew bool) *Font {
	if f := l.ids[face]; f != nil {
		if f.bold == bold && f.skew == skew {
			return f
		}
		// The same file with other synthesis needs its own identity.
		face = font.NewFace(face.Font)
	}
	l.nextID++
	f := &Font{ID: l.nextID, face: face, upem: float64(face.Upem()), bold: bold, skew: skew}
	face.SetPpem(128, 128) // choose a large strike for bitmap fonts
	l.ids[face] = f
	return f
}

// Metrics returns the metrics of the first available font.
func (l *Library) Metrics(s Spec) Metrics {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.set(s).first.metrics(s.Size)
}

func (f *Font) metrics(size float64) Metrics {
	k := size / f.upem
	var m Metrics
	if e, ok := f.face.FontHExtents(); ok {
		m.Ascent, m.Descent, m.Gap = float64(e.Ascender)*k, -float64(e.Descender)*k, math.Max(0, float64(e.LineGap)*k)
	}
	if m.Ascent+m.Descent <= 0 {
		m.Ascent, m.Descent = 0.8*size, 0.2*size
	}
	m.XHeight = float64(f.face.LineMetric(font.XHeight)) * k
	if m.XHeight <= 0 {
		m.XHeight = size / 2
	}
	m.UnderlinePos = -float64(f.face.LineMetric(font.UnderlinePosition)) * k
	m.UnderlineSize = float64(f.face.LineMetric(font.UnderlineThickness)) * k
	if m.UnderlineSize <= 0 {
		m.UnderlineSize = size / 16
	}
	if m.UnderlinePos <= 0 {
		m.UnderlinePos = size / 10
	}
	return m
}

const maxCached = 20000

// Shape converts a piece of text to glyphs. The result is shared: callers
// must not modify it.
func (l *Library) Shape(text string, s Spec) *Run {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := runKey{s, text}
	if r := l.runs[k]; r != nil {
		return r
	}
	if len(l.runs) > maxCached {
		clear(l.runs)
	}
	r := l.shape(text, s)
	l.runs[k] = r
	return r
}

func (l *Library) shape(text string, s Spec) *Run {
	r := &Run{Text: text}
	if text == "" {
		return r
	}
	fs := l.set(s)
	add := func(part string, base int, size float64) {
		runes := []rune(part)
		offs := make([]int, len(runes)+1)
		i := 0
		for j, c := range part {
			offs[i] = j
			i++
			_ = c
		}
		offs[len(runes)] = len(part)
		in := shaping.Input{Text: runes, RunEnd: len(runes), Direction: di.DirectionLTR, Face: fs.first.face,
			Size: fixed.Int26_6(math.Round(size * 64)), Language: "en"}
		if s.Letter != 0 {
			in.FontFeatures = []shaping.FontFeature{{Tag: ot.MustNewTag("liga"), Value: 0}, {Tag: ot.MustNewTag("clig"), Value: 0}}
		}
		if rtl(runes) {
			in.Direction, r.RTL = di.DirectionRTL, true
		}
		parts := shaping.SplitByFace(in, fs)
		if r.RTL {
			for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
				parts[i], parts[j] = parts[j], parts[i]
			}
		}
		for _, p := range parts {
			p.Script = script(runes[p.RunStart:p.RunEnd])
			out := l.shaper.Shape(p)
			f := l.ids[p.Face]
			if f == nil {
				f = fs.first
			}
			for i, g := range out.Glyphs {
				adv := px(g.Advance)
				c := g.TextIndex()
				r.Glyphs = append(r.Glyphs, Glyph{Font: f, ID: uint32(g.GlyphID), X: r.Width + px(g.XOffset), Y: -px(g.YOffset),
					Size: size, Cluster: base + offs[c]})
				last := i+1 == len(out.Glyphs) || out.Glyphs[i+1].TextIndex() != c
				if last {
					adv += s.Letter
					if runes[c] == ' ' || runes[c] == 0xa0 {
						adv += s.Word
					}
				}
				r.Glyphs[len(r.Glyphs)-1].Adv = adv
				r.Width += adv
			}
		}
	}
	if !s.SmallCaps {
		add(text, 0, s.Size)
		return r
	}
	for i := 0; i < len(text); {
		c, _ := utf8.DecodeRuneInString(text[i:])
		low := unicode.IsLower(c)
		j := i
		for j < len(text) {
			c, n := utf8.DecodeRuneInString(text[j:])
			if unicode.IsLower(c) != low {
				break
			}
			j += n
		}
		if up := strings.ToUpper(text[i:j]); low && len(up) == j-i {
			add(up, i, s.Size*0.8)
		} else {
			add(text[i:j], i, s.Size)
		}
		i = j
	}
	return r
}

func px(v fixed.Int26_6) float64 { return float64(v) / 64 }

func rtl(r []rune) bool {
	for _, c := range r {
		if c >= 0x590 && c < 0x900 || c >= 0xfb1d && c <= 0xfdff || c >= 0xfe70 && c <= 0xfeff {
			return true
		}
		if c < 0x590 && unicode.IsLetter(c) {
			return false
		}
	}
	return false
}

func script(r []rune) language.Script {
	for _, c := range r {
		if s := language.LookupScript(c); s != language.Common && s != language.Inherited && s != language.Unknown {
			return s
		}
	}
	return language.Latin
}

// Caret returns the x position of the boundary before the byte offset.
func (r *Run) Caret(off int) float64 {
	if off >= len(r.Text) {
		if r.RTL {
			return 0
		}
		return r.Width
	}
	if off <= 0 {
		if r.RTL {
			return r.Width
		}
		return 0
	}
	// Find the cluster containing off and interpolate inside ligatures.
	x := 0.0
	for i := 0; i < len(r.Glyphs); {
		c, w, j := r.Glyphs[i].Cluster, 0.0, i
		for j < len(r.Glyphs) && r.Glyphs[j].Cluster == c {
			w += r.Glyphs[j].Adv
			j++
		}
		end := r.clusterEnd(i, j)
		if off >= c && off < end {
			t := float64(utf8.RuneCountInString(r.Text[c:off])) / float64(max(1, utf8.RuneCountInString(r.Text[c:end])))
			if r.RTL {
				return x + w*(1-t)
			}
			return x + w*t
		}
		x += w
		i = j
	}
	return x
}

func (r *Run) clusterEnd(i, j int) int {
	if r.RTL {
		if i > 0 {
			return r.Glyphs[i-1].Cluster
		}
		return len(r.Text)
	}
	if j < len(r.Glyphs) {
		return r.Glyphs[j].Cluster
	}
	return len(r.Text)
}

// Index returns the byte offset of the character boundary closest to x.
func (r *Run) Index(x float64) int {
	best, dist := 0, math.Inf(1)
	for i := 0; i <= len(r.Text); i++ {
		if i < len(r.Text) && !utf8.RuneStart(r.Text[i]) {
			continue
		}
		if d := math.Abs(r.Caret(i) - x); d < dist {
			best, dist = i, d
		}
	}
	return best
}

// Breaks returns the byte offsets at which a line may break inside s,
// excluding its start and end.
func (l *Library) Breaks(s string) []int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.breaks[s]; ok {
		return b
	}
	if len(l.breaks) > maxCached {
		clear(l.breaks)
	}
	l.seg.Init([]rune(strings.ToValidUTF8(s, "\ufffd")))
	var out []int
	it := l.seg.LineIterator()
	off := 0
	for it.Next() {
		off += len(string(it.Line().Text))
		if off < len(s) {
			out = append(out, off)
		}
	}
	l.breaks[s] = out
	return out
}

// Graphemes returns the boundaries between user-perceived characters.
func (l *Library) Graphemes(s string) []int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seg.Init([]rune(strings.ToValidUTF8(s, "\ufffd")))
	out := []int{0}
	it := l.seg.GraphemeIterator()
	off := 0
	for it.Next() {
		off += len(string(it.Grapheme().Text))
		out = append(out, off)
	}
	return out
}
