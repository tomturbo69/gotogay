# gotogay

A small browser engine for Windows and Linux, written from scratch in Go: HTML
parser, DOM, CSS cascade, layout (block, inline, flexbox, grid, tables, floats),
GPU and CPU rendering, and a JavaScript runtime. It contains no code from other
browser or JavaScript engines and needs no C compiler.

![Rendering showcase](docs/showcase.png)

## Build and run

Requires Go 1.27 or later.

```
go build ./cmd/gotogay
./gotogay examples/hello.html
./gotogay examples/showcase.html
./gotogay https://news.ycombinator.com
```

On Linux, X11 is needed (or XWayland), and libEGL and libGL for the GPU. To build
for the other system: `CGO_ENABLED=0 GOOS=linux go build ./cmd/gotogay`.

| Flag | Meaning |
|------|---------|
| `-renderer auto\|gpu\|cpu` | OpenGL 3.3 with fallback to the CPU (default), or one of them |
| `-size 1024x768` | window size |
| `-screenshot out.png` | render to a file without a window; `-full` for the whole page, `-scale 2` for HiDPI |
| `-eval "document.title"` | run a script in the loaded page and print its result |
| `-allow-file-access` | let scripts of local pages `fetch()` files below their directory |
| `-quiet` | no console output |

Keys: Alt+Left/Right history, F5 reload, Ctrl +/-/0 zoom, Tab and arrow keys for
controls and scrolling.

## Use as a library

```go
v, err := engine.NewView(engine.Options{Title: "App", W: 800, H: 600})
if err != nil {
	log.Fatal(err)
}
v.Open(engine.FileURL("index.html"))
v.Run()
```

## Documentation

- [Architecture](docs/ARCHITECTURE.md): packages, decisions, dependencies, roadmap
- [Limitations](docs/LIMITATIONS.md): what is missing or simplified
