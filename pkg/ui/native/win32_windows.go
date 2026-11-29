//go:build windows

package native

import (
	"errors"
	"fmt"
	"image"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/cwbudde/vst3go/pkg/ui/native/internal/pixfmt"
)

// maxClipboardUnits bounds the clipboard text in UTF-16 units, matching the
// X11 backend's 64 KiB.
const maxClipboardUnits = 65536

// The window class, the one WndProc callback and the window table are
// shared by every window of this module. GWLP_USERDATA holds a window's ID
// in the table, never a Go pointer.
var (
	win32ClassOnce sync.Once
	win32ClassName *uint16
	win32Module    uintptr
	win32ClassErr  error

	win32Mu       sync.Mutex
	win32Windows  = map[uintptr]*win32Window{}
	win32NextID   uintptr
	win32Creating uintptr // ID of the window CreateWindowExW is creating
	win32Cursors  = map[Cursor]uintptr{}
)

type win32Window struct {
	w      *Window
	id     uintptr
	hwnd   uintptr
	width  int
	height int
	input  InputMask
	popup  bool
	owner  *win32Window // the child that owns a popup
	popups []*Window
	dead   bool
	shown  bool

	frame          []byte // top-down BGRX of the last presented frame
	frameW, frameH int
	frameOK        bool

	presenting bool // our own UpdateWindow paints without EventExpose
	releasing  bool // our own ReleaseCapture loses capture without event
	tracking   bool // TME_LEAVE is armed
	menuOpen   bool // TrackPopupMenuEx is running
	lastMove   [2]uintptr
	moved      bool
	cursor     Cursor
	chars      win32Chars
}

const backendPlatform = HWND

func openBackend(w *Window, platform Platform, parent uintptr, o Options) (backend, error) {
	if platform != backendPlatform {
		return nil, ErrUnsupported
	}
	if r, _, _ := procIsWindow.Call(parent); r == 0 {
		return nil, ErrParentGone
	}
	x := &win32Window{w: w, input: o.Input, width: int(o.Size.Width), height: int(o.Size.Height)}
	if err := x.create(0, wsChild|wsClipSiblings, 0, 0, parent, o.Title); err != nil {
		return nil, err
	}
	// The child stays hidden until its first frame. X11 children get an
	// Expose when mapped, so ask for that frame the same way.
	procPostMessageW.Call(x.hwnd, wmInitialExpose, 0, 0)
	return x, nil
}

func registerClass() error {
	win32ClassOnce.Do(func() {
		proc := windows.NewCallback(win32WndProc)
		var module uintptr
		if r, _, err := procGetModuleHandleExW.Call(
			getModuleHandleExFlagFromAddress|getModuleHandleExFlagUnchangedRefcount, proc,
			uintptr(unsafe.Pointer(&module))); r == 0 {
			win32ClassErr = fmt.Errorf("native: GetModuleHandleExW: %w", err)
			return
		}
		// One class per module, so two plugin DLLs never share a WndProc.
		name := utf16Ptr(fmt.Sprintf("vst3go.native.%x", module))
		arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassEx{Style: csDblClks, WndProc: proc, Instance: module, Cursor: arrow, ClassName: name}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			win32ClassErr = fmt.Errorf("native: RegisterClassExW: %w", err)
			return
		}
		win32ClassName, win32Module = name, module
	})
	return win32ClassErr
}

// create makes the native window and enters x into the window table.
func (x *win32Window) create(exStyle, style uintptr, px, py int, parent uintptr, title string) error {
	if err := registerClass(); err != nil {
		return err
	}
	win32Mu.Lock()
	win32NextID++
	x.id = win32NextID
	win32Windows[x.id] = x
	win32Creating = x.id
	win32Mu.Unlock()
	hwnd, _, err := procCreateWindowExW.Call(exStyle, uintptr(unsafe.Pointer(win32ClassName)),
		uintptr(unsafe.Pointer(utf16Ptr(title))), style, uintptr(px), uintptr(py),
		uintptr(x.width), uintptr(x.height), parent, 0, win32Module, 0)
	win32Mu.Lock()
	win32Creating = 0
	if hwnd == 0 {
		delete(win32Windows, x.id)
	}
	win32Mu.Unlock()
	if hwnd == 0 {
		if r, _, _ := procIsWindow.Call(parent); parent != 0 && r == 0 {
			return ErrParentGone
		}
		return fmt.Errorf("native: CreateWindowExW: %w", err)
	}
	x.hwnd = hwnd
	return nil
}

func lookupWindow(id uintptr) *win32Window {
	win32Mu.Lock()
	defer win32Mu.Unlock()
	return win32Windows[id]
}

// gone reports whether x was destroyed, typically by a handler that closed
// it during a dispatch.
func (x *win32Window) gone() bool { return lookupWindow(x.id) != x }

func win32WndProc(hwnd, msg, wp, lp uintptr) uintptr {
	id, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlpUserData)
	if id == 0 {
		win32Mu.Lock()
		id = win32Creating
		win32Mu.Unlock()
		if id != 0 {
			procSetWindowLongPtrW.Call(hwnd, gwlpUserData, id)
		}
	}
	x := lookupWindow(id)
	if x == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	if x.hwnd == 0 {
		x.hwnd = hwnd
	}
	if r, ok := x.message(uint32(msg), wp, lp); ok {
		return r
	}
	if x.gone() && msg != wmNCDestroy {
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func keyState(vk int) int16 {
	r, _, _ := procGetKeyState.Call(uintptr(vk))
	return int16(r)
}

// message handles one message. It returns false for DefWindowProcW.
func (x *win32Window) message(msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case wmNCDestroy:
		x.dead = true
		win32Mu.Lock()
		delete(win32Windows, x.id)
		win32Mu.Unlock()
		x.forgetPopup()
		x.w.dispatch(Event{Kind: EventDestroyed})
		return 0, false
	case wmEraseBkgnd:
		return 1, true
	case wmPaint:
		var ps paintStruct
		dc, _, _ := procBeginPaint.Call(x.hwnd, uintptr(unsafe.Pointer(&ps)))
		if dc != 0 {
			x.draw(dc)
		}
		procEndPaint.Call(x.hwnd, uintptr(unsafe.Pointer(&ps)))
		if !x.presenting {
			x.w.dispatch(Event{Kind: EventExpose})
		}
		return 0, true
	case wmPrintClient:
		x.draw(wp)
		return 0, true
	case wmSize:
		x.width, x.height = int(uint16(lp)), int(uint16(lp>>16))
		return 0, false
	case wmSetCursor:
		if uint16(lp) == htClient {
			procSetCursor.Call(x.cursorHandle())
			return 1, true
		}
	case wmMouseActivate:
		if x.popup {
			return maNoActivate, true
		}
	case wmMouseMove:
		return 0, x.mouseMove(wp, lp)
	case wmLButtonDown, wmLButtonUp, wmLButtonDblClk, wmRButtonDown, wmRButtonUp, wmRButtonDblClk,
		wmMButtonDown, wmMButtonUp, wmMButtonDblClk, wmXButtonDown, wmXButtonUp, wmXButtonDblClk:
		e, ok := win32Pointer(msg, wp, lp)
		if !ok {
			return 0, false
		}
		x.moved = false
		e.Mods = win32MouseModifiers(e.RawState, keyState)
		consumed := x.w.dispatch(e)
		if msg >= wmXButtonDown && msg <= wmXButtonDblClk {
			return 1, consumed // XBUTTON messages return TRUE when handled
		}
		return 0, consumed
	case wmMouseWheel, wmMouseHWheel:
		pt := win32Pt{X: int32(int16(uint16(lp))), Y: int32(int16(uint16(lp >> 16)))}
		procScreenToClient.Call(x.hwnd, uintptr(unsafe.Pointer(&pt)))
		mk := uint32(wp & 0xffff)
		e := Event{Kind: EventWheel, X: float64(pt.X), Y: float64(pt.Y), Buttons: win32Buttons(mk),
			Mods: win32MouseModifiers(mk, keyState), RawButton: msg, RawState: mk}
		e.WheelX, e.WheelY, e.Precise = win32Wheel(msg, wp)
		return 0, x.w.dispatch(e)
	case wmMouseLeave:
		// A leave can arrive after a newer one ended the tracking.
		tracking := x.tracking
		x.tracking, x.moved = false, false
		if tracking && x.hover() {
			px, py := x.cursorPos()
			x.w.dispatch(Event{Kind: EventPointerLeave, X: float64(px), Y: float64(py),
				Buttons: win32Buttons(win32StateFlags(keyState)), Mods: win32KeyModifiers(keyState),
				RawState: win32StateFlags(keyState)})
		}
		return 0, true
	case wmGetDlgCode:
		if x.input&InputKeyboard != 0 || len(x.popups) > 0 {
			return dlgcWantAllKeys, true
		}
	case wmKeyDown, wmKeyUp, wmSysKeyDown, wmSysKeyUp:
		t := x.keyTarget()
		if t == nil {
			return 0, false
		}
		e := win32KeyEvent(msg, wp, lp, win32KeyModifiers(keyState))
		e.RawState = win32StateFlags(keyState)
		return 0, t.w.dispatch(e)
	case wmChar:
		t := x.keyTarget()
		if t == nil {
			return 0, false
		}
		r, ok := t.chars.feed(uint16(wp))
		if !ok {
			return 0, true
		}
		e, ok := win32CharEvent(r, lp, win32KeyModifiers(keyState))
		if !ok {
			return 0, false
		}
		e.RawState = win32StateFlags(keyState)
		return 0, t.w.dispatch(e)
	case wmSetFocus:
		if x.input&InputKeyboard != 0 {
			x.w.dispatch(Event{Kind: EventFocusIn})
		}
		return 0, true
	case wmKillFocus:
		x.w.dispatch(Event{Kind: EventFocusOut})
		return 0, true
	case wmCaptureChanged:
		if lp != x.hwnd && !x.releasing {
			x.w.dispatch(Event{Kind: EventCaptureLost})
		}
		return 0, true
	case wmCancelMode:
		x.releaseCapture()
		x.w.dispatch(Event{Kind: EventCaptureLost})
		return 0, true
	case wmClipboardRequest:
		x.w.dispatch(x.readClipboard())
		return 0, true
	case wmInitialExpose:
		x.w.dispatch(Event{Kind: EventExpose})
		return 0, true
	}
	return 0, false
}

func (x *win32Window) hover() bool { return x.popup || x.input&InputHover != 0 }

// keyTarget is the window that handles keys arriving at x: its newest
// popup, which never has focus because it does not activate, or x itself
// when it asked for keyboard input.
func (x *win32Window) keyTarget() *win32Window {
	for i := len(x.popups) - 1; i >= 0; i-- {
		if p, ok := x.popups[i].backend.(*win32Window); ok && !p.dead && !x.popups[i].closed {
			return p
		}
	}
	if x.popup || x.input&InputKeyboard != 0 {
		return x
	}
	return nil
}

func (x *win32Window) mouseMove(wp, lp uintptr) bool {
	mk := uint32(wp & 0xffff)
	if !x.hover() && mk&mkButtons == 0 {
		return false
	}
	// Windows repeats WM_MOUSEMOVE for unchanged positions, for example
	// after SetCursor or a window change.
	if x.moved && x.lastMove == [2]uintptr{wp & 0xffff, lp & 0xffffffff} {
		return true
	}
	x.lastMove, x.moved = [2]uintptr{wp & 0xffff, lp & 0xffffffff}, true
	e, _ := win32Pointer(wmMouseMove, wp, lp)
	e.Mods = win32MouseModifiers(mk, keyState)
	if x.hover() && !x.tracking {
		tme := trackMouseEvent{Flags: tmeLeave, Track: x.hwnd}
		tme.Size = uint32(unsafe.Sizeof(tme))
		if r, _, _ := procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme))); r != 0 {
			x.tracking = true
		}
		enter := e
		enter.Kind = EventPointerEnter
		x.w.dispatch(enter)
		if x.gone() {
			return true
		}
	}
	return x.w.dispatch(e)
}

func (x *win32Window) cursorPos() (int32, int32) {
	var pt win32Pt
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procScreenToClient.Call(x.hwnd, uintptr(unsafe.Pointer(&pt)))
	return pt.X, pt.Y
}

// draw paints the cached frame into dc, stretched when the window was
// resized since the frame was presented, or black without a frame.
func (x *win32Window) draw(dc uintptr) {
	if !x.frameOK {
		r := win32Rect{Right: int32(x.width), Bottom: int32(x.height)}
		brush, _, _ := procGetStockObject.Call(blackBrush)
		procFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), brush)
		return
	}
	bi := bitmapInfoHeader{Width: int32(x.frameW), Height: -int32(x.frameH), Planes: 1, BitCount: 32,
		Compression: biRGB}
	bi.Size = uint32(unsafe.Sizeof(bi))
	bits, info := uintptr(unsafe.Pointer(&x.frame[0])), uintptr(unsafe.Pointer(&bi))
	if x.frameW == x.width && x.frameH == x.height {
		procSetDIBitsToDevice.Call(dc, 0, 0, uintptr(x.frameW), uintptr(x.frameH), 0, 0, 0,
			uintptr(x.frameH), bits, info, dibRGBColors)
		return
	}
	procSetStretchBltMode.Call(dc, colorOnColor)
	procStretchDIBits.Call(dc, 0, 0, uintptr(x.width), uintptr(x.height), 0, 0, uintptr(x.frameW),
		uintptr(x.frameH), bits, info, dibRGBColors, srcCopy)
}

func (x *win32Window) present(img *image.RGBA, r image.Rectangle) error {
	if x.dead {
		return ErrParentGone
	}
	width, height := x.width, x.height
	if width <= 0 || height <= 0 {
		return nil
	}
	var dirty *win32Rect
	partial := img.Rect.Dx() == width && img.Rect.Dy() == height && r != img.Rect && x.frameOK &&
		x.frameW == width && x.frameH == height
	if partial {
		bgraRect(x.frame, img, r)
		d := r.Sub(img.Rect.Min)
		dirty = &win32Rect{int32(d.Min.X), int32(d.Min.Y), int32(d.Max.X), int32(d.Max.Y)}
	} else {
		if len(x.frame) != 4*width*height {
			x.frame = make([]byte, 4*width*height)
		}
		if err := pixfmt.BGRA(x.frame, img, width, height); err != nil {
			return err
		}
		x.frameW, x.frameH, x.frameOK = width, height, true
	}
	procInvalidateRect.Call(x.hwnd, uintptr(unsafe.Pointer(dirty)), 0)
	if !x.shown {
		x.shown = true
		if x.popup {
			procShowWindow.Call(x.hwnd, swShowNoActivate)
		} else {
			procShowWindow.Call(x.hwnd, swShowNA)
		}
		if x.gone() {
			return ErrClosed
		}
	}
	// Paint now, so a capture right after Present sees the frame.
	x.presenting = true
	procUpdateWindow.Call(x.hwnd)
	x.presenting = false
	return nil
}

func (x *win32Window) resize(s Size) error {
	if x.dead {
		return ErrParentGone
	}
	if int(s.Width) == x.width && int(s.Height) == x.height {
		return nil
	}
	if r, _, err := procSetWindowPos.Call(x.hwnd, 0, 0, 0, uintptr(s.Width), uintptr(s.Height),
		swpNoMove|swpNoZOrder|swpNoActivate); r == 0 {
		return fmt.Errorf("native: SetWindowPos: %w", err)
	}
	x.width, x.height = int(s.Width), int(s.Height)
	procInvalidateRect.Call(x.hwnd, 0, 0)
	return nil
}

func (x *win32Window) size() Size            { return Size{int32(x.width), int32(x.height)} }
func (x *win32Window) backingScale() float64 { return 1 }
func (x *win32Window) pump(int) int          { return 0 }
func (x *win32Window) setInput(m InputMask)  { x.input = m }

func (x *win32Window) capture() bool {
	if x.dead {
		return false
	}
	procSetCapture.Call(x.hwnd)
	if x.gone() {
		return false
	}
	r, _, _ := procGetCapture.Call()
	return r == x.hwnd
}

func (x *win32Window) releaseCapture() {
	if x.dead {
		return
	}
	if r, _, _ := procGetCapture.Call(); r == x.hwnd {
		x.releasing = true
		procReleaseCapture.Call()
		x.releasing = false
	}
}

func (x *win32Window) focus() {
	if !x.dead {
		procSetFocus.Call(x.hwnd)
	}
}

// allocColor returns the color: GDI presents 8-bit channels as given.
func (*win32Window) allocColor(r, g, b uint8) (red, green, blue uint8) { return r, g, b }

func (x *win32Window) modifiers() (Modifiers, uint32) {
	return win32KeyModifiers(keyState), win32StateFlags(keyState)
}

var win32CursorIDs = map[Cursor]uintptr{
	CursorArrow: idcArrow, CursorHand: idcHand, CursorIBeam: idcIBeam, CursorResizeH: idcSizeWE,
	CursorResizeV: idcSizeNS, CursorCrosshair: idcCross,
}

func (x *win32Window) cursorHandle() uintptr {
	if x.cursor == CursorHidden {
		return 0
	}
	win32Mu.Lock()
	h, ok := win32Cursors[x.cursor]
	win32Mu.Unlock()
	if !ok {
		id, ok := win32CursorIDs[x.cursor]
		if !ok {
			id = defaultIDC
		}
		h, _, _ = procLoadCursorW.Call(0, id)
		win32Mu.Lock()
		win32Cursors[x.cursor] = h
		win32Mu.Unlock()
	}
	return h
}

func (x *win32Window) setCursor(c Cursor) {
	x.cursor = c
	if x.dead {
		return
	}
	// Apply it now when the pointer is over the window or captured by it;
	// otherwise the next WM_SETCURSOR does.
	capture, _, _ := procGetCapture.Call()
	px, py := x.cursorPos()
	if capture == x.hwnd || (px >= 0 && py >= 0 && int(px) < x.width && int(py) < x.height) {
		procSetCursor.Call(x.cursorHandle())
	}
}

func openClipboard(hwnd uintptr) bool {
	// Another application may hold the clipboard for a moment.
	for range 5 {
		if r, _, _ := procOpenClipboard.Call(hwnd); r != 0 {
			return true
		}
		windows.SleepEx(2, false)
	}
	return false
}

func (x *win32Window) setClipboardText(text string) error {
	if x.dead {
		return ErrParentGone
	}
	units := utf16.Encode([]rune(text))
	if text == "" || len(units) > maxClipboardUnits {
		return errors.New("native: clipboard text empty or too long")
	}
	units = append(units, 0)
	if !openClipboard(x.hwnd) {
		return errors.New("native: clipboard busy")
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	size := uintptr(2 * len(units))
	mem, _, err := procGlobalAlloc.Call(gmemMoveable, size)
	if mem == 0 {
		return fmt.Errorf("native: GlobalAlloc: %w", err)
	}
	p, _, err := procGlobalLock.Call(mem)
	if p == 0 {
		procGlobalFree.Call(mem)
		return fmt.Errorf("native: GlobalLock: %w", err)
	}
	procRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&units[0])), size)
	procGlobalUnlock.Call(mem)
	if r, _, err := procSetClipboardData.Call(cfUnicodeText, mem); r == 0 {
		procGlobalFree.Call(mem)
		return fmt.Errorf("native: SetClipboardData: %w", err)
	}
	return nil
}

func (x *win32Window) requestClipboardText() {
	if !x.dead {
		if r, _, _ := procPostMessageW.Call(x.hwnd, wmClipboardRequest, 0, 0); r != 0 {
			return
		}
	}
	x.w.dispatch(Event{Kind: EventClipboard})
}

func (x *win32Window) readClipboard() Event {
	e := Event{Kind: EventClipboard}
	if r, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText); r == 0 || !openClipboard(x.hwnd) {
		return e
	}
	defer procCloseClipboard.Call()
	mem, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if mem == 0 {
		return e
	}
	size, _, _ := procGlobalSize.Call(mem)
	p, _, _ := procGlobalLock.Call(mem)
	if p == 0 {
		return e
	}
	defer procGlobalUnlock.Call(mem)
	n := min(int(size/2), maxClipboardUnits+1)
	if n == 0 {
		return e
	}
	units := make([]uint16, n)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&units[0])), p, uintptr(2*n))
	text := win32ClipboardText(units)
	if len(utf16.Encode([]rune(text))) > maxClipboardUnits {
		return e
	}
	e.Text, e.Ok = text, true
	return e
}

func (x *win32Window) root() uintptr {
	r, _, _ := procGetAncestor.Call(x.hwnd, gaRoot)
	if r == 0 {
		return x.hwnd
	}
	return r
}

func (x *win32Window) openPopup(owner *Window, o PopupOptions) (*Window, error) {
	if x.dead {
		return nil, ErrParentGone
	}
	var pt win32Pt
	if o.AtPointer {
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	} else {
		pt = win32Pt{int32(o.At.X), int32(o.At.Y)}
		procClientToScreen.Call(x.hwnd, uintptr(unsafe.Pointer(&pt)))
	}
	width, height := int32(o.Size.Width), int32(o.Size.Height)
	r := win32Rect{pt.X, pt.Y, pt.X + width, pt.Y + height}
	if mon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNearest); mon != 0 {
		mi := monitorInfo{}
		mi.Size = uint32(unsafe.Sizeof(mi))
		if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			pt.X = max(mi.Work.Left, min(pt.X, mi.Work.Right-width))
			pt.Y = max(mi.Work.Top, min(pt.Y, mi.Work.Bottom-height))
		}
	}
	w := &Window{handler: o.Handler, owner: owner}
	p := &win32Window{w: w, popup: true, owner: x, width: int(width), height: int(height)}
	if err := p.create(wsExToolWindow|wsExTopmost|wsExNoActivate, wsPopup|wsClipChildren,
		int(pt.X), int(pt.Y), x.root(), o.Title); err != nil {
		return nil, err
	}
	w.backend = p
	x.popups = append(x.popups, w)
	p.shown = true
	procShowWindow.Call(p.hwnd, swShowNoActivate)
	if p.gone() {
		return nil, ErrParentGone
	}
	// Capture routes presses outside the popup to it, with outside
	// coordinates, as the X11 pointer grab does.
	procSetCapture.Call(p.hwnd)
	if p.gone() {
		return nil, ErrParentGone
	}
	return w, nil
}

// forgetPopup removes a popup from its owner's list.
func (x *win32Window) forgetPopup() {
	if x.owner == nil {
		return
	}
	for i, p := range x.owner.popups {
		if p == x.w {
			x.owner.popups = append(x.owner.popups[:i], x.owner.popups[i+1:]...)
			break
		}
	}
}

func (x *win32Window) popupMenu(items []MenuItem, at image.Point) (int, error) {
	if x.dead {
		return -1, ErrParentGone
	}
	ids := win32MenuCommands(items)
	cmd := uintptr(0)
	var build func([]MenuItem) uintptr
	build = func(items []MenuItem) uintptr {
		menu, _, _ := procCreatePopupMenu.Call()
		if menu == 0 {
			return 0
		}
		for _, it := range items {
			label := uintptr(unsafe.Pointer(utf16Ptr(it.Label)))
			var flags uintptr = mfString
			if it.Disabled {
				flags |= mfGrayed
			}
			if it.Checked {
				flags |= mfChecked
			}
			switch {
			case it.Separator:
				procAppendMenuW.Call(menu, mfSeparator, 0, 0)
			case len(it.Items) > 0:
				sub := build(it.Items)
				if sub != 0 {
					procAppendMenuW.Call(menu, flags|mfPopup, sub, label)
				}
			default:
				cmd++
				procAppendMenuW.Call(menu, flags, cmd, label)
				if it.Radio && it.Checked {
					procCheckMenuRadioItem.Call(menu, cmd, cmd, cmd, 0) // MF_BYCOMMAND
				}
			}
		}
		return menu
	}
	menu := build(items)
	if menu == 0 {
		return -1, errors.New("native: CreatePopupMenu failed")
	}
	defer procDestroyMenu.Call(menu) // destroys the submenus too
	pt := win32Pt{int32(at.X), int32(at.Y)}
	procClientToScreen.Call(x.hwnd, uintptr(unsafe.Pointer(&pt)))
	x.menuOpen = true
	r, _, _ := procTrackPopupMenuEx.Call(menu, tpmReturnCmd|tpmRightButton|tpmNoNotify,
		uintptr(pt.X), uintptr(pt.Y), x.hwnd, 0)
	x.menuOpen = false
	if x.w.closed || x.gone() {
		return -1, ErrClosed
	}
	if r == 0 || int(r) >= len(ids) {
		return -1, nil
	}
	return ids[r], nil
}

// cancelMenu ends the thread's active menu, which is ours while menuOpen.
func (x *win32Window) cancelMenu() {
	if x.menuOpen {
		procEndMenu.Call()
	}
}

func (x *win32Window) alert(title, text string) error {
	if x.dead {
		return ErrParentGone
	}
	procMessageBoxW.Call(x.root(), uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(unsafe.Pointer(utf16Ptr(title))), mbOK|mbIconInformation)
	if x.w.closed || x.gone() {
		return ErrClosed
	}
	return nil
}

func (x *win32Window) openFile(d FileDialog) (string, bool, error) {
	if x.dead {
		return "", false, ErrParentGone
	}
	file := make([]uint16, maxFilePath)
	ofn := openFileName{Owner: x.root(), File: &file[0], MaxFile: uint32(len(file)),
		Flags: ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir | ofnExplorer}
	ofn.StructSize = uint32(unsafe.Sizeof(ofn))
	if f := win32FilterString(d.Filters); f != nil {
		ofn.Filter, ofn.FilterIndex = &f[0], 1
	}
	if d.Title != "" {
		ofn.Title = utf16Ptr(d.Title)
	}
	if d.Dir != "" {
		ofn.InitialDir = utf16Ptr(d.Dir)
	}
	r, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if x.w.closed || x.gone() {
		return "", false, ErrClosed
	}
	if r == 0 {
		if code, _, _ := procCommDlgExtendedError.Call(); code != 0 {
			return "", false, fmt.Errorf("native: GetOpenFileNameW error %#x", code)
		}
		return "", false, nil
	}
	return windows.UTF16ToString(file), true, nil
}

func (x *win32Window) alive() bool {
	if x.dead {
		return false
	}
	r, _, _ := procIsWindow.Call(x.hwnd)
	return r != 0
}

func (x *win32Window) native() uintptr { return x.hwnd }

func (x *win32Window) close() {
	for _, p := range append([]*Window(nil), x.popups...) {
		p.Close()
	}
	x.popups = nil
	if x.popup {
		x.forgetPopup()
	}
	if !x.dead {
		x.releaseCapture()
		if !x.dead {
			procDestroyWindow.Call(x.hwnd) // WM_NCDESTROY marks x dead
		}
	}
	x.dead = true
	win32Mu.Lock()
	if win32Windows[x.id] == x {
		delete(win32Windows, x.id)
	}
	win32Mu.Unlock()
}
