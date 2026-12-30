package css

import "strings"

func ident(s string) []Token { return []Token{{Kind: Ident, Text: s}} }

func registerShorthands() {
	// Four-sided shorthands.
	four := func(name string, long [4]string) {
		shorthands[name] = func(ts []Token) ([]longDecl, bool) {
			n := len(ts)
			if n < 1 || n > 4 {
				return nil, false
			}
			idx := [4]int{0, min(1, n-1), 0, min(1, n-1)}
			if n >= 3 {
				idx[2] = 2
			}
			if n == 4 {
				idx[3] = 3
			}
			var out []longDecl
			for i := range long {
				out = append(out, longDecl{long[i], ts[idx[i] : idx[i]+1]})
			}
			return out, true
		}
	}
	sides := func(pre, post string) (r [4]string) {
		for i, s := range sideNames {
			r[i] = pre + s + post
		}
		return
	}
	four("margin", sides("margin-", ""))
	four("padding", sides("padding-", ""))
	four("inset", sides("", ""))
	four("border-width", sides("border-", "-width"))
	four("border-style", sides("border-", "-style"))
	four("border-color", sides("border-", "-color"))

	// Two-value shorthands and logical properties, mapped as for
	// left-to-right horizontal text.
	two := func(name, a, b string) {
		shorthands[name] = func(ts []Token) ([]longDecl, bool) {
			if len(ts) < 1 || len(ts) > 2 {
				return nil, false
			}
			return []longDecl{{a, ts[:1]}, {b, ts[len(ts)-1:]}}, true
		}
	}
	alias := func(name string, to ...string) {
		shorthands[name] = func(ts []Token) ([]longDecl, bool) {
			var out []longDecl
			for _, t := range to {
				out = append(out, longDecl{t, ts})
			}
			return out, true
		}
	}
	for _, p := range []string{"margin", "padding"} {
		two(p+"-inline", p+"-left", p+"-right")
		two(p+"-block", p+"-top", p+"-bottom")
		alias(p+"-inline-start", p+"-left")
		alias(p+"-inline-end", p+"-right")
		alias(p+"-block-start", p+"-top")
		alias(p+"-block-end", p+"-bottom")
	}
	two("inset-inline", "left", "right")
	two("inset-block", "top", "bottom")
	alias("inset-inline-start", "left")
	alias("inset-inline-end", "right")
	alias("inset-block-start", "top")
	alias("inset-block-end", "bottom")
	alias("inline-size", "width")
	alias("block-size", "height")
	alias("min-inline-size", "min-width")
	alias("max-inline-size", "max-width")
	alias("min-block-size", "min-height")
	alias("max-block-size", "max-height")
	alias("border-inline-start", "border-left")
	alias("border-inline-end", "border-right")
	alias("border-block-start", "border-top")
	alias("border-block-end", "border-bottom")
	alias("border-inline", "border-left", "border-right")
	alias("border-block", "border-top", "border-bottom")
	alias("word-wrap", "overflow-wrap")
	alias("line-clamp", "-webkit-line-clamp")
	alias("grid-gap", "gap")
	alias("grid-row-gap", "row-gap")
	alias("grid-column-gap", "column-gap")
	alias("mask", "mask-image")
	for _, n := range []string{"mask", "mask-image", "clip-path", "appearance", "user-select", "transform", "transform-origin", "transition", "animation", "box-shadow",
		"box-sizing", "background-clip", "background-size", "flex", "flex-direction", "flex-wrap", "flex-grow", "flex-shrink",
		"align-items", "align-self", "justify-content", "order", "border-radius"} {
		alias("-webkit-"+n, n)
		alias("-moz-"+n, n)
	}
	two("overflow", "overflow-x", "overflow-y")
	two("gap", "row-gap", "column-gap")
	two("place-items", "align-items", "justify-items")
	two("place-content", "align-content", "justify-content")
	two("place-self", "align-self", "justify-self")

	// border, border-<side>, outline.
	line := func(name string, targets []string) {
		shorthands[name] = func(ts []Token) ([]longDecl, bool) {
			v := map[string][]Token{"width": ident("medium"), "style": ident("none"), "color": ident("currentcolor")}
			styles := newSet(borderStyles)
			for i, t := range ts {
				switch _, isColor := parseColor(t); {
				case isColor:
					v["color"] = ts[i : i+1]
				case t.Kind == Ident && styles[strings.ToLower(t.Text)]:
					v["style"] = ts[i : i+1]
				default:
					v["width"] = ts[i : i+1]
				}
			}
			var out []longDecl
			for _, p := range targets {
				for _, k := range []string{"width", "style", "color"} {
					out = append(out, longDecl{p + "-" + k, v[k]})
				}
			}
			return out, len(ts) > 0 && len(ts) <= 3
		}
	}
	all := sides("border-", "")
	line("border", all[:])
	for _, s := range all {
		line(s, []string{s})
	}
	line("outline", []string{"outline"})

	shorthands["border-radius"] = func(ts []Token) ([]longDecl, bool) {
		var h, v []Token
		cur := &h
		for _, t := range ts {
			if t.delim("/") {
				cur = &v
				continue
			}
			*cur = append(*cur, t)
		}
		if v == nil {
			v = h
		}
		if len(h) < 1 || len(h) > 4 || len(v) < 1 || len(v) > 4 {
			return nil, false
		}
		pick := func(l []Token, i int) Token {
			switch {
			case i < len(l):
				return l[i]
			case i == 3 && len(l) > 1:
				return l[1]
			}
			return l[0]
		}
		var out []longDecl
		for i, c := range cornerNames {
			out = append(out, longDecl{"border-" + c + "-radius", []Token{pick(h, i), pick(v, i)}})
		}
		return out, true
	}

	shorthands["background"] = parseBackground

	shorthands["font"] = func(ts []Token) ([]longDecl, bool) {
		out := []longDecl{{"font-style", ident("normal")}, {"font-weight", ident("normal")}, {"font-variant-caps", ident("normal")}, {"line-height", ident("normal")}}
		i := 0
		for ; i < len(ts); i++ {
			t := ts[i]
			switch {
			case t.is("normal"):
			case t.is("italic"), t.is("oblique"):
				out[0].val = ts[i : i+1]
			case t.is("bold"), t.is("bolder"), t.is("lighter"), t.Kind == Num:
				out[1].val = ts[i : i+1]
			case t.is("small-caps"):
				out[2].val = ts[i : i+1]
			default:
				goto size
			}
		}
	size:
		if i >= len(ts)-1 {
			return nil, false
		}
		out = append(out, longDecl{"font-size", ts[i : i+1]})
		i++
		if ts[i].delim("/") && i+2 < len(ts) {
			out[3].val = ts[i+1 : i+2]
			i += 2
		}
		return append(out, longDecl{"font-family", ts[i:]}), true
	}
	shorthands["font-variant"] = func(ts []Token) ([]longDecl, bool) {
		for i, t := range ts {
			if t.is("small-caps") || t.is("normal") {
				return []longDecl{{"font-variant-caps", ts[i : i+1]}}, true
			}
		}
		return nil, false
	}

	shorthands["text-decoration"] = func(ts []Token) ([]longDecl, bool) {
		out := []longDecl{{"text-decoration-line", ident("none")}, {"text-decoration-color", ident("currentcolor")},
			{"text-decoration-style", ident("solid")}, {"text-decoration-thickness", ident("auto")}}
		var lines []Token
		styles := newSet("solid double dotted dashed wavy")
		for i, t := range ts {
			if _, ok := parseColor(t); ok {
				out[1].val = ts[i : i+1]
			} else if t.Kind == Ident && styles[strings.ToLower(t.Text)] {
				out[2].val = ts[i : i+1]
			} else if t.Kind == Ident && !t.is("auto") && !t.is("from-font") {
				lines = append(lines, t)
			} else {
				out[3].val = ts[i : i+1]
			}
		}
		if lines != nil {
			out[0].val = lines
		}
		return out, len(ts) > 0
	}

	shorthands["list-style"] = func(ts []Token) ([]longDecl, bool) {
		out := []longDecl{{"list-style-type", ident("disc")}, {"list-style-position", ident("outside")}}
		for i, t := range ts {
			switch {
			case t.is("inside"), t.is("outside"):
				out[1].val = ts[i : i+1]
			case t.Kind == URL:
			default:
				out[0].val = ts[i : i+1]
			}
		}
		return out, len(ts) > 0
	}

	shorthands["flex"] = func(ts []Token) ([]longDecl, bool) {
		num := func(s string, n float64) []Token { return []Token{{Kind: Num, Text: s, Num: n}} }
		mk := func(g, s, b []Token) ([]longDecl, bool) {
			return []longDecl{{"flex-grow", g}, {"flex-shrink", s}, {"flex-basis", b}}, true
		}
		if len(ts) == 1 {
			switch {
			case ts[0].is("none"):
				return mk(num("0", 0), num("0", 0), ident("auto"))
			case ts[0].is("auto"):
				return mk(num("1", 1), num("1", 1), ident("auto"))
			case ts[0].is("initial"):
				return mk(num("0", 0), num("1", 1), ident("auto"))
			}
		}
		grow, shrink := num("1", 1), num("1", 1)
		basis := []Token{{Kind: Pct, Text: "0"}}
		n := 0
		for i, t := range ts {
			if t.Kind == Num && n < 2 && !(n == 2 && t.Num == 0) {
				if n == 0 {
					grow = ts[i : i+1]
				} else {
					shrink = ts[i : i+1]
				}
				n++
			} else {
				basis = ts[i : i+1]
			}
		}
		if len(ts) == 0 || len(ts) > 3 {
			return nil, false
		}
		return mk(grow, shrink, basis)
	}
	shorthands["flex-flow"] = func(ts []Token) ([]longDecl, bool) {
		out := []longDecl{{"flex-direction", ident("row")}, {"flex-wrap", ident("nowrap")}}
		for i, t := range ts {
			if strings.HasPrefix(t.Text, "row") || strings.HasPrefix(t.Text, "column") {
				out[0].val = ts[i : i+1]
			} else {
				out[1].val = ts[i : i+1]
			}
		}
		return out, len(ts) > 0
	}

	slash := func(ts []Token) [][]Token {
		var out [][]Token
		start := 0
		for i := range ts {
			if ts[i].delim("/") {
				out = append(out, ts[start:i])
				start = i + 1
			}
		}
		return append(out, ts[start:])
	}
	gridLine := func(name string) {
		shorthands[name] = func(ts []Token) ([]longDecl, bool) {
			p := slash(ts)
			end := ident("auto")
			if len(p) == 2 {
				end = p[1]
			} else if len(p[0]) == 1 && p[0][0].Kind == Ident {
				end = p[0]
			}
			return []longDecl{{name + "-start", p[0]}, {name + "-end", end}}, len(p) <= 2
		}
	}
	gridLine("grid-row")
	gridLine("grid-column")
	shorthands["grid-area"] = func(ts []Token) ([]longDecl, bool) {
		p := slash(ts)
		if len(p) > 4 {
			return nil, false
		}
		names := []string{"grid-row-start", "grid-column-start", "grid-row-end", "grid-column-end"}
		var out []longDecl
		for i, n := range names {
			v := ident("auto")
			if i < len(p) {
				v = p[i]
			} else if from := min([]int{0, 0, 0, 1}[i], len(p)-1); len(p[from]) == 1 && p[from][0].Kind == Ident {
				v = p[from]
			}
			out = append(out, longDecl{n, v})
		}
		return out, true
	}
	gridTemplate := func(ts []Token) ([]longDecl, bool) {
		out := []longDecl{{"grid-template-rows", ident("none")}, {"grid-template-columns", ident("none")}, {"grid-template-areas", ident("none")}}
		if len(ts) == 1 && ts[0].is("none") {
			return out, true
		}
		p := slash(ts)
		if len(p) > 2 {
			return nil, false
		}
		var areas, rows []Token
		sized := true
		for _, t := range p[0] {
			if t.Kind == String {
				if !sized {
					rows = append(rows, ident("auto")...)
				}
				areas = append(areas, t)
				sized = false
			} else {
				rows = append(rows, t)
				sized = t.Kind != Brack || sized
			}
		}
		if areas != nil {
			if !sized {
				rows = append(rows, ident("auto")...)
			}
			out[2].val = areas
		}
		out[0].val = rows
		if len(p) == 2 {
			out[1].val = p[1]
		}
		return out, true
	}
	shorthands["grid-template"] = gridTemplate
	shorthands["grid"] = func(ts []Token) ([]longDecl, bool) {
		p := slash(ts)
		flow := -1
		for i := range p {
			for _, t := range p[i] {
				if t.is("auto-flow") {
					flow = i
				}
			}
		}
		if flow < 0 || len(p) != 2 {
			return gridTemplate(ts)
		}
		var autoT []Token
		dir := []string{"row", "column"}[flow]
		f := ident(dir)
		for _, t := range p[flow] {
			if t.is("dense") {
				f = append(f, t)
			} else if !t.is("auto-flow") {
				autoT = append(autoT, t)
			}
		}
		if autoT == nil {
			autoT = ident("auto")
		}
		if flow == 0 {
			return []longDecl{{"grid-auto-flow", f}, {"grid-auto-rows", autoT}, {"grid-template-columns", p[1]}}, true
		}
		return []longDecl{{"grid-auto-flow", f}, {"grid-auto-columns", autoT}, {"grid-template-rows", p[0]}}, true
	}
}

func parseBackground(ts []Token) ([]longDecl, bool) {
	comma := Token{Kind: Comma}
	var img, pos, size, rep, clip, orig, att []Token
	col := ident("transparent")
	boxes := newSet("border-box padding-box content-box text")
	parts := split(ts, Comma)
	for n, part := range parts {
		w := words(part)
		li, lp, ls, lr := ident("none"), []Token(nil), ident("auto"), []Token(nil)
		lc, lo, la := ident("border-box"), ident("padding-box"), ident("scroll")
		nbox := 0
		for i := 0; i < len(w); i++ {
			t := w[i]
			low := strings.ToLower(t.Text)
			if _, ok := parseImage(t); ok {
				li = w[i : i+1]
			} else if _, ok := parseColor(t); ok {
				if n != len(parts)-1 {
					return nil, false
				}
				col = w[i : i+1]
			} else if t.delim("/") {
				ls = nil
				for i+1 < len(w) && len(ls) < 2 {
					if _, ok := parseSize(w[i+1]); !ok && !w[i+1].is("cover") && !w[i+1].is("contain") {
						break
					}
					i++
					ls = append(ls, w[i])
				}
			} else if strings.HasSuffix(low, "repeat") || strings.HasPrefix(low, "repeat-") || low == "space" || low == "round" {
				lr = append(lr, t)
			} else if boxes[low] {
				if nbox == 0 {
					lo, lc = w[i:i+1], w[i:i+1]
				} else {
					lc = w[i : i+1]
				}
				nbox++
			} else if low == "scroll" || low == "fixed" || low == "local" {
				la = w[i : i+1]
			} else {
				lp = append(lp, t)
			}
		}
		if lp == nil {
			lp = []Token{{Kind: Pct, Text: "0"}, {Kind: Pct, Text: "0"}}
		} else if _, ok := parsePosition(lp); !ok {
			return nil, false
		}
		if lr == nil {
			lr = ident("repeat")
		}
		if lo[0].Text == "text" {
			lo = ident("padding-box")
		}
		if n > 0 {
			for _, l := range []*[]Token{&img, &pos, &size, &rep, &clip, &orig, &att} {
				*l = append(*l, comma)
			}
		}
		add := func(l *[]Token, v []Token) {
			for i, t := range v {
				if i > 0 {
					*l = append(*l, Token{Kind: Space})
				}
				*l = append(*l, t)
			}
		}
		add(&img, li)
		add(&pos, lp)
		add(&size, ls)
		add(&rep, lr)
		add(&clip, lc)
		add(&orig, lo)
		add(&att, la)
	}
	return []longDecl{{"background-color", col}, {"background-image", img}, {"background-position", pos}, {"background-size", size},
		{"background-repeat", rep}, {"background-clip", clip}, {"background-origin", orig}, {"background-attachment", att}}, true
}
