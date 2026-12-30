package engine

import (
	"math"

	"gotogay/css"
	"gotogay/dom"
	"gotogay/js"
	"gotogay/layout"
	"gotogay/webapi"
)

// animState tracks the transitions and animations of an element.
type animState struct {
	base        *css.Style // style without animation effects
	transitions map[string]*transition
	animations  []*animation
}

type transition struct {
	from, to   *css.Style
	start      float64 // ms, including the delay
	duration   float64
	ease       css.Easing
	reportedAt bool
}

type animation struct {
	css.Animation
	start    float64
	pausedAt float64 // progress in ms while paused, else -1
	iter     float64
	started  bool
	ended    bool
}

func (a *animation) elapsed(now float64) float64 {
	if a.pausedAt >= 0 {
		return a.pausedAt
	}
	return now - a.start
}

// progress returns the position within the keyframes, and whether the
// animation currently has an effect.
func (a *animation) progress(now float64) (p float64, active bool) {
	t := a.elapsed(now) - a.Delay*1000
	d := a.Duration * 1000
	iter := 0.0
	switch {
	case t < 0:
		if a.Fill != "backwards" && a.Fill != "both" {
			return 0, false
		}
	case d <= 0 || t >= d*a.Count:
		if a.Fill != "forwards" && a.Fill != "both" {
			return 0, false
		}
		iter = math.Max(0, math.Ceil(a.Count)-1)
		p = a.Count - iter
		if math.IsInf(a.Count, 1) {
			iter, p = 0, 1
		}
	default:
		iter = math.Floor(t / d)
		p = t/d - iter
	}
	odd := math.Mod(iter, 2) == 1
	switch a.Direction {
	case "reverse":
		p = 1 - p
	case "alternate":
		if odd {
			p = 1 - p
		}
	case "alternate-reverse":
		if !odd {
			p = 1 - p
		}
	}
	return p, true
}

func (a *animation) running(now float64) bool {
	return a.pausedAt < 0 && a.elapsed(now) < (a.Delay+a.Duration*a.Count)*1000
}

// computeStyle cascades the style of n and applies animation effects.
func (p *Page) computeStyle(n *dom.Node, parent *css.Style) *css.Style {
	s := p.css.Compute(n, parent)
	st := p.anims[n]
	shown, _ := n.Style.(*css.Style)
	if st == nil && len(s.Animations) == 0 && len(s.Transitions) == 0 {
		return s
	}
	now := webapi.Now()
	if st == nil {
		st = &animState{base: shown, transitions: map[string]*transition{}}
		p.anims[n] = st
	}

	// Transitions start when the base style changes.
	if old := st.base; old != nil && old.Display != "none" && s.Display != "none" && p.state != "loading" && len(s.Transitions) > 0 {
		for _, name := range css.Changed(old, s) {
			t, ok := s.TransitionFor(name)
			if !ok {
				delete(st.transitions, name)
				continue
			}
			from := shown
			if from == nil {
				from = old
			}
			p.animating = true
			st.transitions[name] = &transition{from: from, to: s, start: now + t.Delay*1000, duration: t.Duration * 1000, ease: t.Ease}
		}
	} else if s.Display == "none" || len(s.Transitions) == 0 {
		clear(st.transitions)
	}
	st.base = s

	// Match running animations with the current list by name.
	var list []*animation
	for _, a := range s.Animations {
		if a.Name == "none" || p.css.Keyframes(a.Name) == nil {
			continue
		}
		var cur *animation
		for i, o := range st.animations {
			if o != nil && o.Name == a.Name {
				cur, st.animations[i] = o, nil
				break
			}
		}
		if cur == nil {
			cur = &animation{start: now, pausedAt: -1}
			p.animating = true // so that there is another frame
			if a.Paused {
				cur.pausedAt = 0
			}
		}
		if a.Paused != cur.Paused && cur.Name != "" {
			if a.Paused {
				cur.pausedAt = now - cur.start
			} else {
				cur.start, cur.pausedAt = now-cur.pausedAt, -1
			}
		}
		cur.Animation = a
		list = append(list, cur)
	}
	st.animations = list
	if s.Display == "none" {
		st.animations = nil
	}
	return p.animated(n, st, parent, now)
}

// animated returns the style to show at a moment.
func (p *Page) animated(n *dom.Node, st *animState, parent *css.Style, now float64) *css.Style {
	s := st.base
	if len(st.transitions) == 0 && len(st.animations) == 0 {
		if len(s.Animations) == 0 && len(s.Transitions) == 0 {
			delete(p.anims, n)
		}
		return s
	}
	if len(st.transitions) > 0 {
		c := *s
		for name, t := range st.transitions {
			k := 1.0
			if t.duration > 0 {
				k = math.Max(0, math.Min(1, (now-t.start)/t.duration))
			} else if now < t.start {
				k = 0
			}
			if k >= 1 {
				k = 1
			} else {
				k = t.ease.At(k)
			}
			css.Interpolate(&c, t.from, t.to, name, k)
		}
		s = &c
	}
	for _, a := range st.animations {
		if k, ok := a.progress(now); ok {
			s, _ = p.css.Sample(s, parent, p.css.Keyframes(a.Name), k, a.Ease)
		}
	}
	return s
}

// tick advances animations. Elements whose geometry is unaffected keep their
// layout and only get new styles.
func (p *Page) tick() {
	now := webapi.Now()
	p.animating = false
	type event struct {
		n         *dom.Node
		class, ty string
		key, name string
		t         float64
	}
	var events []event
	swap := map[*css.Style]*css.Style{}
	var roots []*dom.Node
	for n, st := range p.anims {
		if !n.Connected() {
			delete(p.anims, n)
			continue
		}
		active := false
		for name, t := range st.transitions {
			active = true
			if now >= t.start+t.duration {
				delete(st.transitions, name)
				events = append(events, event{n, "TransitionEvent", "transitionend", "propertyName", name, t.duration / 1000})
				p.layoutDirty = p.layoutDirty || n.Control != nil // refresh derived styles
			} else {
				p.animating = true
			}
		}
		for _, a := range st.animations {
			run := a.running(now)
			if !a.started && a.elapsed(now) >= a.Delay*1000 {
				a.started = true
				events = append(events, event{n, "AnimationEvent", "animationstart", "animationName", a.Name, 0})
			}
			if i := math.Floor((a.elapsed(now)/1000 - a.Delay) / a.Duration); run && i > a.iter {
				a.iter = i
				events = append(events, event{n, "AnimationEvent", "animationiteration", "animationName", a.Name, i * a.Duration})
			}
			if !run && a.pausedAt < 0 && !a.ended {
				a.ended, active = true, true
				events = append(events, event{n, "AnimationEvent", "animationend", "animationName", a.Name, a.Duration * a.Count})
			}
			if run {
				a.ended = false
				active, p.animating = true, true
			}
		}
		if active {
			roots = append(roots, n)
		}
	}
	if len(roots) > 0 && !p.styleDirty && !p.layoutDirty && p.tree != nil {
		same := true
		for _, n := range roots {
			var parent *css.Style
			if q := n.ParentElement(); q != nil {
				parent, _ = q.Style.(*css.Style)
			}
			old, _ := n.Style.(*css.Style)
			st := p.anims[n]
			if old == nil || st == nil || st.base == nil {
				continue
			}
			s := p.animated(n, st, parent, now)
			if old.Inherited.Color != s.Inherited.Color || !css.SameLayout(old, s) || old.Visibility != s.Visibility {
				// Children may be affected, so compute the whole subtree.
				p.styleTree(n, parent, &same, swap)
				if len(s.Pseudos) > 0 && same {
					same = false
				}
				continue
			}
			swap[old] = s
			n.Style = s
		}
		if same {
			for _, b := range p.tree.Boxes {
				swapStyles(b, swap)
			}
		} else {
			p.layoutDirty = true
		}
		p.paintDirty = true
	} else if len(roots) > 0 {
		p.styleDirty = true
	}
	for _, e := range events {
		ev := p.api.NewEvent(e.class, e.ty, map[string]js.Value{e.key: js.Str(e.name), "elapsedTime": js.Number(e.t)})
		ev.Bubbles = true
		p.api.Fire(e.n, ev)
	}
}

func swapStyles(b *layout.Box, swap map[*css.Style]*css.Style) {
	if s := swap[b.Style]; s != nil {
		b.Style = s
	}
	for _, c := range b.Children {
		if c.Node == nil || c.Node.Type != dom.ElementNode || c.Pseudo != "" || c.Kind == layout.Text {
			if s := swap[c.Style]; s != nil {
				c.Style = s
			}
		}
	}
}
