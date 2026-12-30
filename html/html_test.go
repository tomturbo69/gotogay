package html

import "testing"

func body(src string) string { return Parse(src).Body().InnerHTML() }

func TestTreeConstruction(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"<div><nav><ul><li>a</div>b", "<div><nav><ul><li>a</li></ul></nav></div>b"},
		{"<ul><li><ul></li>a</ul>", "<ul><li><ul>a</ul></li></ul>"},
		{"<p>a<p>b", "<p>a</p><p>b</p>"},
		{"<ul><li>a<li>b</ul>c", "<ul><li>a</li><li>b</li></ul>c"},
		{"<b>1<p>2</b>3</p>", "<b>1</b><p><b>2</b>3</p>"},
		{"<p>1<b>2<i>3</b>4</i>5</p>", "<p>1<b>2<i>3</i></b><i>4</i>5</p>"},
		{"<table><td>x<td>y</table>z", "<table><tbody><tr><td>x</td><td>y</td></tr></tbody></table>z"},
		{"<table>oops<tr><td>1</table>", "oops<table><tbody><tr><td>1</td></tr></tbody></table>"},
		{"<table><tr><td><b>1<tr><td>2</table>", "<table><tbody><tr><td><b>1</b></td></tr><tr><td>2</td></tr></tbody></table>"},
		{"a<!-- c -->b", "a<!-- c -->b"},
		{"1 < 2 &amp; &lt;x&gt; &copy; &#65;", "1 &lt; 2 &amp; &lt;x&gt; © A"},
		{`<a href="?a=1&copy=2&amp;b">x</a>`, `<a href="?a=1&amp;copy=2&amp;b">x</a>`},
		{"<select><option>a<option>b</select>", "<select><option>a</option><option>b</option></select>"},
		{"<div><span>a</div>b", "<div><span>a</span></div>b"},
		{"<pre>\nx\n</pre>", "<pre>x\n</pre>"},
		{"<br/><img src=x>", `<br><img src="x">`},
		{"<dl><dt>a<dd>b<dt>c</dl>", "<dl><dt>a</dt><dd>b</dd><dt>c</dt></dl>"},
		{"<svg viewBox='0 0 1 1'><path d='M0'/><g></g></svg>t", `<svg viewBox="0 0 1 1"><path d="M0"></path><g></g></svg>t`},
		{"<textarea><b>&amp;</textarea>", "<textarea>&lt;b&gt;&amp;</textarea>"},
		{"<p>x</div>y", "<p>xy</p>"},
	} {
		if got := body(c.in); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestDocumentStructure(t *testing.T) {
	d := Parse("<!doctype html><title>A &amp; B</title><script>if(a<b){}</script><p>hi")
	if d.Title() != "A & B" || d.Quirks {
		t.Errorf("title %q quirks %v", d.Title(), d.Quirks)
	}
	want := `<html><head><title>A &amp; B</title><script>if(a<b){}</script></head><body><p>hi</p></body></html>`
	if got := d.DocumentElement().OuterHTML(); got != want {
		t.Errorf("got %s", got)
	}
}

func TestDocumentWrite(t *testing.T) {
	d := Parse("")
	d.RemoveChildren()
	p := NewParser(d, "<body>a<script>w</script>b")
	for s := p.Run(); s != nil; s = p.Run() {
		p.Write("<i>1</i>")
		p.Write("2")
	}
	if got := d.Body().InnerHTML(); got != "a<script>w</script><i>1</i>2b" {
		t.Error(got)
	}
}

func TestFragment(t *testing.T) {
	d := Parse("")
	for _, c := range [][3]string{{"div", "<td>x", "x"}, {"tr", "<td>x<td>y", "<td>x</td><td>y</td>"}, {"div", "a<b>c", "a<b>c</b>"}} {
		if got := ParseFragment(d, c[0], c[1]).InnerHTML(); got != c[2] {
			t.Errorf("%v got %s", c, got)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("<b><table><p></b><td><a><a></table>")
	f.Fuzz(func(t *testing.T, s string) { Parse(s).OuterHTML() })
}
