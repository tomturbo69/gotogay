package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/html"
	"gotogay/text"
)

var fonts *text.Library

func build(t testing.TB, src string) (*Tree, *dom.Document) {
	t.Helper()
	if fonts == nil {
		var err error
		if fonts, err = text.New(); err != nil {
			t.Skip(err)
		}
	}
	doc := html.Parse(src)
	e := css.NewEngine()
	var sheets []*css.Sheet
	doc.Walk(func(n *dom.Node) bool {
		if n.Tag == "style" {
			sheets = append(sheets, css.ParseSheet(n.Text(), ""))
		}
		return true
	})
	e.Update(sheets, css.Media{W: 800, H: 600, DPR: 1})
	var style func(n *dom.Node, parent *css.Style)
	style = func(n *dom.Node, parent *css.Style) {
		s := e.Compute(n, parent)
		n.Style = s
		for c := n.FirstElement(); c != nil; c = c.NextElement() {
			style(c, s)
		}
	}
	if r := doc.DocumentElement(); r != nil {
		style(r, nil)
	}
	tree := Build(doc, Env{Fonts: fonts, ViewW: 800, ViewH: 600,
		Image:    func(u string) (float64, float64, bool, bool) { return 100, 50, u != "", false },
		ImageURL: func(n *dom.Node) string { return n.Get("src") }})
	tree.Layout()
	return tree, doc
}

func rect(tr *Tree, doc *dom.Document, id string) string {
	b := tr.Boxes[doc.ByID(id)]
	if b == nil {
		return "none"
	}
	var x, y, w, h float64
	if b.Kind == Inline {
		l, tp, r, bt, _ := b.inlineBounds()
		x, y, w, h = l, tp, r-l, bt-tp
		b = b.Owner
	} else {
		w, h = b.W, b.H
	}
	for ; b != nil; b = b.Owner {
		if b.Kind == Inline {
			continue
		}
		x += b.X + b.DX
		y += b.Y + b.DY
		if b == tr.Root {
			break
		}
	}
	f := func(v float64) string { return strings.TrimSuffix(fmt.Sprintf("%.1f", math.Round(v*10)/10), ".0") }
	return f(x) + " " + f(y) + " " + f(w) + " " + f(h)
}

const reset = `<!doctype html><style>*{margin:0;padding:0;border:0 solid;box-sizing:border-box}body{font:10px/20px Arial}`

func TestLayout(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"block", `</style><div id=a style="height:30px"></div><div id=b style="margin:10px;height:20px;width:50%"></div>`, "a:0 0 800 30 b:10 40 400 20"},
		{"collapse", `</style><div id=a style="margin:20px 0"><p id=b style="margin:30px 0;height:10px"></p></div><p id=c style="margin-top:10px;height:5px"></p>`,
			"a:0 30 800 10 b:0 30 800 10 c:0 70 800 5"},
		{"emptycollapse", `</style><p style="height:5px"></p><p style="margin:20px 0"></p><p id=a style="margin-top:15px;height:5px">`, "a:0 25 800 5"},
		{"bodymargin", `body{margin:8px}</style><h1 id=a style="margin:20px 0;height:10px"></h1>`, "a:8 20 784 10"},
		{"auto", `</style><div id=a style="width:200px;margin:0 auto;height:1px"></div>`, "a:300 0 200 1"},
		{"contentbox", `</style><div id=a style="box-sizing:content-box;width:100px;height:20px;padding:5px;border:1px solid"></div>`, "a:0 0 112 32"},
		{"minmax", `</style><div id=a style="max-width:100px;min-height:40px"></div>`, "a:0 0 100 40"},
		{"calc", `</style><div id=a style="width:calc(100% - 100px);height:calc(10px*2)"></div>`, "a:0 0 700 20"},
		{"pctheight", `html,body{height:100%}</style><div id=a style="height:50%"></div>`, "a:0 0 800 300"},
		{"rel", `</style><div id=a style="position:relative;left:5px;top:-3px;height:9px"></div>`, "a:5 -3 800 9"},
		{"abs", `</style><div style="position:relative;margin:10px;height:100px;width:200px"><i id=a style="position:absolute;right:10px;bottom:20px;width:30px;height:5px"></i><i id=b style="position:absolute;inset:10px"></i><i id=c style="position:absolute;inset:0;margin:auto;width:50px;height:20px"></i></div>`,
			"a:170 85 30 5 b:20 20 180 80 c:85 50 50 20"},
		{"absstatic", `</style><p style="height:10px"></p><div id=a style="position:absolute;width:5px;height:5px"></div>`, "a:0 10 5 5"},
		{"abspct", `</style><div style="position:relative;height:100px;width:200px;padding:20px"><b id=a style="position:absolute;top:50%;left:50%;width:100%;height:25%"></b></div>`, "a:100 50 200 25"},
		{"fixed", `</style><div style="margin:50px"><b id=a style="position:fixed;bottom:0;right:0;width:10px;height:10px"></b></div>`, "a:790 590 10 10"},
		{"float", `</style><div id=a style="float:left;width:100px;height:50px"></div><div id=b style="float:right;width:100px;height:30px"></div><div id=c style="overflow:hidden;height:10px"></div><p id=d style="clear:both;height:1px">`,
			"a:0 0 100 50 b:700 0 100 30 c:100 0 600 10 d:0 50 800 1"},
		{"floatwrap", `</style><div style="width:250px;overflow:hidden" id=p><i id=a style="float:left;width:100px;height:20px"></i><i id=b style="float:left;width:100px;height:30px"></i><i id=c style="float:left;width:100px;height:10px"></i></div>`,
			"p:0 0 250 40 a:0 0 100 20 b:100 0 100 30 c:0 30 100 10"},
		{"lines", `</style><p id=a style="width:60px">aaaa bbbb cccc dddd</p>`, "a:0 0 60 40"},
		{"br", `</style><p id=a>a<br>b<br><br>c</p>`, "a:0 0 800 80"},
		{"pre", `</style><pre id=a style="font:inherit">a
b

c</pre>`, "a:0 0 800 80"},
		{"inlineblock", `</style><p id=p><span id=a style="display:inline-block;width:50px;height:40px"></span><span id=b style="display:inline-block;width:50px;height:20px;vertical-align:top"></span></p>`, "a:0 0 50 40 b:50 0 50 20"},
		{"img", `</style><img id=a src=x><img id=b src=x width=50><img id=c src=x style="height:100px"><img id=d src=x style="display:block;max-width:20px">`, "a:0 50 100 50"},
		{"imgratio", `</style><img id=b src=x style="width:50px;display:block"><img id=c src=x style="height:100px;display:block"><img id=d src=x style="display:block;max-width:20px">`, "b:0 0 50 25 c:0 25 200 100 d:0 125 20 10"},
		{"shrink", `</style><div id=a style="float:left"><p style="width:70px;height:5px"></p></div>`, "a:0 0 70 5"},
		{"flex", `</style><div style="display:flex;width:300px;gap:10px"><b id=a style="flex:1;height:10px"></b><b id=b style="flex:2"></b><b id=c style="width:60px;height:30px"></b></div>`,
			"a:0 0 73.3 10 b:83.3 0 146.7 30 c:240 0 60 30"},
		{"flexalign", `</style><div style="display:flex;width:300px;height:100px;justify-content:space-between;align-items:center"><b id=a style="width:50px;height:10px"></b><b id=b style="width:50px;height:20px;align-self:flex-end"></b></div>`,
			"a:0 45 50 10 b:250 80 50 20"},
		{"flexshrink", `</style><div style="display:flex;width:100px"><b id=a style="width:100px;height:1px"></b><b id=b style="width:100px;flex-shrink:3"></b></div>`, "a:0 0 75 1 b:75 0 25 1"},
		{"flexwrap", `</style><div id=p style="display:flex;flex-wrap:wrap;width:100px;gap:5px"><b id=a style="width:60px;height:10px"></b><b id=b style="width:60px;height:10px"></b></div>`, "p:0 0 100 25 a:0 0 60 10 b:0 15 60 10"},
		{"flexcol", `</style><div style="display:flex;flex-direction:column;height:200px;width:100px"><b id=a style="height:50px"></b><b id=b style="flex:1"></b><b id=c style="height:20px;align-self:flex-end;width:10px"></b></div>`,
			"a:0 0 100 50 b:0 50 100 130 c:90 180 10 20"},
		{"flexcolmin", `</style><div id=p style="display:flex;flex-direction:column;min-height:100vh"><b id=a style="height:50px"></b><b id=b style="flex:1"></b></div>`, "p:0 0 800 600 b:0 50 800 550"},
		{"flexauto", `</style><div style="display:flex"><b id=a style="width:10px;height:10px"></b><b id=b style="margin-left:auto;width:10px"></b></div>`, "a:0 0 10 10 b:790 0 10 10"},
		{"flexreverse", `</style><div style="display:flex;flex-direction:row-reverse;width:100px"><b id=a style="width:10px;height:10px"></b><b id=b style="width:10px"></b></div>`, "a:90 0 10 10 b:80 0 10 10"},
		{"flexorder", `</style><div style="display:flex"><b id=a style="width:10px;height:10px;order:2"></b><b id=b style="width:20px"></b></div>`, "a:20 0 10 10 b:0 0 20 10"},
		{"flexminauto", `</style><div style="display:flex;width:100px"><b id=a style="flex:1"><i style="display:block;width:80px;height:5px"></i></b><b id=b style="flex:1"></b></div>`, "a:0 0 80 5 b:80 0 20 5"},
		{"flexnested", `</style><div style="display:flex;height:100px"><div style="display:flex;flex-direction:column;width:50px"><b id=a style="flex:1"></b><b id=b style="flex:1"></b></div></div>`, "a:0 0 50 50 b:0 50 50 50"},
		{"flexmaxw", `</style><div style="display:flex;width:300px"><b id=a style="flex:1;max-width:50px;height:1px"></b><b id=b style="flex:1"></b></div>`, "a:0 0 50 1 b:50 0 250 1"},
		{"grid", `</style><div style="display:grid;grid-template-columns:100px 1fr 2fr;gap:10px;width:430px"><b id=a style="height:10px"></b><b id=b></b><b id=c></b><b id=d style="grid-column:span 2;height:20px"></b></div>`,
			"a:0 0 100 10 b:110 0 103.3 10 c:223.3 0 206.7 10 d:0 20 213.3 20"},
		{"gridareas", `</style><div style="display:grid;grid-template:'h h' 30px 's m' 1fr / 50px 1fr;height:200px;width:200px"><b id=a style="grid-area:m"></b><b id=b style="grid-area:h"></b><b id=c style="grid-area:s"></b></div>`,
			"a:50 30 150 170 b:0 0 200 30 c:0 30 50 170"},
		{"gridfill", `</style><div style="display:grid;grid-template-columns:repeat(auto-fill,minmax(90px,1fr));gap:10px;width:310px"><b id=a style="height:5px"></b><b></b><b id=c></b><b id=d style="height:5px"></b></div>`,
			"a:0 0 96.7 5 c:213.3 0 96.7 5 d:0 15 96.7 5"},
		{"gridplace", `</style><div style="display:grid;grid-template-columns:repeat(3,50px);grid-auto-rows:20px;width:150px"><b id=a style="grid-column:2/4;grid-row:2"></b><b id=b style="grid-column:-2/-1"></b><b id=c></b></div>`,
			"a:50 20 100 20 b:100 0 50 20 c:0 20 50 20"},
		{"gridalign", `</style><div style="display:grid;place-items:center;width:100px;height:100px"><b id=a style="width:10px;height:20px"></b></div>`, "a:45 40 10 20"},
		{"gridauto", `</style><div style="display:grid;grid-template-columns:auto auto;width:200px"><b id=a style="height:10px"></b><b id=b></b></div>`, "a:0 0 100 10 b:100 0 100 10"},
		{"table", `</style><table style="border-spacing:2px;width:206px"><tr><td id=a style="width:50px;height:10px"></td><td id=b></td></tr><tr><td id=c colspan=2 style="height:20px"></td></tr></table>`,
			"a:2 2 50 10 b:54 2 150 10 c:2 14 202 20"},
		{"tablespan", `</style><table style="border-spacing:0"><tr><td id=a rowspan=2 style="width:10px;height:60px"></td><td id=b style="width:20px;height:10px"></td></tr><tr><td id=c style="height:20px"></td></tr></table>`,
			"a:0 0 10 60 b:10 0 20 10 c:10 10 20 50"},
		{"tablecollapse", `</style><table id=t style="border-collapse:collapse"><tr><td id=a style="border:2px solid;width:20px;height:20px"></td><td id=b style="border:2px solid;width:20px"></td></tr></table>`,
			"t:0 0 40 20 a:0 0 20 20 b:20 0 20 20"},
		{"cellmiddle", `</style><table style="border-spacing:0"><tr><td style="height:100px"></td><td><p id=a style="height:20px;width:5px"></p></td></tr></table>`, "a:0 40 5 20"},
		{"inlinerect", `</style><p>ab <span id=a style="padding:0 5px;border-left:3px solid"><i style="display:inline-block;width:20px;height:5px"></i></span></p>`, ""},
		{"center", `</style><div style="text-align:center"><i id=a style="display:inline-block;width:100px;height:20px"></i></div>`, "a:350 0 100 20"},
		{"vmiddle", `</style><div style="line-height:100px"><i id=a style="display:inline-block;width:10px;height:20px;vertical-align:middle"></i></div>`, ""},
		{"contents", `</style><div style="display:flex"><div style="display:contents"><b id=a style="width:10px;height:5px"></b><b id=b style="width:10px"></b></div></div>`, "a:0 0 10 5 b:10 0 10 5"},
		{"aspect", `</style><div id=a style="width:160px;aspect-ratio:16/9"></div>`, "a:0 0 160 90"},
		{"boxinline", `</style><span>x<div id=a style="height:10px"></div>y</span>`, "a:0 20 800 10"},
		{"overflowpad", `</style><div id=a style="padding:10px;overflow:auto;height:50px"><p id=b style="height:100px"></p></div>`, "a:0 0 800 50 b:10 10 780 100"},
		{"negmargin", `</style><div style="height:20px"></div><div id=a style="margin-top:-5px;margin-left:-10px;height:10px"></div>`, "a:-10 15 810 10"},
		{"nowrapscroll", `</style><div id=a style="width:50px;white-space:nowrap">aaaa aaaa aaaa aaaa</div>`, "a:0 0 50 20"},
		{"breakword", `</style><div id=a style="width:20px;overflow-wrap:break-word;font-size:10px">aaaaaaa</div>`, "a:0 0 20 60"},
		{"listitem", `</style><ul style="padding-left:40px"><li id=a>x</li><li id=b style="list-style-position:inside">y</li></ul>`, "a:40 0 760 20 b:40 20 760 20"},
		{"flexabscenter", `</style><div style="display:flex;position:relative;width:100px;height:100px;align-items:center;justify-content:center"><b id=a style="position:absolute;width:10px;height:10px"></b></div>`, "a:45 45 10 10"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr, doc := build(t, reset+c.src)
			for _, part := range splitWant(c.want) {
				if got := rect(tr, doc, part[0]); got != part[1] {
					t.Errorf("#%s = %s, want %s", part[0], got, part[1])
				}
			}
		})
	}
}

func splitWant(s string) (out [][2]string) {
	f := strings.Fields(s)
	for i := 0; i+3 < len(f); i += 4 {
		id, first, _ := strings.Cut(f[i], ":")
		out = append(out, [2]string{id, first + " " + strings.Join(f[i+1:i+4], " ")})
	}
	return
}

func TestLineContent(t *testing.T) {
	tr, doc := build(t, reset+`</style><p id=p style="width:120px;text-align:justify">Hello <b>bold</b> and   some more text that wraps</p>`)
	b := tr.Boxes[doc.ByID("p")]
	if len(b.Lines) != 2 {
		t.Fatalf("%d lines", len(b.Lines))
	}
	l := b.Lines[0]
	if math.Abs(l.W-120) > 0.1 {
		t.Errorf("justified width %v", l.W)
	}
}

func TestNestedFlexIsFast(t *testing.T) {
	src := reset + `</style>` + strings.Repeat(`<div style="display:flex;flex-direction:column"><div style="display:flex">`, 20) + "x"
	build(t, src)
}

func FuzzLayout(f *testing.F) {
	f.Add(`<div style="display:grid;grid-template-columns:repeat(auto-fit,1fr) [a] 2fr"><p style="grid-column:a/-1">x`)
	f.Add(`<table><td rowspan=0 colspan=3>a<caption>x<tr><td style="float:left">`)
	f.Add(`<span style="position:relative">a<div style="position:absolute;inset:0">b</span><ol reversed><li value=3>x`)
	f.Add(`<p style="float:left;width:120%">x<p style="float:right;clear:both">y<fieldset><legend>q</legend>z`)
	f.Fuzz(func(t *testing.T, s string) {
		build(t, s)
	})
}
