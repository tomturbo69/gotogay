# Limitations

gotogay favours a small, working engine over completeness. This is what is
missing or simplified, by area. Unsupported CSS is ignored as the
specification requires, and `CSS.supports()` answers accordingly (except for
`mask-image`, see below).

## JavaScript

- No ES modules: `<script type=module>` and `import()` are not run (a warning is
  logged) and `<script nomodule>` is run instead.
- No `BigInt`, `with`, `SharedArrayBuffer`, `Atomics` or `DataView`.
- `eval` always runs in the global scope.
- `arguments` is not linked to parameters, also in sloppy mode.
- `WeakRef` holds its target strongly; finalizers do not run.
- Very sparse arrays and accessor properties on array elements are not supported.
- `String.prototype.normalize` returns its input and `localeCompare` is
  approximate. `Intl` is absent; `toLocaleString` formats as en-US.
- There is no JIT. Code is compiled to Go closures.

## DOM and browser APIs

- No canvas (`getContext` returns null), WebGL, audio, video, workers,
  WebSocket, IndexedDB, custom elements or shadow DOM.
- `localStorage` lasts until the program ends. Cookies are also in memory only.
- `fetch` has no streaming bodies; synchronous XHR is rejected; no object URLs.
- `prompt()` returns null. `<input type=file>` cannot choose files.
- `MutationObserver` does not report old values.
- `contenteditable`, drag and drop and selecting page text are not supported.
  Text in `<input>` and `<textarea>` can be selected and copied.
- `<select multiple>` holds one option.
- `target=_blank` and `window.open` stay in the same window. Frames are not loaded.

## CSS and layout

- No `@container`, subgrid, multi-column layout, 3D transforms, filters, blend
  modes, vertical writing modes or `shape-outside`.
- `clip-path` supports `inset()` only. Masks are not supported; an element with
  a `mask-image` paints no background, instead of a solid block.
- Of nested rounded or rotated clips only the innermost has exact edges; the
  outer ones clip to their bounding rectangle.
- `background-clip: text` works with gradients only.
- `color-mix()` always mixes in sRGB.
- Blocks inside inline elements, and `z-index` or `opacity` on inline elements,
  are simplified.
- Every style change restyles the document. If geometry may change, the whole
  document is laid out again; there is no incremental layout.
- Scroll bars are overlays and take no space. Smooth scrolling is immediate.

## Text

- Bidirectional text is not reordered between runs, so mixed right-to-left
  paragraphs are displayed incorrectly.
- WOFF2 fonts are not supported. TrueType, OpenType and WOFF 1 are.
- Colour fonts work for bitmap and simple COLR glyphs, not for variable paints.
- Characters that no installed font covers are shown as boxes.

## Images

- PNG, JPEG, GIF (first frame), WebP, BMP and TIFF. **SVG is not supported**,
  neither as an image nor inline, so many icons on real sites are missing.
- Images above 100 megapixels are rejected.

## Platform

- Linux uses X11; under Wayland it runs through XWayland. Dead keys, compose and
  input methods are not supported there, and copied text above 200 KB is not
  offered to other programs.
- One window, no tabs, address bar or developer tools; the console is printed to
  the terminal.
- There is no accessibility tree, printing or sandbox.
