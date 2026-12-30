# Architecture

gotogay is a from-scratch HTML/CSS rendering engine and JavaScript runtime in Go.
It builds with `CGO_ENABLED=0` on Windows and Linux, so there is no C toolchain
requirement and either OS can cross-compile for the other.

## Pipeline

```
 bytes ──html──▶ dom.Node tree ◀──webapi── js.Runtime (scripts, events, timers)
                    │
        css sheets ─┤ css: match → cascade → inherit → css.Style per element
                    ▼
                 layout: box tree → block / inline / flex / grid / table geometry
                    ▼
                 paint: stacking order → gfx.List (display list, device independent)
                    ▼
                 gfx:   display list → flat stream of gfx.Quad instances
                    ├─▶ gfx/gl    one OpenGL 3.3 "uber-shader", instanced
                    └─▶ gfx/soft  the same shading maths per pixel in Go
                    ▼
                 platform: Win32 or X11 window
```

`engine.Page` owns one document and drives the pipeline. It tracks three
levels of dirtiness (style → layout → paint) and only re-runs what is needed;
for example scrolling and opacity/transform animation never re-run layout.

## Packages

| Package     | Responsibility                                             | Depends on |
|-------------|------------------------------------------------------------|------------|
| `dom`       | Node tree, mutation, serialisation                         | – |
| `html`      | Tokenizer, tree builder, fragment parsing                  | dom |
| `css`       | Tokenizer, parser, selectors, cascade, computed style      | dom |
| `js`        | Lexer, parser, AST, compiler, runtime, built-ins, RegExp   | – |
| `text`      | Font lookup, shaping, metrics, glyph rasterisation         | go-text, x/image |
| `layout`    | Box tree and all formatting contexts                       | css, dom, text |
| `gfx`       | Geometry, display list of quads, glyph atlas, `Renderer` interface | text |
| `gfx/soft`  | CPU backend                                                | gfx |
| `gfx/gl`    | OpenGL backend                                             | gfx, purego |
| `paint`     | Box tree → display list                                    | layout, gfx |
| `webapi`    | DOM / BOM bindings between js and dom                      | js, dom, css, html |
| `platform`  | Native window, input, clipboard, dialogs                   | x/sys, xgb, purego |
| `engine`    | View (window, history, frames) and Page (loading, input, forms, animation) | all of the above |
| `cmd/gotogay` | The browser shell and headless screenshot tool           | engine, platform |

`js` knows nothing about the DOM and `layout` knows nothing about JavaScript.
Every package below `engine` can be used and tested without a window.

## Key decisions

**JavaScript: AST compiled to Go closures.** The parser produces an AST; the
compiler resolves every identifier to a register, heap-scope slot or global
once, and emits a tree of Go closures. Compared with a bytecode loop this
avoids a dispatch switch (which Go compiles poorly) and is far quicker than
walking the AST. Only variables that a closure captures live on the heap.
Property reads use per-site slot caches. Generators and async functions run on
`iter.Pull` coroutines, so the compiler needs no state-machine transform.

**One shading model, two backends.** The display list is lowered to one
instance type (`gfx.Quad`): a rounded rectangle with a paint, a clip and a
transform. Borders, shadows, glyphs, images and gradients are all quads. The
GLSL shader and the CPU rasteriser evaluate the same signed-distance formulas,
so they agree to within rounding and the CPU path is a true fallback rather
than a second renderer. The CPU backend compares consecutive display lists and
only repaints and presents the rectangle that changed. If OpenGL cannot be
initialised, or fails later, the view switches to the CPU by itself.

**Native where it is native.** Windows, input, cursors, clipboard, message
boxes and (on Windows) `<select>` menus are OS facilities. In-page controls are
drawn by the engine, because CSS must be able to clip, transform and style them.

**One thread owns the page.** JS, DOM, style, layout and paint run on the UI
thread. Network and image decoding run on goroutines and post results back to
the event loop.

## Dependencies

| Module | Why | Alternative rejected |
|--------|-----|----------------------|
| `go-text/typesetting` | OpenType parsing, HarfBuzz-port shaping, system font index | hand-written shaping: years of work, not a browser engine |
| `golang.org/x/image` | anti-aliased path fill for glyphs, WebP/BMP decoding | – |
| `golang.org/x/sys` | Win32 DLL loading | – |
| `ebitengine/purego` | calling libGL/libEGL without cgo | go-gl: requires cgo and a C compiler |
| `jezek/xgb` | X11 wire protocol in pure Go | GLFW/SDL: C libraries |

`golang.org/x/text` provides the legacy character encodings of old web pages.

HTTP, TLS, PNG, JPEG and GIF come from the Go standard library.

## Security model

This is an experimental engine without process isolation or a sandbox. It does
apply the basic web rules: scripts are subject to the same-origin policy and
CORS (including preflight requests), web pages cannot load or open `file:` URLs,
scripts of local pages cannot read files unless `-allow-file-access` is given
(and then only below the directory of the page),
passwords are not copied to the clipboard, and scripts are interrupted after 10
seconds. Do not use it to browse sites you do not trust.

## Tests

`go test ./...` runs everything without a window, including pages with scripts
and simulated input in `engine`. `GOTOGAY_GPU_TEST=1 go test ./engine -run GPU`
opens a window and compares the output of both backends. `html`, `css`, `js` and
`layout` have fuzz tests.

## Roadmap

1. **Minimal vertical slice** – window, HTML, CSS, JS, render.
2. **Layout breadth** – flex, grid, tables, floats, positioning.
3. **Interaction** – events, forms, scrolling, transitions, keyframes.
4. **Web APIs** – timers, promises, fetch, storage, history.
5. **Next** – ES modules, canvas 2D, SVG, page text selection, bidi, incremental
   layout, accessibility tree, process isolation.

Items 1–4 are the scope of the current code. See [LIMITATIONS.md](LIMITATIONS.md).
