package engine

import (
	"math"

	"gotogay/gfx"
	"gotogay/paint"
	"gotogay/platform"
)

// popup is a menu drawn by the engine, for platforms without native menus.
type popup struct {
	paint.Menu
	choose func(int)
}

func newPopup(p *Page, items []platform.MenuItem, below gfx.Rect, choose func(int)) *popup {
	m := &popup{choose: choose}
	m.Hover, m.RowH = -1, 22
	for i, it := range items {
		m.Items = append(m.Items, paint.MenuItem{Label: it.Label, Header: it.Header, Disabled: it.Disabled, Checked: it.Checked})
		if it.Checked {
			m.Hover = i
		}
	}
	view := p.Media()
	h := float64(len(items))*m.RowH + 2
	y, room := below.Y+below.H, view.H-below.Y-below.H
	if h > room && below.Y > room { // open upwards
		h = math.Min(h, below.Y)
		y = below.Y - h
	} else {
		h = math.Min(h, math.Max(room, 60))
	}
	w := math.Max(below.W, p.view.painter.MenuWidth(m.Items))
	m.R = gfx.Rect{X: math.Max(0, math.Min(below.X, view.W-w)), Y: y, W: w, H: h}
	m.reveal()
	return m
}

func (m *popup) reveal() {
	if m.Hover >= 0 {
		top := float64(m.Hover) * m.RowH
		m.Scroll = math.Max(math.Min(m.Scroll, top), top+m.RowH-(m.R.H-2))
	}
	m.Scroll = math.Max(0, math.Min(m.Scroll, float64(len(m.Items))*m.RowH-(m.R.H-2)))
}

func (m *popup) row(x, y float64) int {
	if !m.R.Contains(x, y) {
		return -1
	}
	if i := int((y - m.R.Y - 1 + m.Scroll) / m.RowH); i >= 0 && i < len(m.Items) {
		return i
	}
	return -1
}

func (m *popup) enabled(i int) bool {
	return i >= 0 && i < len(m.Items) && !m.Items[i].Header && !m.Items[i].Disabled
}

// popupEvent handles input while a menu is open; it reports whether the
// event has been consumed.
func (p *Page) popupEvent(e platform.Event) bool {
	m := p.popup
	x, y := e.X/p.view.scale, e.Y/p.view.scale
	done := func(i int) {
		p.popup = nil
		p.paintDirty = true
		if m.enabled(i) {
			m.choose(i)
		}
	}
	p.paintDirty = true
	switch e.Kind {
	case platform.MouseMove:
		if i := m.row(x, y); i >= 0 {
			m.Hover = i
		}
	case platform.MouseDown:
		if m.row(x, y) < 0 {
			done(-1)
		}
	case platform.MouseUp:
		if i := m.row(x, y); m.enabled(i) {
			done(i)
		}
	case platform.Wheel:
		m.Scroll += e.DY * 3 * m.RowH
		m.Scroll = math.Max(0, math.Min(m.Scroll, float64(len(m.Items))*m.RowH-(m.R.H-2)))
	case platform.KeyDown:
		d := map[string]int{"ArrowDown": 1, "ArrowUp": -1}[e.Key]
		switch {
		case d != 0:
			for i := m.Hover + d; i >= 0 && i < len(m.Items); i += d {
				if m.enabled(i) {
					m.Hover = i
					m.reveal()
					break
				}
			}
		case e.Key == "Enter" || e.Key == " " || e.Key == "Tab":
			done(m.Hover)
		case e.Key == "Escape":
			done(-1)
		}
	case platform.Blur:
		done(-1)
		return false
	}
	return true
}
