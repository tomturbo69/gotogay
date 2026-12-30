//go:build windows

package platform

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	opengl32 = windows.NewLazySystemDLL("opengl32.dll")
	comdlg32 = windows.NewLazySystemDLL("comdlg32.dll")

	pRegisterClassEx   = user32.NewProc("RegisterClassExW")
	pCreateWindowEx    = user32.NewProc("CreateWindowExW")
	pDestroyWindow     = user32.NewProc("DestroyWindow")
	pDefWindowProc     = user32.NewProc("DefWindowProcW")
	pShowWindow        = user32.NewProc("ShowWindow")
	pPeekMessage       = user32.NewProc("PeekMessageW")
	pTranslateMessage  = user32.NewProc("TranslateMessage")
	pDispatchMessage   = user32.NewProc("DispatchMessageW")
	pMsgWait           = user32.NewProc("MsgWaitForMultipleObjectsEx")
	pPostMessage       = user32.NewProc("PostMessageW")
	pGetClientRect     = user32.NewProc("GetClientRect")
	pAdjustWindowRect  = user32.NewProc("AdjustWindowRectExForDpi")
	pSetWindowPos      = user32.NewProc("SetWindowPos")
	pSetWindowText     = user32.NewProc("SetWindowTextW")
	pGetDpiForWindow   = user32.NewProc("GetDpiForWindow")
	pGetDpiForSystem   = user32.NewProc("GetDpiForSystem")
	pSetDpiAwareness   = user32.NewProc("SetProcessDpiAwarenessContext")
	pLoadCursor        = user32.NewProc("LoadCursorW")
	pLoadIcon          = user32.NewProc("LoadIconW")
	pSetCursor         = user32.NewProc("SetCursor")
	pSetCapture        = user32.NewProc("SetCapture")
	pReleaseCapture    = user32.NewProc("ReleaseCapture")
	pTrackMouseEvent   = user32.NewProc("TrackMouseEvent")
	pGetKeyState       = user32.NewProc("GetKeyState")
	pMapVirtualKey     = user32.NewProc("MapVirtualKeyW")
	pValidateRect      = user32.NewProc("ValidateRect")
	pScreenToClient    = user32.NewProc("ScreenToClient")
	pClientToScreen    = user32.NewProc("ClientToScreen")
	pSetTimer          = user32.NewProc("SetTimer")
	pKillTimer         = user32.NewProc("KillTimer")
	pMessageBox        = user32.NewProc("MessageBoxW")
	pOpenClipboard     = user32.NewProc("OpenClipboard")
	pCloseClipboard    = user32.NewProc("CloseClipboard")
	pEmptyClipboard    = user32.NewProc("EmptyClipboard")
	pGetClipboardData  = user32.NewProc("GetClipboardData")
	pSetClipboardData  = user32.NewProc("SetClipboardData")
	pCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	pAppendMenu        = user32.NewProc("AppendMenuW")
	pTrackPopupMenu    = user32.NewProc("TrackPopupMenu")
	pDestroyMenu       = user32.NewProc("DestroyMenu")
	pGetDC             = user32.NewProc("GetDC")
	pReleaseDC         = user32.NewProc("ReleaseDC")
	pSetDIBitsToDevice = gdi32.NewProc("SetDIBitsToDevice")
	pChoosePixelFormat = gdi32.NewProc("ChoosePixelFormat")
	pSetPixelFormat    = gdi32.NewProc("SetPixelFormat")
	pSwapBuffers       = gdi32.NewProc("SwapBuffers")
	pGlobalAlloc       = kernel32.NewProc("GlobalAlloc")
	pGlobalFree        = kernel32.NewProc("GlobalFree")
	pGlobalLock        = kernel32.NewProc("GlobalLock")
	pGlobalUnlock      = kernel32.NewProc("GlobalUnlock")
	pWglCreateContext  = opengl32.NewProc("wglCreateContext")
	pWglDeleteContext  = opengl32.NewProc("wglDeleteContext")
	pWglMakeCurrent    = opengl32.NewProc("wglMakeCurrent")
	pWglGetProcAddress = opengl32.NewProc("wglGetProcAddress")
	pGetOpenFileName   = comdlg32.NewProc("GetOpenFileNameW")
)

type point struct{ X, Y int32 }
type winRect struct{ Left, Top, Right, Bottom int32 }

type message struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	_       uint32
}

type wndClass struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}

type window struct {
	hwnd, dc  uintptr
	opt       Options
	events    []Event
	scale     float64
	tracking  bool // WM_MOUSELEAVE requested
	buttons   int
	cursor    uintptr
	cursorCSS string
	surrogate rune
	title     string
	glrc      uintptr
	closed    bool
}

// The window procedure is a global callback, so it finds windows by handle.
var windowsByHandle = map[uintptr]*window{}
var opening *window
var classReady bool

func utf(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	return p
}

const className = "gotogay"

// Open creates and shows a window.
func Open(o Options) (Window, error) {
	pSetDpiAwareness.Call(^uintptr(3)) // per monitor, version 2 (-4)
	if !classReady {
		cur, _, _ := pLoadCursor.Call(0, 32512)
		icon, _, _ := pLoadIcon.Call(0, 32512)
		c := wndClass{Style: 0x20, WndProc: syscall.NewCallback(wndProc), Icon: icon, Cursor: cur, ClassName: utf(className)}
		c.Size = uint32(unsafe.Sizeof(c))
		var inst windows.Handle
		if err := windows.GetModuleHandleEx(0, nil, &inst); err == nil {
			c.Instance = uintptr(inst)
		}
		if r, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
			return nil, fmt.Errorf("registering window class: %w", err)
		}
		classReady = true
	}
	w := &window{opt: o, title: o.Title, cursorCSS: "default"}
	w.cursor, _, _ = pLoadCursor.Call(0, 32512)
	if err := w.create(); err != nil {
		return nil, err
	}
	return w, nil
}

const wsOverlappedWindow = 0x00CF0000

func (w *window) create() error {
	dpi, _, _ := pGetDpiForSystem.Call()
	if dpi == 0 {
		dpi = 96
	}
	useDefault := uintptr(0x80000000)
	opening = w
	h, _, err := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(utf(className))), uintptr(unsafe.Pointer(utf(w.title))), wsOverlappedWindow,
		useDefault, useDefault, 100, 100, 0, 0, 0, 0)
	opening = nil
	if h == 0 {
		return fmt.Errorf("creating window: %w", err)
	}
	w.hwnd = h
	w.dc, _, _ = pGetDC.Call(h)
	if d, _, _ := pGetDpiForWindow.Call(h); d != 0 {
		dpi = d
	}
	w.scale = float64(dpi) / 96
	r := winRect{0, 0, int32(float64(w.opt.W) * w.scale), int32(float64(w.opt.H) * w.scale)}
	pAdjustWindowRect.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, 0, dpi)
	pSetWindowPos.Call(h, 0, 0, 0, uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x2|0x4) // no move, no z-order change
	pShowWindow.Call(h, 5)
	return nil
}

func lo(v uintptr) int { return int(int16(v)) }
func hi(v uintptr) int { return int(int16(v >> 16)) }

func down(vk uintptr) bool { r, _, _ := pGetKeyState.Call(vk); return r&0x8000 != 0 }

func mods() Mods {
	m := Mods{Ctrl: down(0x11), Shift: down(0x10), Alt: down(0x12), Meta: down(0x5B) || down(0x5C)}
	if m.Ctrl && m.Alt && down(0xA5) { // AltGr
		m.Ctrl, m.Alt = false, false
	}
	return m
}

func (w *window) push(e Event) {
	e.Mods = mods()
	if n := len(w.events); n > 0 && e.Kind == MouseMove && w.events[n-1].Kind == MouseMove {
		w.events[n-1] = e
		return
	}
	w.events = append(w.events, e)
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	w := windowsByHandle[hwnd]
	if w == nil && opening != nil {
		w = opening
		w.hwnd = hwnd
		windowsByHandle[hwnd] = w
	}
	if w != nil {
		if r, done := w.message(uint32(msg), wp, lp); done {
			return r
		}
	}
	r, _, _ := pDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

func (w *window) message(msg uint32, wp, lp uintptr) (uintptr, bool) {
	mouse := func(k Kind, b int) {
		w.push(Event{Kind: k, X: float64(lo(lp)), Y: float64(hi(lp)), Button: b})
	}
	press := func(b int) {
		if w.buttons == 0 {
			pSetCapture.Call(w.hwnd)
		}
		w.buttons |= 1 << b
		mouse(MouseDown, b)
	}
	release := func(b int) {
		w.buttons &^= 1 << b
		if w.buttons == 0 {
			pReleaseCapture.Call()
		}
		mouse(MouseUp, b)
	}
	switch msg {
	case 0x0010: // WM_CLOSE
		w.push(Event{Kind: Close})
		return 0, true
	case 0x0002: // WM_DESTROY
		delete(windowsByHandle, w.hwnd)
	case 0x0005: // WM_SIZE
		w.push(Event{Kind: Resize})
	case 0x000F: // WM_PAINT
		pValidateRect.Call(w.hwnd, 0)
		w.push(Event{Kind: Expose})
		return 0, true
	case 0x0014: // WM_ERASEBKGND
		return 1, true
	case 0x0231: // WM_ENTERSIZEMOVE
		pSetTimer.Call(w.hwnd, 1, 10, 0)
	case 0x0232: // WM_EXITSIZEMOVE
		pKillTimer.Call(w.hwnd, 1)
	case 0x0113: // WM_TIMER
		if w.opt.Modal != nil {
			w.opt.Modal()
		}
		return 0, true
	case 0x02E0: // WM_DPICHANGED
		w.scale = float64(wp&0xffff) / 96
		var r winRect
		copyFrom(unsafe.Pointer(&r), lp, unsafe.Sizeof(r))
		pSetWindowPos.Call(w.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x4|0x10)
		w.push(Event{Kind: Resize})
		return 0, true
	case 0x0020: // WM_SETCURSOR
		if lp&0xffff == 1 { // client area
			pSetCursor.Call(w.cursor)
			return 1, true
		}
	case 0x0200: // WM_MOUSEMOVE
		if !w.tracking {
			t := struct {
				size, flags uint32
				hwnd        uintptr
				hover       uint32
			}{flags: 2, hwnd: w.hwnd}
			t.size = uint32(unsafe.Sizeof(t))
			pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&t)))
			w.tracking = true
		}
		mouse(MouseMove, 0)
		return 0, true
	case 0x02A3: // WM_MOUSELEAVE
		w.tracking = false
		w.push(Event{Kind: MouseLeave})
		return 0, true
	case 0x0201:
		press(0)
		return 0, true
	case 0x0202:
		release(0)
		return 0, true
	case 0x0204:
		press(2)
		return 0, true
	case 0x0205:
		release(2)
		return 0, true
	case 0x0207:
		press(1)
		return 0, true
	case 0x0208:
		release(1)
		return 0, true
	case 0x020B: // WM_XBUTTONDOWN
		press(2 + hi(wp))
		return 1, true
	case 0x020C:
		release(2 + hi(wp))
		return 1, true
	case 0x020A, 0x020E: // WM_MOUSEWHEEL, WM_MOUSEHWHEEL
		p := point{int32(lo(lp)), int32(hi(lp))}
		pScreenToClient.Call(w.hwnd, uintptr(unsafe.Pointer(&p)))
		e := Event{Kind: Wheel, X: float64(p.X), Y: float64(p.Y)}
		if d := float64(hi(wp)) / 120; msg == 0x020A {
			e.DY = -d
		} else {
			e.DX = d
		}
		w.push(e)
		return 0, true
	case 0x0007:
		w.push(Event{Kind: Focus})
	case 0x0008:
		w.push(Event{Kind: Blur})
	case 0x0100, 0x0104: // WM_KEYDOWN, WM_SYSKEYDOWN
		e := Event{Kind: KeyDown, Repeat: lp&(1<<30) != 0}
		e.Key, e.Code = keyName(wp, lp)
		// TranslateMessage has already queued the characters of this key.
		var m message
		for {
			r, _, _ := pPeekMessage.Call(uintptr(unsafe.Pointer(&m)), w.hwnd, 0x0102, 0x0103, 1) // WM_CHAR, WM_DEADCHAR
			if r == 0 {
				break
			}
			if m.Message == 0x0103 {
				e.Key = "Dead"
			} else {
				e.Text += w.char(m.WParam)
			}
		}
		md := mods()
		if e.Text != "" && !md.Ctrl && len(e.Key) <= 4 && e.Key != "Tab" {
			e.Key = e.Text
		}
		if wp == 0x0D || wp == 0x08 || wp == 0x09 || wp == 0x1B {
			e.Text = ""
		}
		if e.Key != "" {
			w.push(e)
		}
		if msg == 0x0104 && (wp == 0x73 || wp == 0x20 || wp == 0x12) { // Alt+F4, Alt+Space
			return 0, false
		}
		return 0, true
	case 0x0101, 0x0105: // WM_KEYUP, WM_SYSKEYUP
		e := Event{Kind: KeyUp}
		e.Key, e.Code = keyName(wp, lp)
		if e.Key != "" {
			w.push(e)
		}
		return 0, true
	case 0x0102: // WM_CHAR from an input method
		if s := w.char(wp); s != "" {
			w.push(Event{Kind: Text, Text: s})
		}
		return 0, true
	}
	return 0, false
}

func (w *window) char(wp uintptr) string {
	r := rune(uint16(wp))
	switch {
	case r >= 0xD800 && r < 0xDC00:
		w.surrogate = r
		return ""
	case r >= 0xDC00 && r < 0xE000:
		r = utf16.DecodeRune(w.surrogate, r)
	}
	if r < 32 || r == 127 {
		return ""
	}
	return string(r)
}

var keyNames = map[uintptr][2]string{
	0x08: {"Backspace"}, 0x09: {"Tab"}, 0x0D: {"Enter"}, 0x10: {"Shift", "ShiftLeft"}, 0x11: {"Control", "ControlLeft"}, 0x12: {"Alt", "AltLeft"},
	0x13: {"Pause"}, 0x14: {"CapsLock"}, 0x1B: {"Escape"}, 0x20: {" ", "Space"}, 0x21: {"PageUp"}, 0x22: {"PageDown"}, 0x23: {"End"},
	0x24: {"Home"}, 0x25: {"ArrowLeft"}, 0x26: {"ArrowUp"}, 0x27: {"ArrowRight"}, 0x28: {"ArrowDown"}, 0x2C: {"PrintScreen"},
	0x2D: {"Insert"}, 0x2E: {"Delete"}, 0x5B: {"Meta", "MetaLeft"}, 0x5C: {"Meta", "MetaRight"}, 0x5D: {"ContextMenu"}, 0x90: {"NumLock"}, 0x91: {"ScrollLock"},
	0xA6: {"BrowserBack"}, 0xA7: {"BrowserForward"}, 0xA8: {"BrowserRefresh"},
	0xBA: {"", "Semicolon"}, 0xBB: {"", "Equal"}, 0xBC: {"", "Comma"}, 0xBD: {"", "Minus"}, 0xBE: {"", "Period"}, 0xBF: {"", "Slash"},
	0xC0: {"", "Backquote"}, 0xDB: {"", "BracketLeft"}, 0xDC: {"", "Backslash"}, 0xDD: {"", "BracketRight"}, 0xDE: {"", "Quote"},
	0x6A: {"", "NumpadMultiply"}, 0x6B: {"", "NumpadAdd"}, 0x6D: {"", "NumpadSubtract"}, 0x6E: {"", "NumpadDecimal"}, 0x6F: {"", "NumpadDivide"},
	0xE5: {"Process"}, 0xE7: {"Unidentified"},
}

func keyName(vk, lp uintptr) (key, code string) {
	switch {
	case vk >= 'A' && vk <= 'Z':
		code = "Key" + string(rune(vk))
	case vk >= '0' && vk <= '9':
		code = "Digit" + string(rune(vk))
	case vk >= 0x60 && vk <= 0x69:
		code = "Numpad" + string(rune('0'+vk-0x60))
	case vk >= 0x70 && vk <= 0x87:
		key = fmt.Sprintf("F%d", vk-0x6F)
		return key, key
	}
	if n, ok := keyNames[vk]; ok {
		key, code = n[0], n[1]
		if code == "" {
			code = key
		}
		if vk == 0x0D && lp&(1<<24) != 0 {
			code = "NumpadEnter"
		}
	}
	if key == "" {
		c, _, _ := pMapVirtualKey.Call(vk, 2)
		if c &= 0xffff; c >= 32 {
			key = string(rune(c))
			if !down(0x10) {
				key = strings.ToLower(key)
			}
		}
	}
	return key, code
}

func (w *window) Wait(timeout time.Duration) {
	if len(w.events) == 0 {
		ms := uintptr(0xffffffff)
		if timeout >= 0 {
			ms = uintptr(math.Ceil(float64(timeout) / float64(time.Millisecond)))
		}
		if ms > 0 {
			pMsgWait.Call(0, 0, ms, 0x04FF, 4) // QS_ALLINPUT, MWMO_INPUTAVAILABLE
		}
	}
	var m message
	for {
		r, _, _ := pPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
		if r == 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (w *window) Events() []Event {
	e := w.events
	w.events = nil
	return e
}

func (w *window) Wake() { pPostMessage.Call(w.hwnd, 0x8000, 0, 0) }

func (w *window) Size() (int, int) {
	var r winRect
	pGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	return int(r.Right), int(r.Bottom)
}

func (w *window) Scale() float64 { return w.scale }

func (w *window) Dark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

func (w *window) SetTitle(s string) {
	if s != w.title {
		w.title = s
		pSetWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(utf(s))))
	}
}

func (w *window) SetCursor(css string) {
	if css == w.cursorCSS {
		return
	}
	w.cursorCSS = css
	id := uintptr(32512)
	switch css {
	case "text", "vertical-text":
		id = 32513
	case "wait":
		id = 32514
	case "crosshair", "cell":
		id = 32515
	case "pointer", "grab", "grabbing":
		id = 32649
	case "help":
		id = 32651
	case "progress":
		id = 32650
	case "not-allowed", "no-drop":
		id = 32648
	case "move", "all-scroll":
		id = 32646
	case "ew-resize", "e-resize", "w-resize", "col-resize":
		id = 32644
	case "ns-resize", "n-resize", "s-resize", "row-resize":
		id = 32645
	case "nwse-resize", "nw-resize", "se-resize":
		id = 32642
	case "nesw-resize", "ne-resize", "sw-resize":
		id = 32643
	case "none":
		id = 0
	}
	w.cursor = 0
	if id != 0 {
		w.cursor, _, _ = pLoadCursor.Call(0, id)
	}
	pSetCursor.Call(w.cursor)
}

// copyFrom reads memory owned by Windows.
func copyFrom(dst unsafe.Pointer, src, n uintptr) {
	p := *(*unsafe.Pointer)(unsafe.Pointer(&src))
	copy(unsafe.Slice((*byte)(dst), n), unsafe.Slice((*byte)(p), n))
}

func (w *window) openClipboard() bool {
	for range 10 { // another program may hold it briefly
		if r, _, _ := pOpenClipboard.Call(w.hwnd); r != 0 {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func (w *window) Clipboard() string {
	if !w.openClipboard() {
		return ""
	}
	defer pCloseClipboard.Call()
	h, _, _ := pGetClipboardData.Call(13) // CF_UNICODETEXT
	if h == 0 {
		return ""
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer pGlobalUnlock.Call(h)
	return strings.ReplaceAll(windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&p))), "\r\n", "\n")
}

func (w *window) SetClipboard(s string) {
	u := utf16.Encode([]rune(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n") + "\x00"))
	if !w.openClipboard() {
		return
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	h, _, _ := pGlobalAlloc.Call(2, uintptr(len(u)*2))
	if h == 0 {
		return
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return
	}
	copy(unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), len(u)), u)
	pGlobalUnlock.Call(h)
	if r, _, _ := pSetClipboardData.Call(13, h); r == 0 {
		pGlobalFree.Call(h)
	}
}

func (w *window) Present(im *image.RGBA, part image.Rectangle) error {
	type header struct {
		Size                   uint32
		W, H                   int32
		Planes, Bits           uint16
		Compression, SizeImage uint32
		XPels, YPels           int32
		Used, Important        uint32
		R, G, B                uint32
	}
	if part = part.Intersect(im.Rect); part.Empty() {
		return nil
	}
	pw, ph := uintptr(part.Dx()), uintptr(part.Dy())
	h := header{Size: 40, W: int32(im.Stride / 4), H: -int32(ph), Planes: 1, Bits: 32, Compression: 3, R: 0xff, G: 0xff00, B: 0xff0000}
	r, _, err := pSetDIBitsToDevice.Call(w.dc, uintptr(part.Min.X), uintptr(part.Min.Y), pw, ph, uintptr(part.Min.X), 0, 0, ph,
		uintptr(unsafe.Pointer(&im.Pix[part.Min.Y*im.Stride])), uintptr(unsafe.Pointer(&h)), 0)
	if r == 0 {
		return fmt.Errorf("SetDIBitsToDevice: %w", err)
	}
	return nil
}

func (w *window) GL() (*GL, error) {
	g, err := w.initGL()
	if err != nil {
		// The pixel format of a window cannot be changed back, so replace it.
		pReleaseDC.Call(w.hwnd, w.dc)
		pDestroyWindow.Call(w.hwnd)
		if e := w.create(); e != nil {
			return nil, errors.Join(err, e)
		}
	}
	return g, err
}

func (w *window) initGL() (*GL, error) {
	if err := opengl32.Load(); err != nil {
		return nil, err
	}
	pfd := struct {
		Size, Version uint16
		Flags         uint32
		Type, Color   byte
		_             [13]byte
		Depth         byte
		_             [16]byte
	}{Size: 40, Version: 1, Flags: 0x4 | 0x20 | 0x1, Color: 32}
	f, _, err := pChoosePixelFormat.Call(w.dc, uintptr(unsafe.Pointer(&pfd)))
	if f == 0 {
		return nil, fmt.Errorf("ChoosePixelFormat: %w", err)
	}
	if r, _, err := pSetPixelFormat.Call(w.dc, f, uintptr(unsafe.Pointer(&pfd))); r == 0 {
		return nil, fmt.Errorf("SetPixelFormat: %w", err)
	}
	old, _, err := pWglCreateContext.Call(w.dc)
	if old == 0 {
		return nil, fmt.Errorf("wglCreateContext: %w", err)
	}
	pWglMakeCurrent.Call(w.dc, old)
	proc := func(name string) uintptr {
		b := append([]byte(name), 0)
		p, _, _ := pWglGetProcAddress.Call(uintptr(unsafe.Pointer(&b[0])))
		if p <= 3 || p == ^uintptr(0) { // OpenGL 1.1 functions are exported directly
			if d := opengl32.NewProc(name); d.Find() == nil {
				return d.Addr()
			}
			return 0
		}
		return p
	}
	fail := func(err error) (*GL, error) {
		pWglMakeCurrent.Call(0, 0)
		pWglDeleteContext.Call(old)
		return nil, err
	}
	create := proc("wglCreateContextAttribsARB")
	if create == 0 {
		return fail(errors.New("OpenGL 3.3 is not supported by the graphics driver"))
	}
	attrs := [...]int32{0x2091, 3, 0x2092, 3, 0x9126, 1, 0} // version 3.3, core profile
	rc, _, _ := syscall.SyscallN(create, w.dc, 0, uintptr(unsafe.Pointer(&attrs[0])))
	if rc == 0 {
		return fail(errors.New("cannot create an OpenGL 3.3 context"))
	}
	pWglMakeCurrent.Call(w.dc, rc)
	pWglDeleteContext.Call(old)
	w.glrc = rc
	if swap := proc("wglSwapIntervalEXT"); swap != 0 {
		syscall.SyscallN(swap, 1)
	}
	return &GL{Proc: proc, Swap: func() error {
		if r, _, err := pSwapBuffers.Call(w.dc); r == 0 {
			return fmt.Errorf("SwapBuffers: %w", err)
		}
		return nil
	}}, nil
}

func (w *window) Alert(msg string) {
	pMessageBox.Call(w.hwnd, uintptr(unsafe.Pointer(utf(msg))), uintptr(unsafe.Pointer(utf(w.title))), 0x40)
}

func (w *window) Confirm(msg string) bool {
	r, _, _ := pMessageBox.Call(w.hwnd, uintptr(unsafe.Pointer(utf(msg))), uintptr(unsafe.Pointer(utf(w.title))), 0x21)
	return r == 1
}

func (w *window) Menu(items []MenuItem, x, y, _ int) (int, bool) {
	m, _, _ := pCreatePopupMenu.Call()
	if m == 0 {
		return -1, false
	}
	defer pDestroyMenu.Call(m)
	for i, it := range items {
		flags := uintptr(0)
		if it.Disabled || it.Header {
			flags |= 1
		}
		if it.Checked {
			flags |= 8
		}
		pAppendMenu.Call(m, flags, uintptr(i+1), uintptr(unsafe.Pointer(utf(strings.ReplaceAll(it.Label, "&", "&&")))))
	}
	p := point{int32(x), int32(y)}
	pClientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&p)))
	r, _, _ := pTrackPopupMenu.Call(m, 0x100, uintptr(p.X), uintptr(p.Y), 0, w.hwnd, 0) // TPM_RETURNCMD
	return int(r) - 1, true
}

func (w *window) ChooseFiles(multiple bool) []string {
	type openFile struct {
		Size               uint32
		Owner, Instance    uintptr
		Filter, CustFilter *uint16
		MaxCust, FilterIdx uint32
		File               *uint16
		MaxFile            uint32
		FileTitle          *uint16
		MaxTitle           uint32
		InitialDir, Title  *uint16
		Flags              uint32
		FileOff, ExtOff    uint16
		DefExt             *uint16
		CustData, Hook     uintptr
		Template           *uint16
		Reserved           uintptr
		Reserved2, FlagsEx uint32
	}
	buf := make([]uint16, 32768)
	o := openFile{Owner: w.hwnd, File: &buf[0], MaxFile: uint32(len(buf)), Flags: 0x80000 | 0x1000 | 0x8} // explorer, must exist, keep directory
	if multiple {
		o.Flags |= 0x200
	}
	o.Size = uint32(unsafe.Sizeof(o))
	if r, _, _ := pGetOpenFileName.Call(uintptr(unsafe.Pointer(&o))); r == 0 {
		return nil
	}
	var parts []string
	for i := 0; i < len(buf) && buf[i] != 0; {
		s := windows.UTF16ToString(buf[i:])
		parts = append(parts, s)
		i += len(utf16.Encode([]rune(s))) + 1
	}
	if len(parts) < 2 {
		return parts
	}
	var out []string
	for _, p := range parts[1:] {
		out = append(out, strings.TrimSuffix(parts[0], `\`)+`\`+p)
	}
	return out
}

func (w *window) Close() {
	if w.closed {
		return
	}
	w.closed = true
	if w.glrc != 0 {
		pWglMakeCurrent.Call(0, 0)
		pWglDeleteContext.Call(w.glrc)
	}
	pReleaseDC.Call(w.hwnd, w.dc)
	pDestroyWindow.Call(w.hwnd)
}
