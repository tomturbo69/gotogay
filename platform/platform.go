// Package platform provides native windows, input, clipboard, dialogs and
// OpenGL contexts. There is one implementation per operating system; all of
// them call the OS directly without cgo.
package platform

import (
	"image"
	"time"
)

type Kind int

const (
	Close Kind = iota
	Resize
	Expose // contents need to be shown again
	MouseMove
	MouseLeave
	MouseDown
	MouseUp
	Wheel
	KeyDown
	KeyUp
	Text // text without a key event, for example from an input method
	Focus
	Blur
)

type Mods struct{ Ctrl, Shift, Alt, Meta bool }

// Event is a user or window event. Positions are in device pixels.
type Event struct {
	Kind   Kind
	X, Y   float64
	Button int     // 0 left, 1 middle, 2 right, 3 back, 4 forward
	DX, DY float64 // Wheel: notches, positive is right and down
	Key    string  // DOM KeyboardEvent.key
	Code   string  // DOM KeyboardEvent.code, assuming a US layout
	Text   string  // text typed by KeyDown
	Repeat bool
	Mods   Mods
}

// MenuItem is an entry of a popup menu.
type MenuItem struct {
	Label    string
	Disabled bool
	Checked  bool
	Header   bool
}

// Options for Open.
type Options struct {
	Title string
	W, H  int // client size in CSS pixels
	// Modal is called repeatedly while the OS runs its own event loop, such
	// as during window resizing on Windows.
	Modal func()
}

// GL gives access to an OpenGL context that is current on the calling thread.
type GL struct {
	Proc func(name string) uintptr
	Swap func() error
}

// Window is a top-level window. Except for Wake, methods must be called on the
// thread that opened the window, which has to be locked to its goroutine.
type Window interface {
	// Wait blocks until there are events, Wake is called or the timeout
	// elapses; a negative timeout means no limit.
	Wait(timeout time.Duration)
	// Events returns and removes the queued events.
	Events() []Event
	Wake()

	Size() (w, h int) // device pixels
	Scale() float64
	Dark() bool // the user prefers dark colours

	SetTitle(string)
	SetCursor(css string)
	Clipboard() string
	SetClipboard(string)

	// Present shows the given part of an image of the size of the window
	// without using the GPU.
	Present(*image.RGBA, image.Rectangle) error
	// GL creates an OpenGL 3.3 context for the window.
	GL() (*GL, error)

	Alert(msg string)
	Confirm(msg string) bool
	// Menu shows a popup menu below a point and returns the chosen index or
	// -1. ok is false if the platform has no native menus.
	Menu(items []MenuItem, x, y, minWidth int) (index int, ok bool)
	// ChooseFiles shows a file dialog.
	ChooseFiles(multiple bool) []string

	Close()
}
