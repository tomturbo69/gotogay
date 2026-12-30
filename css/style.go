package css

// Style is a computed style. Lengths are in CSS pixels or percentages.
type Style struct {
	Inherited

	Display, Position, Float, Clear, BoxSizing string
	Width, Height, MinW, MinH, MaxW, MaxH      Length
	Margin, Padding, Inset                     [4]Length // top, right, bottom, left
	Border                                     [4]BorderSide
	Radius                                     [4][2]Length // tl, tr, br, bl; horizontal, vertical
	Outline                                    BorderSide
	OutlineOffset                              Length
	AspectRatio                                float64

	BgColor        Color
	BgImage        []Image
	BgPos          [][2]Length
	BgSize         []BgSize
	BgRepeat       [][2]string
	BgClip         []string
	BgOrigin       []string
	BgAttach       []string
	Shadow         []Shadow
	Opacity        float64
	Overflow       [2]string // x, y
	ZIndex         int
	ZAuto          bool
	Transform      []TransformOp
	Origin         [2]Length
	WillChange     string
	Clip, ClipPath Clip
	Masked         bool // has a mask-image; masks are not supported

	TextDecoration Decoration
	TextOverflow   string
	LineClamp      int
	VAlign         string // keyword, or "" when VAlignLen applies
	VAlignLen      Length
	UnicodeBidi    string
	ObjectFit      string
	ObjectPos      [2]Length
	TableLayout    string
	Appearance     string
	Content        []ContentItem
	ContentNone    bool // content: none or normal
	CounterReset   []Counter
	CounterInc     []Counter
	ScrollBehavior string
	Resize         string

	FlexDir, FlexWrap                                      string
	Grow, Shrink                                           float64
	Basis                                                  Length
	BasisContent                                           bool
	Order                                                  int
	JustifyContent, AlignContent, AlignItems, JustifyItems string
	AlignSelf, JustifySelf                                 string
	RowGap, ColGap                                         Length

	GridCols, GridRows         GridTemplate
	GridAreas                  [][]string
	GridAutoCols, GridAutoRows []Track
	GridFlow                   string
	GridRow, GridCol           [2]GridLine

	Transitions []Transition
	Animations  []Animation

	// Pseudos holds the styles of generated pseudo-elements, by name.
	Pseudos map[string]*Style

	vars map[string][]Token
	set  map[string]bool // properties given by author rules, for control theming
}

// Inherited holds the properties that children receive by default.
type Inherited struct {
	Color          Color
	FontFamily     []string
	FontSize       float64
	FontWeight     int
	Italic         bool
	SmallCaps      bool
	LineHeight     LineHeight
	LetterSpacing  Length
	WordSpacing    Length
	TextAlign      string
	TextIndent     Length
	TextTransform  string
	WhiteSpace     string
	WordBreak      string
	OverflowWrap   string
	TabSize        float64
	TextShadow     []Shadow
	Direction      string
	Visibility     string
	Cursor         string
	PointerEvents  string
	UserSelect     string
	ListType       string
	ListPos        string
	BorderCollapse string
	BorderSpacing  [2]Length
	CaptionSide    string
	EmptyCells     string
	AccentColor    Color
	CaretColor     Color
	ColorScheme    string
	Quotes         []string
	ImageRendering string
}

type BorderSide struct {
	Width Length
	Style string
	Color Color
}

// W returns the used width, which is zero for invisible borders.
func (b BorderSide) W() float64 {
	if b.Style == "none" || b.Style == "hidden" {
		return 0
	}
	return b.Width.V
}

type BgSize struct {
	Fit  string // cover, contain or ""
	W, H Length
}

type Shadow struct {
	X, Y, Blur, Spread Length
	Color              Color
	Inset              bool
}

type LineHeight struct {
	Normal bool
	Mul    float64
	Len    Length // used when Mul is zero and Normal is false
}

type Decoration struct {
	Under, Over, Through bool
	Color                Color
	Style                string
	Thickness            Length
}

// Clip is a clipping rectangle: insets from the edges of the border box or,
// for the clip property, distances from its top left corner.
type Clip struct {
	Kind string // "", inset or rect
	V    [4]Length
}

type ContentItem struct {
	Kind string // string, attr, counter, counters, open-quote, close-quote, url
	Text string
	Sep  string
	Type string // counter style
}

type Counter struct {
	Name string
	N    int
}

type Track struct {
	Min, Max Length // Max may be Fr
	Fit      Length // fit-content() limit when Max.U == FitContent
}

type GridTemplate struct {
	Tracks []Track
	Names  [][]string // names of the line before each track; one extra at the end
	// An auto-fill/auto-fit repeat is inserted before Tracks[AutoAt].
	Auto      []Track
	AutoNames [][]string
	AutoAt    int
	AutoFit   bool
	src       string
}

type GridLine struct {
	Auto bool
	Span bool
	N    int
	Name string
}

type Transition struct {
	Prop            string
	Duration, Delay float64
	Ease            Easing
}

type Animation struct {
	Name            string
	Duration, Delay float64
	Ease            Easing
	Count           float64 // may be +Inf
	Direction       string
	Fill            string
	Paused          bool
}

var auto = Length{U: Auto}

// initial is the style of a hypothetical root parent.
var initial = func() *Style {
	pct50 := Length{V: 50, U: Pct_}
	side := BorderSide{Width: L(3), Style: "none", Color: Color{Current: true}}
	return &Style{
		Inherited: Inherited{
			Color: Black, FontFamily: []string{"serif"}, FontSize: 16, FontWeight: 400,
			LineHeight: LineHeight{Normal: true}, TextAlign: "start", TextTransform: "none", WhiteSpace: "normal",
			WordBreak: "normal", OverflowWrap: "normal", TabSize: 8, Direction: "ltr", Visibility: "visible",
			Cursor: "auto", PointerEvents: "auto", UserSelect: "auto", ListType: "disc", ListPos: "outside",
			BorderCollapse: "separate", CaptionSide: "top", EmptyCells: "show", ColorScheme: "normal",
			AccentColor: Color{R: 0x00, G: 0x75, B: 0xff, A: 255}, CaretColor: Color{Current: true},
			ImageRendering: "auto",
		},
		Display: "inline", Position: "static", Float: "none", Clear: "none", BoxSizing: "content-box",
		Width: auto, Height: auto, MinW: auto, MinH: auto, MaxW: Length{U: NoneU}, MaxH: Length{U: NoneU},
		Inset: [4]Length{auto, auto, auto, auto}, Border: [4]BorderSide{side, side, side, side},
		Outline: side, Opacity: 1, Overflow: [2]string{"visible", "visible"}, ZAuto: true,
		Origin: [2]Length{pct50, pct50}, TextDecoration: Decoration{Color: Color{Current: true}, Style: "solid", Thickness: auto},
		TextOverflow: "clip", VAlign: "baseline", UnicodeBidi: "normal", ObjectFit: "fill", ObjectPos: [2]Length{pct50, pct50},
		TableLayout: "auto", Appearance: "none", ContentNone: true, ScrollBehavior: "auto", Resize: "none",
		FlexDir: "row", FlexWrap: "nowrap", Shrink: 1, Basis: auto,
		JustifyContent: "normal", AlignContent: "normal", AlignItems: "normal", JustifyItems: "normal", AlignSelf: "auto", JustifySelf: "auto",
		GridFlow: "row", GridRow: [2]GridLine{{Auto: true}, {Auto: true}}, GridCol: [2]GridLine{{Auto: true}, {Auto: true}},
		BgImage: nil,
	}
}()

// NewStyle returns the style of an anonymous box: inherited values from
// parent and initial values otherwise.
func NewStyle(parent *Style, display string) *Style {
	s := *initial
	if parent != nil {
		s.Inherited = parent.Inherited
		s.vars = parent.vars
	}
	s.Display = display
	return &s
}

// Resolve replaces currentcolor by the element's text colour.
func (s *Style) Resolve(c Color) Color {
	if c.Current {
		return s.Color
	}
	return c
}

// AuthorSet reports whether an author rule specified the named longhand.
func (s *Style) AuthorSet(name string) bool { return s.set[name] }

// LineHeightPx returns the used line height, or -1 for "normal".
func (s *Style) LineHeightPx() float64 {
	switch {
	case s.LineHeight.Normal:
		return -1
	case s.LineHeight.Mul > 0:
		return s.LineHeight.Mul * s.FontSize
	}
	return s.LineHeight.Len.V
}
