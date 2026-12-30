package dom

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file implements the state of form controls: how attributes determine
// their initial value and what a form submits.

// InputType returns the normalised type of an <input>.
func (n *Node) InputType() string {
	switch t := strings.ToLower(n.Get("type")); t {
	case "button", "checkbox", "color", "date", "datetime-local", "email", "file", "hidden", "image", "month", "number", "password",
		"radio", "range", "reset", "search", "submit", "tel", "time", "url", "week":
		return t
	}
	return "text"
}

// TextControl reports whether the element is edited as text.
func (n *Node) TextControl() bool {
	if n == nil {
		return false
	}
	if n.Tag == "textarea" {
		return true
	}
	if n.Tag != "input" {
		return false
	}
	switch n.InputType() {
	case "button", "checkbox", "color", "file", "hidden", "image", "radio", "range", "reset", "submit":
		return false
	}
	return true
}

// SyncControl updates control state after attributes or children changed.
func (n *Node) SyncControl() {
	c := n.Control
	if c == nil {
		return
	}
	switch n.Tag {
	case "input":
		if !c.Dirty {
			c.Value = n.sanitize(n.Get("value"))
		}
		if !c.CheckedDirty {
			c.Checked = n.Has("checked")
		}
	case "textarea":
		if !c.Dirty {
			c.Value = n.Text()
		}
	case "select":
		opts := n.Options()
		if c.Selected != nil && c.Chosen {
			for _, o := range opts {
				if o == c.Selected {
					c.Value = OptionValue(o)
					return
				}
			}
		}
		c.Selected = nil
		for _, o := range opts {
			if o.Has("selected") {
				c.Selected = o
			}
		}
		if c.Selected == nil && !n.Has("multiple") && !listBox(n) {
			for _, o := range opts {
				if !o.Has("disabled") {
					c.Selected = o
					break
				}
			}
		}
		c.Value = OptionValue(c.Selected)
	}
	l := utf8.RuneCountInString(c.Value)
	c.SelStart, c.SelEnd = min(c.SelStart, l), min(c.SelEnd, l)
}

// syncOwner updates the control whose content n is part of.
func (n *Node) syncOwner() {
	switch n.Tag {
	case "option", "optgroup":
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Tag == "select" {
				p.SyncControl()
				return
			}
		}
	case "select", "textarea":
		n.SyncControl()
	}
}

func listBox(n *Node) bool { v, _ := strconv.Atoi(n.Get("size")); return v > 1 }

func (n *Node) sanitize(v string) string {
	switch n.InputType() {
	case "range":
		lo, hi := 0.0, 100.0
		if f, err := strconv.ParseFloat(n.Get("min"), 64); err == nil {
			lo = f
		}
		if f, err := strconv.ParseFloat(n.Get("max"), 64); err == nil {
			hi = f
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			f = lo + (hi-lo)/2
		}
		return strconv.FormatFloat(max(lo, min(hi, f)), 'f', -1, 64)
	case "number":
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return ""
		}
	case "color":
		if len(v) != 7 || v[0] != '#' {
			return "#000000"
		}
		return strings.ToLower(v)
	case "hidden", "submit", "reset", "button", "checkbox", "radio", "image", "file":
		return v
	}
	return strings.NewReplacer("\n", "", "\r", "").Replace(v)
}

// Options lists the <option> elements of a <select>.
func (n *Node) Options() []*Node {
	return n.FindAll(func(c *Node) bool { return c.Tag == "option" })
}

// OptionValue returns the value of an <option>, or "" for nil.
func OptionValue(o *Node) string {
	if o == nil {
		return ""
	}
	if v, ok := o.Attr("value"); ok {
		return v
	}
	return strings.Join(strings.Fields(o.Text()), " ")
}

// SetValue sets the current value as scripts and users do. It reports whether
// the value changed.
func (n *Node) SetValue(v string) bool {
	c := n.Control
	if c == nil {
		return false
	}
	old := c.Value
	if n.Tag == "select" {
		c.Selected, c.Chosen = nil, true
		for _, o := range n.Options() {
			if OptionValue(o) == v {
				c.Selected = o
				break
			}
		}
		c.Value = OptionValue(c.Selected)
	} else {
		if n.Tag == "input" {
			v = n.sanitize(v)
		} else {
			v = strings.ReplaceAll(v, "\r\n", "\n")
		}
		c.Value, c.Dirty = v, true
		if v != old {
			c.SelStart = utf8.RuneCountInString(v)
			c.SelEnd = c.SelStart
		}
	}
	if c.Value != old {
		n.mutated("")
		return true
	}
	return false
}

// Select chooses an option of a <select>.
func (n *Node) Select(o *Node) {
	if n.Control != nil && n.Control.Selected != o {
		n.Control.Selected, n.Control.Chosen = o, true
		n.Control.Value = OptionValue(o)
		n.mutated("")
	}
}

// SetChecked changes a checkbox or radio button, unchecking the rest of its
// group.
func (n *Node) SetChecked(on bool) {
	c := n.Control
	if c == nil {
		return
	}
	c.CheckedDirty = true
	if on {
		for _, o := range n.RadioGroup() {
			if o != n && o.Control.Checked {
				o.Control.Checked, o.Control.CheckedDirty = false, true
			}
		}
	}
	if c.Checked != on {
		c.Checked = on
		n.mutated("")
	}
}

// RadioGroup returns the radio buttons that exclude each other with n.
func (n *Node) RadioGroup() []*Node {
	if n.Tag != "input" || n.InputType() != "radio" || n.Get("name") == "" {
		return nil
	}
	f := n.Form()
	return n.Root().FindAll(func(o *Node) bool {
		return o.Tag == "input" && o.InputType() == "radio" && o.Get("name") == n.Get("name") && o.Form() == f
	})
}

// Form returns the form that owns a control.
func (n *Node) Form() *Node {
	if id, ok := n.Attr("form"); ok {
		if f := n.Root().ByID(id); f != nil && f.Tag == "form" {
			return f
		}
		return nil
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Tag == "form" {
			return p
		}
	}
	return nil
}

// Controls lists the elements that belong to a form.
func (n *Node) Controls() []*Node {
	return n.Root().FindAll(func(c *Node) bool {
		switch c.Tag {
		case "input", "select", "textarea", "button", "fieldset", "output":
			return c.Form() == n
		}
		return false
	})
}

// Reset restores the initial state of a form's controls.
func (n *Node) Reset() {
	for _, c := range n.Controls() {
		if c.Control != nil {
			*c.Control = Control{}
			c.SyncControl()
			c.mutated("")
		}
	}
}

func disabled(n *Node) bool {
	if n.Has("disabled") {
		return true
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Tag == "fieldset" && p.Has("disabled") {
			return true
		}
	}
	return false
}

// Entries returns the name/value pairs a form submits. submitter is the
// button that was activated, if any.
func (n *Node) Entries(submitter *Node) [][2]string {
	var out [][2]string
	for _, c := range n.Controls() {
		name := c.Get("name")
		if name == "" || disabled(c) {
			continue
		}
		switch c.Tag {
		case "button":
			if c == submitter {
				out = append(out, [2]string{name, c.Get("value")})
			}
		case "select":
			if c.Control.Selected != nil {
				out = append(out, [2]string{name, c.Control.Value})
			}
		case "textarea":
			out = append(out, [2]string{name, strings.ReplaceAll(c.Control.Value, "\n", "\r\n")})
		case "input":
			switch c.InputType() {
			case "submit", "button", "reset", "image":
				if c == submitter {
					out = append(out, [2]string{name, c.Control.Value})
				}
			case "checkbox", "radio":
				if c.Control.Checked {
					v := "on"
					if c.Has("value") {
						v = c.Control.Value
					}
					out = append(out, [2]string{name, v})
				}
			case "file":
			default:
				out = append(out, [2]string{name, c.Control.Value})
			}
		}
	}
	return out
}
