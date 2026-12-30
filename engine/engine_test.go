package engine

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gotogay/gfx/soft"
	"gotogay/platform"
)

// site serves pages by path.
type site map[string]string

func (s site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, ok := s[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if d := r.URL.Query().Get("delay"); d != "" {
		t, _ := time.ParseDuration(d)
		time.Sleep(t)
	}
	switch {
	case strings.HasSuffix(r.URL.Path, ".css"):
		w.Header().Set("Content-Type", "text/css")
	case strings.HasSuffix(r.URL.Path, ".js"):
		w.Header().Set("Content-Type", "text/javascript")
	case strings.HasSuffix(r.URL.Path, ".png"):
		w.Header().Set("Content-Type", "image/png")
	case strings.HasSuffix(r.URL.Path, ".json"):
		w.Header().Set("Content-Type", "application/json")
	default:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	fmt.Fprint(w, b)
}

func pngOf(w, h int, c color.Color) string {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		m.Set(i%w, i/w, c)
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	return b.String()
}

type tester struct {
	*View
	t   *testing.T
	log []string
}

func newTester(t *testing.T) *tester {
	t.Helper()
	v, err := NewView(Options{W: 800, H: 600, Headless: true, Scale: 1, EngineMenus: true})
	if err != nil {
		t.Fatal(err)
	}
	x := &tester{View: v, t: t}
	v.OnLog = func(level, msg string) { x.log = append(x.log, level+": "+msg) }
	t.Cleanup(v.Close)
	return x
}

// serve opens "/" of a site.
func serve(t *testing.T, h http.Handler) (*tester, *httptest.Server) {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	x := newTester(t)
	x.Open(s.URL + "/")
	x.settle()
	return x, s
}

func page(t *testing.T, html string) *tester {
	t.Helper()
	x, _ := serve(t, site{"/": "<!DOCTYPE html>" + html})
	return x
}

func (x *tester) settle() {
	x.t.Helper()
	if err := x.Settle(20*time.Millisecond, 10*time.Second); err != nil {
		x.t.Fatal(err, x.log)
	}
}

// spin keeps the page running for a while.
func (x *tester) spin(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); {
		x.step()
		time.Sleep(2 * time.Millisecond)
	}
}

func (x *tester) until(cond string) {
	x.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		x.step()
		if s, _ := x.Eval(cond); s == "true" {
			return
		}
	}
	state, _ := x.Eval("typeof res == 'object' ? JSON.stringify(res) : typeof log == 'object' ? log.join() : ''")
	x.t.Fatalf("timed out waiting for %s; state %s; log %q", cond, state, x.log)
}

// run executes a script that has to succeed.
func (x *tester) run(src string) {
	x.t.Helper()
	if _, err := x.Eval(src); err != nil {
		x.t.Errorf("%s: %v", src, err)
	}
}

func (x *tester) want(src, want string) {
	x.t.Helper()
	got, err := x.Eval("String(" + src + ")")
	if err != nil {
		x.t.Errorf("%s: %v", src, err)
	} else if got = strings.Trim(got, "'\""); got != want {
		x.t.Errorf("%s = %q, want %q (log %q)", src, got, want, x.log)
	}
}

func (x *tester) center(sel string) (float64, float64) {
	x.t.Helper()
	s, err := x.Eval(fmt.Sprintf("{ const r = document.querySelector(%q).getBoundingClientRect(); `${r.x + r.width / 2} ${r.y + r.height / 2}` }", sel))
	if err != nil {
		x.t.Fatal(err)
	}
	var a, b float64
	fmt.Sscanf(strings.Trim(s, "'\""), "%g %g", &a, &b)
	return a, b
}

func (x *tester) clickAt(a, b float64) {
	for _, k := range []platform.Kind{platform.MouseMove, platform.MouseDown, platform.MouseUp} {
		x.Send(platform.Event{Kind: k, X: a, Y: b})
		x.step()
	}
}

func (x *tester) click(sel string) { x.t.Helper(); x.clickAt(x.center(sel)) }

func (x *tester) key(k string, m platform.Mods) {
	e := platform.Event{Kind: platform.KeyDown, Key: k, Mods: m}
	if len([]rune(k)) == 1 && !m.Ctrl && !m.Alt {
		e.Text = k
	}
	x.Send(e)
	e.Kind, e.Text = platform.KeyUp, ""
	x.Send(e)
	x.step()
}

func (x *tester) typeText(s string) {
	for _, r := range s {
		x.key(string(r), platform.Mods{})
	}
}

func (x *tester) pixel(px, py int, want color.RGBA) {
	x.t.Helper()
	got := x.Screenshot().RGBAAt(px, py)
	d := func(a, b uint8) bool { return int(a)-int(b) > 3 || int(b)-int(a) > 3 }
	if d(got.R, want.R) || d(got.G, want.G) || d(got.B, want.B) {
		x.t.Errorf("pixel %d,%d = %v, want %v", px, py, got, want)
	}
}

// TestAPI runs expressions in one page; each line is "expression => text".
func TestAPI(t *testing.T) {
	t.Parallel()
	x := page(t, `<title> A  title </title><style>
#box { width: 100px; height: 50px; padding: 10px; border: 5px solid; margin: 7px; color: rgb(1, 2, 3) } .hid { display: none }</style>
<body style="margin: 0"><div id=box class="a b" data-foo-bar=1>text<b>bold</b></div><p class=hid id=p>x</p>
<form id=f><input name=a value=1><input type=checkbox name=c checked><select name=s><option value=x>X<option selected>Y</select><textarea name=t>hi</textarea><button name=b>go</button></form>
<ul id=l><li>1<li>2<li>3</ul><table id=tb><tr><td>1<td>2</table><img id=im><a id=a href="x/y?q=1#h">link</a>`)
	for _, l := range strings.Split(strings.TrimSpace(`
document.title => A title
document.nodeType + document.body.nodeName => 9BODY
document.compatMode => CSS1Compat
box.className + box.classList.length => a b2
document.getElementById('box').dataset.fooBar => 1
document.querySelectorAll('li:nth-child(odd)').length => 2
document.querySelector('nope') => null
l.children[1].textContent => 2
l.children[1].nextElementSibling.previousElementSibling === l.children[1] => true
l.childElementCount => 3
box.firstChild.data => text
box.innerHTML => text<b>bold</b>
box.lastElementChild.outerHTML => <b>bold</b>
box.offsetWidth + 'x' + box.offsetHeight => 130x80
box.clientWidth + 'x' + box.clientHeight => 120x70
box.getBoundingClientRect().left + ' ' + box.getBoundingClientRect().top => 7 7
getComputedStyle(box).color => rgb(1, 2, 3)
getComputedStyle(box).width => 100px
getComputedStyle(box).getPropertyValue('margin-left') => 7px
getComputedStyle(p).display => none
p.offsetWidth => 0
p.offsetParent => null
box.matches('.a.b') && !box.matches('p') => true
box.lastChild.closest('div').id => box
box.contains(box.lastChild) => true
document.elementFromPoint(20, 30).id => box
(box.style.color = 'red', getComputedStyle(box).color) => rgb(255, 0, 0)
(box.style.setProperty('--x', '5px'), box.style.width = 'var(--x)', getComputedStyle(box).width) => 5px
(box.style.cssText = 'width: 10px', box.getAttribute('style')) => width: 10px
(box.removeAttribute('style'), box.hasAttribute('style')) => false
(box.classList.toggle('z'), box.classList.contains('z') + ' ' + box.classList) => true a b z
(() => { const d = document.createElement('div'); d.append('a', document.createElement('i'), 'b'); return d.innerHTML })() => a<i></i>b
(() => { const d = document.createElement('div'); d.innerHTML = '<p>1</p>'; d.firstChild.before('x'); d.firstChild.replaceWith('y', 'z'); d.lastChild.remove(); return d.innerHTML })() => yz
(() => { const d = document.createElement('div'); d.insertAdjacentHTML('beforeend', '<i>1</i><b>2</b>'); d.insertBefore(d.lastChild, d.firstChild); return d.innerHTML })() => <b>2</b><i>1</i>
(() => { const f = document.createDocumentFragment(); f.append('a'); const d = document.createElement('p'); d.appendChild(f); return d.cloneNode(true).outerHTML })() => <p>a</p>
(() => { const t = document.createElement('template'); t.innerHTML = '<td>x</td>'; return t.content.firstChild.tagName })() => TD
box instanceof HTMLDivElement && box instanceof HTMLElement && box instanceof Element && box instanceof Node => true
Object.prototype.toString.call(box) => [object HTMLDivElement]
f.elements.length + f.elements.a.value => 51
[...new FormData(f)].join('|') => a,1|c,on|s,Y|t,hi
new URLSearchParams(new FormData(f)).toString() => a=1&c=on&s=Y&t=hi
f.s.selectedIndex + f.s.options[0].value => 1x
(f.s.value = 'x', f.s.selectedIndex) => 0
f.t.value + f.c.checked => hitrue
tb.rows[0].cells.length => 2
a.pathname + a.search + a.hash => /x/y?q=1#h
new URL('../b?x=1', 'http://h.com/a/c/d').href => http://h.com/a/b?x=1
new URL('http://u:p@h.com:81/x').host => h.com:81
location.protocol + location.pathname => http:/
(localStorage.setItem('k', 'v'), localStorage.k + localStorage.length) => v1
(document.cookie = 'a=b; path=/', document.cookie) => a=b
JSON.stringify(structuredClone({ a: [1, new Date(0)], m: null })) => {"a":[1,"1970-01-01T00:00:00.000Z"],"m":null}
btoa('hi') + atob('aGk=') => aGk=hi
new TextDecoder().decode(new TextEncoder().encode('é')) => é
typeof performance.now() => number
matchMedia('(min-width: 500px)').matches => true
matchMedia('(max-width: 500px)').matches => false
innerWidth + 'x' + innerHeight => 800x600
window === self && window === globalThis && window.window === window => true
typeof navigator.userAgent => string
getSelection() === null || typeof getSelection() => object
(() => { try { box.appendChild(document.documentElement) } catch (e) { return e.name } })() => HierarchyRequestError
(() => { try { document.querySelector('[') } catch (e) { return e.name } })() => SyntaxError
[...document.querySelectorAll('li')].map(e => e.textContent.trim()).join() => 1,2,3
im.complete => true
CSS.supports('display', 'grid') => true
`), "\n") {
		src, want, _ := strings.Cut(l, " => ")
		if strings.Contains(src, " => ") || strings.Count(l, " => ") > 1 {
			i := strings.LastIndex(l, " => ")
			src, want = l[:i], l[i+4:]
		}
		x.want(src, want)
	}
}

func TestEvents(t *testing.T) {
	t.Parallel()
	x := page(t, `<div id=o><button id=b>x</button></div><a id=a href="#t">a</a><input id=c type=checkbox><label id=lb for=c>label</label><script>
log = []; const rec = n => e => log.push(n + e.eventPhase);
o.addEventListener('click', rec('oc'), true); o.addEventListener('click', rec('ob')); b.onclick = rec('b');
document.addEventListener('click', e => log.push('d' + e.target.id));
c.addEventListener('change', () => log.push('change' + c.checked));
</script>`)
	x.click("#b")
	x.want("log.join()", "oc1,b2,ob3,db")
	x.run("log.length = 0; o.addEventListener('click', e => e.stopPropagation(), {once: true, capture: true})")
	x.click("#b")
	x.want("log.join()", "oc1")
	x.run("log = []; b.dispatchEvent(new CustomEvent('foo', {detail: 5})); b.addEventListener('foo', e => log.push(e.detail, e.isTrusted)); b.dispatchEvent(new CustomEvent('foo', {detail: 5}))")
	x.want("log.join()", "5,false")
	x.run("log = []")
	x.click("#lb")
	x.want("log.join()", "dlb,dc,changetrue")
	x.run("c.addEventListener('click', e => e.preventDefault())")
	x.click("#c")
	x.want("c.checked", "true")
	x.click("#a")
	x.want("location.hash", "#t")
	// An error in one listener does not affect others and reaches onerror.
	x.run("log = []; onerror = m => { log.push(m); return true }; b.addEventListener('bar', () => { throw new Error('oops') }); b.addEventListener('bar', () => log.push('next')); b.dispatchEvent(new Event('bar'))")
	x.want("log.length + log[1]", "2next")
	// Pointer enter and leave do not bubble.
	x.run("log = []; for (const t of ['mouseenter', 'mouseleave', 'mouseover', 'mousedown', 'pointerdown']) o.addEventListener(t, e => log.push(t + ':' + e.target.id))")
	x.Send(platform.Event{Kind: platform.MouseMove, X: 700, Y: 500})
	x.click("#b")
	x.Send(platform.Event{Kind: platform.MouseMove, X: 700, Y: 500})
	x.want("log.join()", "mouseover:b,mouseenter:o,pointerdown:b,mousedown:b,oc1,b2,ob3,db,mouseleave:o")
}

func TestTiming(t *testing.T) {
	t.Parallel()
	x := page(t, `<div id=d></div><script>log = [];
setTimeout(() => log.push('t0'), 0); setTimeout(() => log.push('t30'), 30); const c = setTimeout(() => log.push('never'), 5); clearTimeout(c);
queueMicrotask(() => log.push('m')); Promise.resolve().then(() => log.push('p')); log.push('s');
let n = 0; const i = setInterval(() => { if (++n == 3) { clearInterval(i); log.push('i3') } }, 2);
raf = 0; requestAnimationFrame(function f() { if (++raf < 3) requestAnimationFrame(f) });
new MutationObserver(l => log.push('mo' + l.length + l[0].type)).observe(d, {childList: true, attributes: true}); d.append('x'); d.title = 'e';
ro = 0; new ResizeObserver(e => ro = e[0].contentRect.width).observe(d);
io = ''; new IntersectionObserver(e => io += e[0].isIntersecting).observe(d);
(async () => { await new Promise(r => setTimeout(r, 1)); done = true })();
document.addEventListener('DOMContentLoaded', () => log.push('dcl' + document.readyState)); addEventListener('load', () => log.push('load' + document.readyState));
</script>`)
	x.until("log.includes('t30') && log.includes('i3') && raf == 3 && done && ro > 0 && io != ''")
	s, _ := x.Eval("log.join()")
	if !strings.Contains(s, "s,m,p,mo2childList") || strings.Contains(s, "never") || !strings.Contains(s, "dclinteractive") || !strings.Contains(s, "loadcomplete") {
		t.Error(s)
	}
	x.want("ro + io", "784true")
}

func TestLoading(t *testing.T) {
	t.Parallel()
	x, _ := serve(t, site{
		"/": `<!DOCTYPE html><script>log = []</script><link rel=stylesheet href="s.css?delay=50ms"><script>log.push('inline ' + getComputedStyle(document.documentElement).color)</script>
<script src="d.js" defer></script><script src="a.js?delay=30ms"></script><script>log.push('after a ' + !!document.getElementById('x'))</script><p id=x>x</p>
<img src=i.png id=i onload="log.push('img ' + i.naturalWidth)"><img src=missing.png onerror="log.push('err')"><script>document.write('<b id=w>w</b>'); log.push(document.getElementById('w').textContent)
const s = document.createElement('script'); s.src = 'e.js'; s.onload = () => log.push('dyn'); document.head.append(s)</script><script src=nope.js onerror="log.push('noscript')"></script>`,
		"/s.css": `@import "t.css"; html { color: rgb(9, 8, 7) }`, "/t.css": "p { width: 33px }",
		"/a.js": "log.push('a ' + document.currentScript.src.includes('a.js'))", "/d.js": "log.push('defer ' + document.readyState)", "/e.js": "log.push('e')",
		"/i.png": pngOf(5, 4, color.RGBA{255, 0, 0, 255}),
	})
	s, _ := x.Eval("log.join()")
	for _, w := range []string{"inline rgb(9, 8, 7),a true,after a false,w", "defer interactive", "img 5", "err", "e,dyn", "noscript"} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q in %s; %q", w, s, x.log)
		}
	}
	x.want("x.clientWidth + 'x' + i.width + 'x' + i.height", "33x5x4")
}

func TestFetch(t *testing.T) {
	t.Parallel()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Headers", "x-ok")
		}
		fmt.Fprint(w, "secret")
	}))
	defer other.Close()
	m := http.NewServeMux()
	m.Handle("/", site{"/": "<p>", "/j.json": `{"a":[1,2]}`})
	m.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		b := new(bytes.Buffer)
		b.ReadFrom(r.Body)
		w.Header().Set("X-Method", r.Method)
		w.WriteHeader(201)
		fmt.Fprintf(w, "%s %s %s", r.Header.Get("Content-Type"), r.Header.Get("X-A"), b)
	})
	x, _ := serve(t, m)
	x.run(`res = {}; const O = '` + other.URL + `'; (async () => {
res.json = JSON.stringify(await (await fetch('j.json')).json());
const r = await fetch('/echo', { method: 'POST', headers: { 'X-A': 'b' }, body: 'hi' }); res.echo = r.status + r.headers.get('x-method') + r.ok + await r.text();
res.form = await (await fetch('/echo', { method: 'POST', body: new URLSearchParams({ q: 'ä b' }) })).text();
res.missing = (await fetch('/zip')).status;
res.cors = await fetch(O + '/closed').catch(e => e.name);
res.open = await (await fetch(O + '/open')).text();
res.pre = await (await fetch(O + '/open', { headers: { 'x-ok': '1' } })).text();
res.pre2 = await fetch(O + '/open', { headers: { 'x-bad': '1' } }).catch(e => e.name);
const c = new AbortController(); const p = fetch('/j.json', { signal: c.signal }).catch(e => e.name); c.abort(); res.abort = await p;
res.xhr = await new Promise(d => { const q = new XMLHttpRequest(); q.open('GET', 'j.json'); q.responseType = 'json'; q.onload = () => d(q.status + ' ' + q.response.a.length); q.send() });
res.file = await fetch('file:///etc/passwd').catch(e => e.name);
res.done = true })().catch(e => res.fail = String(e))`)
	x.until("res.done || res.fail")
	for k, w := range map[string]string{"fail": "undefined", "json": `{"a":[1,2]}`, "echo": "201POSTtruetext/plain;charset=UTF-8 b hi", "form": "application/x-www-form-urlencoded;charset=UTF-8  q=%C3%A4+b", "missing": "404",
		"cors": "TypeError", "open": "secret", "pre": "secret", "pre2": "TypeError", "abort": "AbortError", "xhr": "200 2", "file": "TypeError"} {
		x.want("res."+k, w)
	}
}

func TestEditing(t *testing.T) {
	t.Parallel()
	x := page(t, `<input id=i value="one two"><textarea id=a rows=4>l1
l2</textarea><input id=r readonly value=ro><input id=m maxlength=3><script>ev = []; for (const t of ['input', 'change', 'focus', 'blur']) i.addEventListener(t, () => ev.push(t))</script>`)
	x.click("#i")
	ctrl, shift := platform.Mods{Ctrl: true}, platform.Mods{Shift: true}
	x.want("document.activeElement.id", "i")
	x.key("End", platform.Mods{})
	x.typeText("é!")
	x.want("i.value", "one twoé!")
	x.key("Backspace", platform.Mods{})
	x.key("Backspace", ctrl)
	x.want("i.value + '|'", "one |")
	x.key("z", ctrl)
	x.want("i.value", "one twoé")
	x.key("Home", platform.Mods{})
	x.key("ArrowRight", shift)
	x.key("ArrowRight", shift)
	x.typeText("X")
	x.want("i.value + i.selectionStart", "Xe twoé1")
	x.key("a", ctrl)
	x.typeText("n")
	x.want("i.value", "n")
	x.key("Tab", platform.Mods{})
	x.want("document.activeElement.id + ev[0] + ev.at(-2) + ev.at(-1)", "afocuschangeblur")
	x.run("a.setSelectionRange(0, 0)")
	x.key("ArrowDown", platform.Mods{})
	x.typeText("-")
	x.key("Enter", platform.Mods{})
	x.want("JSON.stringify(a.value)", `l1\n-\nl2`)
	x.click("#r")
	x.typeText("no")
	x.want("r.value", "ro")
	x.click("#m")
	x.typeText("abcd")
	x.want("m.value", "abc")
	x.key("Tab", shift)
	x.want("document.activeElement.id", "r")
	x.run("i.addEventListener('keydown', e => e.preventDefault()); i.focus()")
	x.typeText("q")
	x.want("i.value", "n")
}

func TestControls(t *testing.T) {
	t.Parallel()
	x := page(t, `<input type=radio name=g id=r1 checked><input type=radio name=g id=r2><input type=range id=n value=50 style="width:216px"><select id=s><option>a<option>b<option disabled>c<option>d</select>
<details id=d><summary id=sm>s</summary>body</details><button id=dis disabled>x</button><script>ch = []; onchange = e => ch.push(e.target.id); dis.onclick = () => ch.push('bad')</script>`)
	x.click("#r2")
	x.want("r1.checked + ' ' + r2.checked", "false true")
	x.key("ArrowLeft", platform.Mods{})
	x.want("r1.checked", "true")
	x.click("#n")
	x.key("ArrowRight", platform.Mods{})
	x.want("n.value", "51")
	a, b := x.center("#n")
	x.Send(platform.Event{Kind: platform.MouseMove, X: a, Y: b})
	x.Send(platform.Event{Kind: platform.MouseDown, X: a, Y: b})
	x.Send(platform.Event{Kind: platform.MouseMove, X: a + 1000, Y: b})
	x.Send(platform.Event{Kind: platform.MouseUp, X: a + 1000, Y: b})
	x.want("n.value", "100")
	x.click("#s")
	if x.page.popup == nil {
		t.Fatal("no popup")
	}
	r := x.page.popup.R
	x.clickAt(r.X+10, r.Y+22*3+10)
	x.want("s.value", "d")
	x.key("ArrowUp", platform.Mods{})
	x.want("s.value", "b")
	x.click("#sm")
	x.want("d.open", "true")
	x.click("#dis")
	x.want("ch.join()", "r2,r1,n,n,s,s")
}

func TestForms(t *testing.T) {
	t.Parallel()
	m := http.NewServeMux()
	m.Handle("/", site{"/": `<form action=/r><input name=q id=q required><input type=email name=e id=e><input type=hidden name=h value="1&2"><button name=b value=v id=go>go</button></form><form method=post action=/r id=p><input name=x value=ü><input type=submit id=ps></form>`})
	m.HandleFunc("/r", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		fmt.Fprintf(w, "<p id=o>%s %s</p>", r.Method, r.Form.Encode())
	})
	x, _ := serve(t, m)
	x.click("#go")
	x.want("location.pathname + document.activeElement.id", "/q")
	x.typeText("a b")
	x.run("e.value = 'bad'")
	x.key("Enter", platform.Mods{})
	x.want("document.activeElement.id + e.validity.valid", "efalse")
	x.run("e.value = 'a@b.c'")
	x.key("Enter", platform.Mods{})
	x.until("location.pathname == '/r' && document.readyState == 'complete'")
	x.want("o.textContent", "GET b=v&e=a%40b.c&h=1%262&q=a+b")
	x.Go(-1)
	x.until("location.pathname == '/' && document.readyState == 'complete'")
	x.click("#ps")
	x.until("location.pathname == '/r' && document.readyState == 'complete'")
	x.want("o.textContent", "POST x=%C3%BC")
}

func TestHistory(t *testing.T) {
	t.Parallel()
	x, s := serve(t, site{"/": `<div style="height: 3000px"><a id=l href="/two">two</a></div><p id=t>t</p><script>log = []; onpopstate = e => log.push(JSON.stringify(e.state)); onhashchange = e => log.push(new URL(e.newURL).hash)</script>`, "/two": "<title>two</title>"})
	x.run("history.pushState({a: 1}, '', '/x?y'); history.replaceState({a: 2}, '')")
	x.want("location.pathname + location.search + history.state.a + history.length", "/x?y22")
	x.run("history.back()")
	x.until("log.length == 1")
	x.want("location.pathname + log", "/null")
	x.run("location.hash = 't'")
	x.until("log.length == 2 && scrollY > 2000")
	x.run("history.back()")
	x.until("log.length == 4 && scrollY == 0")
	x.want("log.join()", "null,#t,null,")
	x.run("scrollTo(0, 100)")
	x.run("document.querySelector('#l').click()")
	x.until("document.title == 'two'")
	x.Go(-1)
	x.until("location.href == '" + s.URL + "/' && document.readyState == 'complete' && scrollY == 100")
	x.Reload()
	x.settle()
	x.want("scrollY", "100")
	x.Open(s.URL + "/none")
	x.until("location.pathname == '/none'")
	x.Open("http://127.0.0.1:1/")
	x.until("document.body.textContent.includes('could not be loaded')")
}

func TestScrolling(t *testing.T) {
	t.Parallel()
	x := page(t, `<body style="margin:0;height:2000px"><div id=s style="width:200px;height:100px;overflow:auto"><div style="height:250px">x</div></div><script>n = 0; s.onscroll = () => n++; m = 0; onscroll = () => m++</script>`)
	w := func(dy float64) { x.Send(platform.Event{Kind: platform.Wheel, X: 50, Y: 50, DY: dy}); x.step() }
	w(1)
	x.want("s.scrollTop + ' ' + scrollY", "100 0")
	w(1)
	x.want("s.scrollTop + ' ' + s.scrollHeight", "150 250")
	w(1)
	x.want("s.scrollTop + ' ' + scrollY", "150 100")
	x.spin(40 * time.Millisecond)
	x.want("n > 0 && m > 0", "true")
	x.run("scrollTo(0, 0)")
	x.key("PageDown", platform.Mods{})
	x.want("scrollY", "540")
	x.key("End", platform.Mods{})
	x.want("scrollY", "1400")
	// Dragging the thumb of the page's scroll bar to the top.
	x.spin(40 * time.Millisecond)
	for _, e := range []platform.Event{{Kind: platform.MouseDown, X: 797, Y: 590}, {Kind: platform.MouseMove, X: 797, Y: 0}, {Kind: platform.MouseUp, X: 797, Y: 0}} {
		x.Send(e)
	}
	x.want("scrollY", "0")
}

func TestAnimation(t *testing.T) {
	t.Parallel()
	x := page(t, `<body style="margin:0"><style>#a { width: 50px; height: 50px; background: red; transition: width .1s linear, background-color .1s } #a.b { width: 150px; background: rgb(0,0,255) }
@keyframes k { from { transform: translateX(0) } to { transform: translateX(100px) } } #k { width: 10px; height: 10px; background: lime; animation: k .1s linear forwards }
#a:hover { height: 80px }</style><div id=a></div><div id=k></div><script>ev = []; for (const t of ['transitionend', 'animationstart', 'animationend']) addEventListener(t, e => ev.push(t + (e.propertyName || e.animationName)))</script>`)
	x.run("a.className = 'b'; a.offsetWidth")
	x.spin(40 * time.Millisecond)
	x.want("a.offsetWidth > 50 && a.offsetWidth < 150", "true")
	x.until("ev.includes('transitionendwidth') && ev.includes('transitionendbackground-color') && ev.includes('animationendk')")
	x.spin(20 * time.Millisecond)
	x.want("a.offsetWidth + ' ' + k.getBoundingClientRect().x", "150 100")
	x.pixel(120, 20, color.RGBA{0, 0, 255, 255})
	x.pixel(105, 55, color.RGBA{0, 255, 0, 255})
	x.Send(platform.Event{Kind: platform.MouseMove, X: 10, Y: 10})
	x.want("a.offsetHeight", "80")
	x.spin(40 * time.Millisecond)
	if x.frameDue() == 0 {
		t.Error("the page keeps repainting while idle")
	}
}

// TestStartup checks that an animation runs without anything else going on.
func TestStartup(t *testing.T) {
	t.Parallel()
	x := page(t, `<style>@keyframes k { to { opacity: 0 } } p { animation: k 1ms 30ms }</style><script>onanimationend = () => document.title = 'end'; document.addEventListener('animationend', onanimationend)</script>`)
	x.run("document.body.append(document.createElement('p'))")
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		if d := x.frameDue(); d != 0 {
			if d < 0 {
				break
			}
			time.Sleep(d)
		}
		x.step()
	}
	x.want("document.title", "end")
}

// TestDamage compares partial repaints with complete ones.
func TestDamage(t *testing.T) {
	t.Parallel()
	x := newTester(t)
	x.Open(FileURL("../examples/showcase.html"))
	x.settle()
	r := &soft.Renderer{}
	partial := 0
	r.Present = func(m *image.RGBA, a image.Rectangle) error {
		if a != m.Rect {
			partial++
		}
		return nil
	}
	scripts := []string{"", "", "document.querySelector('h1').textContent = 'Changed'", "document.querySelector('.box').style.opacity = .3", "document.querySelector('.box').style.opacity = .6",
		"document.querySelector('.box').remove()", "document.querySelector('.scroll').scrollTop = 20", "document.querySelector('section').style.boxShadow = '0 0 9px red'", "scrollTo(0, 30)", "document.body.style.background = 'linear-gradient(red, blue)'"}
	for i, s := range scripts {
		x.run(s + ";0")
		x.spin(20 * time.Millisecond)
		want := x.Screenshot()
		if err := r.Render(&x.page.frame.List, x.painter.Atlas, 800, 600); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want.Pix, r.Image.Pix) {
			t.Errorf("step %d (%s) differs", i, s)
		}
	}
	if partial < 3 {
		t.Errorf("only %d partial repaints", partial)
	}
}

func TestFileAccess(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for n, s := range map[string]string{"p.html": "<script>fetch('s.txt').then(r => r.text()).catch(() => 'blocked').then(t => got = t)</script>", "s.txt": "secret"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for allow, want := range map[bool]string{false: "blocked", true: "secret"} {
		x := newTester(t)
		x.opt.AllowFiles = allow
		x.Open(FileURL(filepath.Join(dir, "p.html")))
		x.until("typeof got == 'string'")
		x.want("got", want)
	}
}

func TestDialog(t *testing.T) {
	t.Parallel()
	x := page(t, `<button id=b>b</button><dialog id=d><form method=dialog><button value=yes id=y>yes</button></form></dialog><script>d.onclose = () => got = d.returnValue</script>`)
	x.run("d.showModal()")
	x.want("d.open + ' ' + d.matches(':modal') + (d.getBoundingClientRect().y > 100)", "true truetrue")
	x.click("#y")
	x.until("typeof got == 'string'")
	x.want("got + d.open", "yesfalse")
	x.run("got = 0; d.showModal()")
	x.key("Escape", platform.Mods{})
	x.want("d.open", "false")
}

func TestRunaway(t *testing.T) {
	t.Parallel()
	x := page(t, `<p id=p>x</p>`)
	x.page.api.Limit = 200 * time.Millisecond
	x.run("setTimeout(() => { for (;;); }, 0)")
	x.spin(300 * time.Millisecond)
	x.want("p.textContent", "x")
	if !strings.Contains(strings.Join(x.log, "\n"), "interrupted") {
		t.Errorf("%q", x.log)
	}
}
