package css

import (
	"math"
	"testing"

	"gotogay/dom"
	"gotogay/html"
)

func style(t *testing.T, sheet, markup, sel string) *Style {
	t.Helper()
	d := html.Parse(markup)
	e := NewEngine()
	e.Update([]*Sheet{ParseSheet(sheet, "http://x/a/b.css")}, Media{W: 1000, H: 500, DPR: 1})
	l, err := ParseSelectors(sel)
	if err != nil {
		t.Fatal(err)
	}
	n := QueryAll(d.Node, l, true)
	if len(n) == 0 {
		t.Fatalf("no element matches %s", sel)
	}
	var comp func(n *dom.Node) *Style
	comp = func(n *dom.Node) *Style {
		if n == nil || n.Type != dom.ElementNode {
			return nil
		}
		return e.Compute(n, comp(n.Parent))
	}
	return comp(n[0])
}

func TestComputed(t *testing.T) {
	for _, c := range []struct{ sheet, prop, want string }{
		{"p{color:red} #a{color:blue} .b{color:lime}", "color", "rgb(0, 0, 255)"},
		{"p{color:red!important} #a{color:blue}", "color", "rgb(255, 0, 0)"},
		{"div{color:#123} p{color:inherit}", "color", "rgb(17, 34, 51)"},
		{"div{font-size:20px} p{font-size:1.5em;margin:2em 1em}", "margin", "60px 30px"},
		{"p{width:calc(100% - 2 * 10px)}", "width", "calc(100% - (2 * 10px))"},
		{"p{width:calc(1rem + 10vw)}", "width", "116px"},
		{"p{width:clamp(10px, 50vw, 300px)}", "width", "300px"},
		{":root{--c:var(--d);--d:#0f0} p{color:var(--c)}", "color", "rgb(0, 255, 0)"},
		{"p{color:var(--nope, rgb(1 2 3 / 50%))}", "color", "rgba(1, 2, 3, 0.5)"},
		{":root{--a:var(--b);--b:var(--a)} p{color:var(--a, red)}", "color", "rgb(255, 0, 0)"},
		{"@media (min-width: 900px){p{color:red}} @media (width < 900px){p{color:blue}}", "color", "rgb(255, 0, 0)"},
		{"@media print, (orientation: landscape) and (not (color)){p{color:red}}", "color", "rgb(0, 0, 0)"},
		{"@layer a,b; @layer b{p{color:red}} @layer a{#a{color:blue}}", "color", "rgb(255, 0, 0)"},
		{"@supports (display:grid) and (not (foo:bar)){p{color:red}}", "color", "rgb(255, 0, 0)"},
		{"div{& p{color:red} .b&{color:blue}}", "color", "rgb(255, 0, 0)"},
		{"div{color:red; > p{color:lime}}", "color", "rgb(0, 255, 0)"},
		{"p{border:2px solid} ", "border-top-width", "2px"},
		{"p{flex:1}", "flex-basis", "0%"},
		{"p{background:url(i.png) no-repeat center/cover, red}", "background-size", "cover, auto auto"},
		{"p{background:url(i.png)}", "background-image", `url("http://x/a/i.png")`},
		{"p{color:hsl(120 100% 25%)}", "color", "rgb(0, 128, 0)"},
		{"p{color:oklch(0.628 0.2577 29.23)}", "color", "rgb(255, 0, 0)"},
		{"p{color:color-mix(in srgb, red, blue)}", "color", "rgb(128, 0, 128)"},
		{"p{margin:1px;margin:bogus}", "margin", "1px"},
		{"p{grid-area:1/2/span 3}", "grid-row-end", "span 3"},
		{"p{grid-template-columns:repeat(2,1fr) minmax(10px,auto)}", "grid-template-columns", "repeat(2, 1fr) minmax(10px, auto)"},
		{"p{font:italic bold 12px/2 Arial, sans-serif}", "line-height", "24px"},
		{"p:not(.zz):nth-child(2n+1):has(+ i){color:red}", "color", "rgb(255, 0, 0)"},
		{"p:nth-child(2){color:red}", "color", "rgb(0, 0, 0)"},
		{"p{transform:translate(10px,50%) rotate(.5turn)}", "transform", "translate(10px, 50%) rotate(180deg)"},
		{"p{font-weight:bold} #a{font-weight:bolder}", "font-weight", "700"},
		{"p{clip:rect(0 0 1px auto)}", "clip", "rect(0px, 0px, 1px, auto)"},
		{"p{clip-path:inset(1em 50%)}", "clip-path", "inset(16px 50% 16px 50%)"},
		{"p{-webkit-mask:url(a.svg) center}", "mask-image", "url()"},
		{"p{inset:auto 0 1px}", "left", "0px"},
	} {
		s := style(t, c.sheet, `<!doctype html><div><p id=a class=b>x</p><i></i></div>`, "p")
		if got := s.Value(c.prop); got != c.want {
			t.Errorf("%s\n %s: got %q want %q", c.sheet, c.prop, got, c.want)
		}
	}
}

func TestSelectors(t *testing.T) {
	d := html.Parse(`<ul id=u><li class="x y">1<li>2<li data-k="foo-bar">3<li>4</ul><p>a<b>b</b></p><input disabled><a href=#>l</a>`)
	for sel, want := range map[string]int{
		"li": 4, "li:first-child": 1, "li:nth-child(odd)": 2, "li:nth-child(-n+3)": 3, "li:nth-last-child(1)": 1,
		".x.y": 1, "[data-k|=foo]": 1, "[data-k$=bar]": 1, "[data-k*='o-b']": 1, "ul > li + li": 3, "li ~ li:not(:last-child)": 2,
		"*:is(b, i)": 1, "p:has(> b)": 1, ":disabled": 1, "a:link": 1, "li:nth-child(2 of :not(.x))": 1, "#u li, b": 5, "body ul li": 4,
	} {
		l, err := ParseSelectors(sel)
		if err != nil {
			t.Errorf("%s: %v", sel, err)
			continue
		}
		if got := len(QueryAll(d.Node, l, false)); got != want {
			t.Errorf("%s: got %d want %d", sel, got, want)
		}
	}
	for _, bad := range []string{"", "a >", "..x", "a:unknown", "[=x]", "> a"} {
		if _, err := ParseSelectors(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestEasing(t *testing.T) {
	if v := easings["ease"].At(0.5); math.Abs(v-0.8024) > 1e-3 {
		t.Error(v)
	}
}

func TestSample(t *testing.T) {
	e := NewEngine()
	sh := ParseSheet("@keyframes k{0%{opacity:0;width:10px}50%{opacity:1}to{opacity:0;width:30px}}", "")
	e.Update([]*Sheet{sh}, Media{W: 1, H: 1})
	s, geo := e.Sample(NewStyle(nil, "block"), nil, e.Keyframes("k"), 0.25, Easing{})
	if s.Opacity != 0.5 || s.Width.V != 15 || !geo {
		t.Error(s.Opacity, s.Width, geo)
	}
}

func FuzzSheet(f *testing.F) {
	f.Add("a:not(b){color:var(--x);background:url(x) 1px/2px;grid:auto-flow/1fr}@media(x<1){}")
	d := html.Parse("<div><p>")
	f.Fuzz(func(t *testing.T, src string) {
		e := NewEngine()
		e.Update([]*Sheet{ParseSheet("p{"+src+"}", ""), ParseSheet(src, "")}, Media{W: 9, H: 9})
		e.Compute(d.Body().FirstChild, nil)
	})
}
