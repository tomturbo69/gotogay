package paint

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/gfx"
	"gotogay/gfx/soft"
	"gotogay/html"
	"gotogay/layout"
	"gotogay/text"
)

var fonts *text.Library
var testImage = func() *gfx.Image {
	p := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			c := color.RGBA{255, 140, 0, 255}
			if (x/8+y/8)%2 == 0 {
				c = color.RGBA{0, 90, 200, 255}
			}
			p.SetRGBA(x, y, c)
		}
	}
	return gfx.NewImage(p)
}()

func render(t testing.TB, src string, w, h int, scale float64) (*image.RGBA, *Frame, *dom.Document) {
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
		if n.Control != nil {
			n.Control.Value = n.Get("value")
			n.Control.Checked = n.Has("checked")
		}
		return true
	})
	vw, vh := float64(w)/scale, float64(h)/scale
	e.Update(sheets, css.Media{W: vw, H: vh, DPR: scale})
	var style func(n *dom.Node, parent *css.Style)
	style = func(n *dom.Node, parent *css.Style) {
		s := e.Compute(n, parent)
		n.Style = s
		for c := n.FirstElement(); c != nil; c = c.NextElement() {
			style(c, s)
		}
	}
	style(doc.DocumentElement(), nil)
	tree := layout.Build(doc, layout.Env{Fonts: fonts, ViewW: vw, ViewH: vh,
		Image:    func(u string) (float64, float64, bool, bool) { return 32, 32, true, false },
		ImageURL: func(n *dom.Node) string { return n.Get("src") }})
	tree.Layout()
	p := &Painter{Atlas: gfx.NewAtlas(), Fonts: fonts, Image: func(string) *gfx.Image { return testImage }}
	f := &Frame{}
	p.Paint(f, tree, Options{Scale: scale, W: w, H: h})
	r := &soft.Renderer{}
	if err := r.Render(&f.List, p.Atlas, w, h); err != nil {
		t.Fatal(err)
	}
	return r.Image, f, doc
}

const base = "<!doctype html><style>*{margin:0}body{background:#fff}</style>"

func TestPixels(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      map[[2]int]string
	}{
		{"background", `<div style="width:50px;height:50px;background:#f00">`, map[[2]int]string{{0, 0}: "ff0000", {49, 49}: "ff0000", {50, 10}: "ffffff"}},
		{"canvas", `<style>body{background:#0f0}</style>`, map[[2]int]string{{190, 190}: "00ff00"}},
		{"border", `<div style="width:40px;height:40px;border:5px solid #00f;background:#ff0">`, map[[2]int]string{{2, 2}: "0000ff", {5, 5}: "ffff00", {47, 20}: "0000ff"}},
		{"sides", `<div style="width:0;height:0;border:20px solid;border-color:#f00 #0f0 #00f #ff0">`, map[[2]int]string{{20, 3}: "ff0000", {36, 20}: "00ff00", {20, 36}: "0000ff", {3, 20}: "ffff00"}},
		{"clip", `<div style="position:absolute;clip:rect(0 0 0 0);width:60px;height:60px;background:#f00"></div><div style="clip-path:inset(10px 50% 0 0);width:60px;height:60px;background:#00f">`,
			map[[2]int]string{{5, 5}: "ffffff", {15, 15}: "0000ff", {40, 15}: "ffffff"}},
		{"radius", `<div style="width:60px;height:60px;border-radius:50%;background:#f00">`, map[[2]int]string{{2, 2}: "ffffff", {30, 30}: "ff0000", {30, 1}: "ff0000"}},
		{"zindex", `<div style="position:absolute;z-index:2;width:50px;height:50px;background:#f00"></div><div style="position:absolute;z-index:1;width:60px;height:60px;background:#00f"></div>`,
			map[[2]int]string{{10, 10}: "ff0000", {55, 55}: "0000ff"}},
		{"negative z", `<div style="position:relative;z-index:0"><div style="position:absolute;z-index:-1;width:50px;height:50px;background:#f00"></div><div style="width:20px;height:20px;background:#00f"></div></div>`,
			map[[2]int]string{{10, 10}: "0000ff", {30, 30}: "ff0000"}},
		{"opacity", `<div style="opacity:.5;width:50px;height:50px;background:#000"><div style="width:20px;height:20px;background:#000"></div></div>`, map[[2]int]string{{10, 10}: "7f7f7f", {40, 40}: "7f7f7f"}},
		{"clip", `<div style="overflow:hidden;width:30px;height:30px"><div style="width:100px;height:100px;background:#f00"></div></div>`, map[[2]int]string{{29, 29}: "ff0000", {31, 10}: "ffffff", {10, 31}: "ffffff"}},
		{"round clip", `<div style="overflow:hidden;border-radius:30px;width:60px;height:60px"><div style="width:100px;height:100px;background:#f00"></div></div>`, map[[2]int]string{{2, 2}: "ffffff", {30, 30}: "ff0000"}},
		{"rotate", `<div style="width:40px;height:40px;margin:20px;background:#f00;transform:rotate(45deg)">`, map[[2]int]string{{40, 40}: "ff0000", {22, 22}: "ffffff", {40, 14}: "ff0000"}},
		{"translate", `<div style="width:40px;height:40px;background:#f00;transform:translate(50px,50%)">`, map[[2]int]string{{40, 40}: "ffffff", {60, 40}: "ff0000", {60, 61}: "ffffff"}},
		{"gradient", `<div style="width:100px;height:20px;background:linear-gradient(90deg,#000,#fff)">`, map[[2]int]string{{50, 10}: "808080"}},
		{"hard stops", `<div style="width:100px;height:20px;background:linear-gradient(90deg,#f00 50%,#00f 50%)">`, map[[2]int]string{{47, 10}: "ff0000", {52, 10}: "0000ff"}},
		{"repeating", `<div style="width:100px;height:20px;background:repeating-linear-gradient(90deg,#f00 0 10px,#00f 10px 20px)">`, map[[2]int]string{{5, 10}: "ff0000", {15, 10}: "0000ff", {45, 5}: "ff0000", {95, 5}: "0000ff"}},
		{"grid gradient", `<div style="width:100px;height:100px;background:linear-gradient(#f00 1px,transparent 1px) 0 0/20px 20px">`, map[[2]int]string{{5, 0}: "ff0000", {5, 20}: "ff0000", {5, 10}: "ffffff"}},
		{"image", `<img src=x width=64 height=64>`, map[[2]int]string{{8, 8}: "005ac8", {24, 8}: "ff8c00"}},
		{"bg image", `<div style="width:100px;height:100px;background:url(x) no-repeat 50% 50%">`, map[[2]int]string{{36, 36}: "005ac8", {10, 10}: "ffffff"}},
		{"bg repeat", `<div style="width:100px;height:100px;background:url(x)">`, map[[2]int]string{{36, 36}: "005ac8", {44, 36}: "ff8c00"}},
		{"shadow", `<div style="margin:20px;width:40px;height:40px;box-shadow:10px 10px 0 #f00">`, map[[2]int]string{{65, 65}: "ff0000", {40, 40}: "ffffff"}},
		{"inset", `<div style="width:40px;height:40px;box-shadow:inset 5px 0 0 #f00">`, map[[2]int]string{{2, 20}: "ff0000", {20, 20}: "ffffff"}},
		{"hidden", `<div style="visibility:hidden;width:40px;height:40px;background:#f00">`, map[[2]int]string{{20, 20}: "ffffff"}},
		{"fieldset", `<fieldset style="border:2px solid #f00;width:100px;padding:0"><legend style="margin-left:20px;width:30px;height:20px;padding:0"></legend></fieldset>`, map[[2]int]string{{10, 9}: "ff0000", {35, 9}: "ffffff"}},
		{"outline", `<div style="margin:20px;width:20px;height:20px;outline:3px solid #f00;outline-offset:2px">`, map[[2]int]string{{16, 30}: "ff0000", {19, 30}: "ffffff"}},
		{"checkbox", `<input type=checkbox checked style="margin:0;width:20px;height:20px;accent-color:#f00">`, map[[2]int]string{{10, 3}: "ff0000"}},
	} {
		im, _, _ := render(t, base+c.src, 200, 200, 1)
		for at, want := range c.want {
			p := im.RGBAAt(at[0], at[1])
			got := fmt.Sprintf("%02x%02x%02x", p.R, p.G, p.B)
			if !near(got, want) {
				t.Errorf("%s: pixel %v = %s, want %s", c.name, at, got, want)
			}
		}
	}
}

func near(a, b string) bool {
	var x, y [3]int
	fmt.Sscanf(a, "%02x%02x%02x", &x[0], &x[1], &x[2])
	fmt.Sscanf(b, "%02x%02x%02x", &y[0], &y[1], &y[2])
	for i := range x {
		if d := x[i] - y[i]; d > 3 || d < -3 {
			return false
		}
	}
	return true
}

func TestHit(t *testing.T) {
	_, f, _ := render(t, base+`<div id=a style="width:50px;height:50px"></div>
<div id=b style="position:absolute;left:10px;top:10px;width:20px;height:20px;transform:translate(100px,0)"></div>
<div id=c style="position:absolute;left:0;top:0;width:50px;height:20px;pointer-events:none"></div>
<div style="position:absolute;top:80px;height:20px;width:100px;overflow:hidden"><p id=d style="height:60px">hello <a id=e href=#>there</a></div>`, 200, 200, 1)
	for at, want := range map[[2]float64]string{{5, 5}: "a", {15, 15}: "a", {115, 15}: "b", {90, 90}: "d", {48, 88}: "e", {10, 120}: ""} {
		h := f.HitTest(at[0], at[1])
		if h == nil {
			t.Fatal("no hit")
		}
		if h.Node.ID() != want {
			t.Errorf("%v: hit %s#%s, want %q", at, h.Node.Tag, h.Node.ID(), want)
		}
	}
}

const demo = `<!doctype html><style>
body{font-family:sans-serif;margin:20px;background:linear-gradient(#eef,#fff)}
.c{display:flex;gap:14px;margin:12px 0}
.c>div{flex:1;padding:14px;border-radius:12px;background:#fff;box-shadow:0 4px 14px rgba(0,0,40,.18)}
.t{background:linear-gradient(90deg,#e0218a,#5b2be0);background-clip:text;-webkit-background-clip:text;color:transparent;font-size:34px;font-weight:bold}
td,th{border:1px solid #999;padding:4px 8px}table{border-collapse:collapse}
</style><h1 class=t>Rendering engine</h1><p>Text with <b>bold</b>, <i>italic</i>, <u>underline</u>, <s>strike</s>, <code>code</code>, <a href=#>a link</a> and <span style="text-decoration:underline wavy red">wavy</span> <span style="text-shadow:2px 2px 3px #06c">shadow</span> <span style="border:1px solid green;background:#dfd;border-radius:4px;padding:0 4px">inline box</span> 😀 日本語</p>
<div class=c><div><h3 style="margin:0">Card one</h3>Some text that wraps over several lines in the card.</div><div style="border:3px dashed #38c">Dashed</div><div style="border:4px dotted #c33">Dotted</div><div style="border:6px double #393">Double</div></div>
<div class=c><div><ul style="margin:0"><li>Disc<li>Two<ul><li>Circle</ul></ul><ol style="margin:0"><li>One<li>Two</ol></div>
<div><input value="text value"> <input placeholder=placeholder><br><input type=checkbox checked> <input type=checkbox> <input type=radio checked> <input type=radio> <input type=range><br><button>Button</button> <select><option>Choice</select> <progress value=.6></progress><br><textarea>area</textarea></div>
<div><table><tr><th>A<th>B<tr><td>1<td>2</table></div></div>
<div class=c><div style="height:70px;background:radial-gradient(circle,#fc3,#e33)"></div><div style="height:70px;background:conic-gradient(red,yellow,lime,aqua,blue,magenta,red)"></div><div style="height:70px;overflow:auto">scroll<br>scroll<br>scroll<br>scroll<br>scroll<br>scroll<br>scroll</div><div style="transform:rotate(-6deg) scale(.9);height:70px">Rotated text</div><img src=x style="border-radius:50%;width:98px;height:98px"></div>`

func TestDemo(t *testing.T) {
	im, _, _ := render(t, demo, 1200, 900, 1.25)
	if out := os.Getenv("PAINT_PNG"); out != "" {
		w, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		png.Encode(w, im)
	}
}

func BenchmarkSoft(b *testing.B) {
	_, f, _ := render(b, demo, 1200, 900, 1.25)
	_ = f
	p := &Painter{Atlas: gfx.NewAtlas()}
	r := &soft.Renderer{}
	for b.Loop() {
		r.Render(&f.List, p.Atlas, 1200, 900)
	}
}
