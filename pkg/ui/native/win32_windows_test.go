//go:build windows

package native

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"runtime"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/cwbudde/vst3go/pkg/ui/uitimer"
)

var (
	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procPeekMessageW           = user32.NewProc("PeekMessageW")
	procTranslateMessage       = user32.NewProc("TranslateMessage")
	procDispatchMessageW       = user32.NewProc("DispatchMessageW")
	procSendMessageW           = user32.NewProc("SendMessageW")
	procGetWindow              = user32.NewProc("GetWindow")
	procSetCursorPos           = user32.NewProc("SetCursorPos")
	procMouseEvent             = user32.NewProc("mouse_event")
	procKeybdEvent             = user32.NewProc("keybd_event")
	procSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	procGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
	procWindowFromPoint        = user32.NewProc("WindowFromPoint")
	procFindWindowW            = user32.NewProc("FindWindowW")
	procGetFocus               = user32.NewProc("GetFocus")
	procGetMenuItemInfoW       = user32.NewProc("GetMenuItemInfoW")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procGetPixel               = gdi32.NewProc("GetPixel")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
)

const (
	wsVisible = 0x10000000
	gwChild   = 5
	wmClose   = 0x0010
)

type testMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      win32Pt
	private uint32
}

// lockThread keeps the test on one OS thread: windows and their messages
// belong to the thread that created them.
func lockThread(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
}

// win32Host plays the DAW: it owns a visible top-level parent window, a
// STATIC like the C reference probes use.
func win32Host(t *testing.T) uintptr {
	t.Helper()
	parent, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))),
		uintptr(unsafe.Pointer(utf16Ptr("native host"))), wsPopup|wsVisible, 20, 20, 400, 300, 0, 0, 0, 0)
	if parent == 0 {
		t.Fatalf("host window: %v", err)
	}
	t.Cleanup(func() { procDestroyWindow.Call(parent) })
	pumpFor(20*time.Millisecond, nil)
	return parent
}

// foreground makes hwnd the foreground window, as the user's click that
// opens an editor's popup does. Windows routes clicks outside a capturing
// window to it only for the foreground thread; a test process on a desktop
// (unlike under Wine) starts in the background. A synthesized Alt press
// lifts the foreground lock for SetForegroundWindow.
func foreground(t *testing.T, hwnd uintptr) {
	t.Helper()
	const vkMenu, keyUp = 0x12, 0x0002
	procKeybdEvent.Call(vkMenu, 0, 0, 0)
	procKeybdEvent.Call(vkMenu, 0, keyUp, 0)
	procSetForegroundWindow.Call(hwnd)
	if !pumpFor(time.Second, func() bool { fg, _, _ := procGetForegroundWindow.Call(); return fg == hwnd }) {
		fg, _, _ := procGetForegroundWindow.Call()
		t.Fatalf("could not make the test window %#x the foreground window (it is %#x)", hwnd, fg)
	}
}

// inputState describes where synthesized input goes, for failure messages.
func inputState(x, y int32) string {
	fg, _, _ := procGetForegroundWindow.Call()
	under, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	return fmt.Sprintf("foreground %#x, window under (%d, %d) %#x, capture %#x", fg, x, y, under, getCapture())
}

func pumpOnce() {
	var m testMsg
	for {
		if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func pumpFor(d time.Duration, done func() bool) bool {
	deadline := time.Now().Add(d)
	for {
		pumpOnce()
		if done != nil && done() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}

func pumpUntilWin(t *testing.T, ok func() bool) {
	t.Helper()
	if !pumpFor(2*time.Second, ok) {
		t.Fatal("timed out waiting for messages")
	}
}

func send(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func getCapture() uintptr { r, _, _ := procGetCapture.Call(); return r }

func win32Pattern(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x + y) % 256), 255})
		}
	}
	return img
}

// grab copies the child's client area with BitBlt from its window DC, as
// the reference probes capture editors.
func grab(t *testing.T, hwnd uintptr, w, h int) []byte {
	t.Helper()
	dc, _, _ := procGetDC.Call(hwnd)
	mem, _, _ := procCreateCompatibleDC.Call(dc)
	bmp, _, _ := procCreateCompatibleBitmap.Call(dc, uintptr(w), uintptr(h))
	if dc == 0 || mem == 0 || bmp == 0 {
		t.Fatal("GDI objects for capture")
	}
	old, _, _ := procSelectObject.Call(mem, bmp)
	if r, _, err := procBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), dc, 0, 0, srcCopy); r == 0 {
		t.Fatalf("BitBlt: %v", err)
	}
	procSelectObject.Call(mem, old)
	bi := bitmapInfoHeader{Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32, Compression: biRGB}
	bi.Size = uint32(unsafe.Sizeof(bi))
	pix := make([]byte, 4*w*h)
	if r, _, err := procGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&pix[0])),
		uintptr(unsafe.Pointer(&bi)), dibRGBColors); int(r) != h {
		t.Fatalf("GetDIBits = %d: %v", r, err)
	}
	procDeleteObject.Call(bmp)
	procDeleteDC.Call(mem)
	procReleaseDC.Call(hwnd, dc)
	return pix
}

func checkPixels(t *testing.T, hwnd uintptr, img *image.RGBA, w, h int, points ...image.Point) {
	t.Helper()
	pix := grab(t, hwnd, w, h)
	for _, p := range points {
		c := img.RGBAAt(p.X*img.Rect.Dx()/w, p.Y*img.Rect.Dy()/h)
		o := pix[4*(p.Y*w+p.X):]
		if o[0] != c.B || o[1] != c.G || o[2] != c.R {
			t.Fatalf("pixel %v = %v, want %v", p, o[:3], c)
		}
	}
	// GetPixel on the window DC, as the smoke host checks.
	dc, _, _ := procGetDC.Call(hwnd)
	defer procReleaseDC.Call(hwnd, dc)
	p := points[0]
	c := img.RGBAAt(p.X*img.Rect.Dx()/w, p.Y*img.Rect.Dy()/h)
	if got, _, _ := procGetPixel.Call(dc, uintptr(p.X), uintptr(p.Y)); uint32(got) != uint32(c.R)|uint32(c.G)<<8|uint32(c.B)<<16 {
		t.Fatalf("GetPixel %v = %#x, want %v", p, got, c)
	}
}

func TestWin32ChildPresentAndEvents(t *testing.T) {
	lockThread(t)
	parent := win32Host(t)
	var events []Event
	w, err := Open(HWND, parent, Options{Size: Size{200, 120}, Title: "probe", Input: InputHover | InputKeyboard,
		Handler: func(w *Window, e Event) bool {
			events = append(events, e)
			if e.Kind == EventPointerDown && e.Button == ButtonLeft && !w.Capture() {
				t.Error("capture failed")
			}
			if e.Kind == EventPointerUp {
				w.ReleaseCapture()
			}
			return true
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	child := w.Native()
	if c, _, _ := procGetWindow.Call(parent, gwChild); c != child {
		t.Fatalf("GW_CHILD = %#x, want %#x", c, child)
	}
	pumpUntilWin(t, func() bool { return hasWinKind(events, EventExpose) })

	img := win32Pattern(200, 120)
	if err := w.Present(img); err != nil {
		t.Fatal(err)
	}
	checkPixels(t, child, img, 200, 120, image.Pt(0, 0), image.Pt(199, 0), image.Pt(57, 91), image.Pt(199, 119))

	// PresentRect repaints only its rectangle.
	img2 := win32Pattern(200, 120)
	for y := 10; y < 20; y++ {
		for x := 30; x < 50; x++ {
			img2.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	img2.SetRGBA(0, 0, color.RGBA{0, 255, 0, 255}) // outside the rectangle: must not show
	if err := w.PresentRect(img2, image.Rect(30, 10, 50, 20)); err != nil {
		t.Fatal(err)
	}
	pix := grab(t, child, 200, 120)
	if o := pix[4*(15*200+40):]; o[2] != 255 || o[1] != 0 || o[0] != 0 {
		t.Fatalf("partial pixel = %v", o[:3])
	}
	if c := img.RGBAAt(0, 0); pix[1] != c.G {
		t.Fatalf("pixel outside the rectangle changed: %v", pix[:3])
	}

	// A press captures synchronously; the drag leaves the window.
	events = nil
	send(child, wmLButtonDown, mkLButton|mkControl, makeLParam(50, 40))
	if getCapture() != child {
		t.Fatal("no capture right after WM_LBUTTONDOWN")
	}
	send(child, wmMouseMove, mkLButton, makeLParam(300, -10))
	send(child, wmLButtonUp, 0, makeLParam(300, -10))
	if getCapture() == child {
		t.Fatal("capture kept after release")
	}
	down := findWin(events, EventPointerDown)
	if down.X != 50 || down.Y != 40 || down.Button != ButtonLeft || down.Mods&ModControl == 0 ||
		!down.Buttons.Has(ButtonLeft) || down.Clicks != 1 || down.RawState != mkLButton|mkControl {
		t.Fatalf("down = %+v", down)
	}
	var dragged bool
	for _, e := range events {
		if e.Kind == EventPointerMove && e.X == 300 && e.Y == -10 && e.Buttons.Has(ButtonLeft) {
			dragged = true
		}
	}
	if !dragged || !hasWinKind(events, EventPointerUp) {
		t.Fatalf("captured drag missing: %+v", events)
	}
	if hasWinKind(events, EventCaptureLost) {
		t.Fatalf("own release reported as capture lost: %+v", events)
	}

	// Double clicks and the X buttons.
	events = nil
	send(child, wmLButtonDblClk, mkLButton, makeLParam(5, 5))
	send(child, wmLButtonUp, 0, makeLParam(5, 5))
	send(child, wmXButtonDown, 2<<16|mkXButton2, makeLParam(6, 7))
	if e := findWin(events, EventPointerDown); e.Clicks != 2 {
		t.Fatalf("double click = %+v", e)
	}
	if e := events[len(events)-1]; e.Kind != EventPointerDown || e.Button != ButtonX2 {
		t.Fatalf("X button = %+v", e)
	}

	// The wheel reports screen coordinates.
	events = nil
	pt := win32Pt{125, 50}
	procClientToScreen.Call(child, uintptr(unsafe.Pointer(&pt)))
	send(child, wmMouseWheel, uintptr(wheelDelta)<<16, makeLParam(int16(pt.X), int16(pt.Y)))
	send(child, wmMouseHWheel, uintptr(uint16(0xffff&-60))<<16, makeLParam(int16(pt.X), int16(pt.Y)))
	if len(events) != 2 || events[0].Kind != EventWheel || events[0].WheelY != 1 || events[0].X != 125 ||
		events[0].Y != 50 || events[0].Precise || events[1].WheelX != -.5 || !events[1].Precise {
		t.Fatalf("wheel = %+v", events)
	}

	// Keys and text.
	events = nil
	if r := send(child, wmGetDlgCode, 0, 0); r != dlgcWantAllKeys {
		t.Fatalf("WM_GETDLGCODE = %#x", r)
	}
	send(child, wmKeyDown, vkLeft, 1)
	send(child, wmKeyDown, vkLeft, 1|1<<30)
	send(child, wmKeyUp, vkLeft, 1|3<<30)
	send(child, wmChar, 'é', 1)
	hi, lo := utf16.EncodeRune('😀')
	send(child, wmChar, uintptr(hi), 1)
	send(child, wmChar, uintptr(lo), 1)
	send(child, wmChar, '\r', 1)
	if len(events) != 5 || events[0].Key != KeyLeft || events[0].Repeat || !events[1].Repeat ||
		events[1].RawKey != vkLeft || events[2].Kind != EventKeyUp || events[3].Rune != 'é' ||
		events[3].Key != KeyNone || events[4].Rune != '😀' {
		t.Fatalf("keys = %+v", events)
	}

	// Focus and capture loss.
	events = nil
	w.Focus()
	if f, _, _ := procGetFocus.Call(); f != child {
		t.Fatalf("focus = %#x", f)
	}
	procSetFocus.Call(parent)
	send(child, wmCancelMode, 0, 0)
	if !hasWinKind(events, EventFocusIn) || !hasWinKind(events, EventFocusOut) || !hasWinKind(events, EventCaptureLost) {
		t.Fatalf("focus events = %+v", events)
	}

	// Hover: enter on the first move, leave once the pointer is elsewhere.
	// The earlier drag armed leave tracking; end it first.
	procSetCursorPos.Call(0, 0)
	send(child, wmMouseLeave, 0, 0)
	events = nil
	send(child, wmMouseMove, 0, makeLParam(10, 10))
	pumpUntilWin(t, func() bool { return hasWinKind(events, EventPointerLeave) })
	if len(events) != 3 || events[0].Kind != EventPointerEnter || events[1].Kind != EventPointerMove ||
		events[1].X != 10 || events[2].Kind != EventPointerLeave {
		t.Fatalf("hover = %+v", events)
	}

	w.SetCursor(CursorHand)
	if err := w.Resize(Size{240, 130}); err != nil || w.Size() != (Size{240, 130}) {
		t.Fatalf("resize: %v %v", err, w.Size())
	}
	var r win32Rect
	procGetClientRect.Call(child, uintptr(unsafe.Pointer(&r)))
	if r.Right != 240 || r.Bottom != 130 {
		t.Fatalf("client = %+v", r)
	}
	// Until the next Present the old frame is stretched.
	pumpFor(20*time.Millisecond, nil)
	checkPixels(t, child, img, 240, 130, image.Pt(120, 65))
	if err := w.Present(win32Pattern(240, 130)); err != nil {
		t.Fatal(err)
	}
	checkPixels(t, child, win32Pattern(240, 130), 240, 130, image.Pt(239, 129), image.Pt(3, 100))
}

func TestWin32HoverOffDropsMoves(t *testing.T) {
	lockThread(t)
	parent := win32Host(t)
	var events []Event
	w, err := Open(HWND, parent, Options{Size: Size{50, 50}, Handler: func(_ *Window, e Event) bool {
		events = append(events, e)
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	pumpFor(10*time.Millisecond, nil)
	events = nil
	send(w.Native(), wmMouseMove, 0, makeLParam(3, 3))
	send(w.Native(), wmMouseMove, mkLButton, makeLParam(4, 4))
	send(w.Native(), wmKeyDown, vkLeft, 1)
	if r := send(w.Native(), wmGetDlgCode, 0, 0); r == dlgcWantAllKeys {
		t.Fatal("keys wanted without InputKeyboard")
	}
	if len(events) != 1 || events[0].Kind != EventPointerMove || events[0].X != 4 {
		t.Fatalf("events = %+v", events)
	}
}

func TestWin32Clipboard(t *testing.T) {
	lockThread(t)
	parent := win32Host(t)
	var pasted Event
	a, err := Open(HWND, parent, Options{Size: Size{50, 50}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(HWND, parent, Options{Size: Size{50, 50}, Handler: func(_ *Window, e Event) bool {
		if e.Kind == EventClipboard {
			pasted = e
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := a.SetClipboardText("Gain 3 dB ÄÖ 😀"); err != nil {
		t.Fatal(err)
	}
	b.RequestClipboardText()
	if pasted.Kind == EventClipboard {
		t.Fatal("clipboard answered synchronously")
	}
	pumpUntilWin(t, func() bool { return pasted.Kind == EventClipboard })
	if !pasted.Ok || pasted.Text != "Gain 3 dB ÄÖ 😀" {
		t.Fatalf("pasted %+v", pasted)
	}
	if err := a.SetClipboardText(""); err == nil {
		t.Fatal("empty clipboard text accepted")
	}
}

func TestWin32PopupAndDestroyedParent(t *testing.T) {
	lockThread(t)
	parent := win32Host(t)
	var destroyed, popupDestroyed bool
	var childEvents []Event
	w, err := Open(HWND, parent, Options{Size: Size{100, 80}, Handler: func(w *Window, e Event) bool {
		childEvents = append(childEvents, e)
		if e.Kind == EventDestroyed {
			destroyed = true
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Present(win32Pattern(100, 80)); err != nil {
		t.Fatal(err)
	}
	foreground(t, parent)
	var presses []Event
	var keys []Event
	p, err := w.OpenPopup(PopupOptions{At: image.Pt(10, 10), Size: Size{60, 40}, Handler: func(_ *Window, e Event) bool {
		switch e.Kind {
		case EventPointerDown:
			presses = append(presses, e)
		case EventKeyDown:
			keys = append(keys, e)
		case EventDestroyed:
			popupDestroyed = true
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	popup := p.Native()
	if getCapture() != popup {
		t.Fatal("popup has no capture")
	}
	if err := p.Present(win32Pattern(60, 40)); err != nil {
		t.Fatal(err)
	}
	checkPixels(t, popup, win32Pattern(60, 40), 60, 40, image.Pt(5, 5), image.Pt(59, 39))
	var pr win32Rect
	child := w.Native()
	pt := win32Pt{10, 10}
	procClientToScreen.Call(child, uintptr(unsafe.Pointer(&pt)))
	procGetClientRect.Call(popup, uintptr(unsafe.Pointer(&pr)))
	origin := win32Pt{}
	procClientToScreen.Call(popup, uintptr(unsafe.Pointer(&origin)))
	if origin != pt || pr.Right != 60 || pr.Bottom != 40 {
		t.Fatalf("popup at %+v size %+v, want %+v", origin, pr, pt)
	}

	// Real input: a press inside and one far outside, which the capture
	// still routes to the popup.
	const leftDown, leftUp = 0x0002, 0x0004
	procSetCursorPos.Call(uintptr(origin.X+5), uintptr(origin.Y+5))
	procMouseEvent.Call(leftDown, 0, 0, 0, 0)
	procMouseEvent.Call(leftUp, 0, 0, 0, 0)
	if !pumpFor(2*time.Second, func() bool { return len(presses) == 1 }) {
		t.Fatalf("press inside the popup did not arrive: %s", inputState(origin.X+5, origin.Y+5))
	}
	procSetCursorPos.Call(uintptr(origin.X+205), uintptr(origin.Y+150))
	procMouseEvent.Call(leftDown, 0, 0, 0, 0)
	procMouseEvent.Call(leftUp, 0, 0, 0, 0)
	if !pumpFor(2*time.Second, func() bool { return len(presses) == 2 }) {
		t.Fatalf("press outside the popup did not arrive: %s", inputState(origin.X+205, origin.Y+150))
	}
	if presses[0].X != 5 || presses[0].Y != 5 || presses[1].X != 205 || presses[1].Y != 150 {
		t.Fatalf("popup presses = %+v", presses)
	}

	// Keys arriving at the focused child go to the popup.
	childEvents = nil
	send(child, wmKeyDown, vkEscape, 1)
	if len(keys) != 1 || keys[0].Key != KeyEscape || hasWinKind(childEvents, EventKeyDown) {
		t.Fatalf("popup keys = %+v, child %+v", keys, childEvents)
	}
	p.Close()
	p.Close()
	if r, _, _ := procIsWindow.Call(popup); r != 0 {
		t.Fatal("popup window survived Close")
	}

	// A second popup closes with its owner's parent.
	p2, err := w.OpenPopup(PopupOptions{AtPointer: true, Size: Size{20, 20}, Handler: func(_ *Window, e Event) bool {
		if e.Kind == EventDestroyed {
			popupDestroyed = true
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer p2.Close()

	// The host destroys its parent without removing the view.
	procDestroyWindow.Call(parent)
	if !destroyed {
		t.Fatal("no EventDestroyed when the parent was destroyed")
	}
	if !popupDestroyed {
		t.Fatal("owned popup outlived the host window")
	}
	if w.Alive() || p2.Alive() {
		t.Fatal("child alive after parent destroyed")
	}
	if err := w.Present(win32Pattern(100, 80)); err == nil {
		t.Fatal("present after destroy succeeded")
	}
	w.Close()
	w.Close()
}

func TestWin32CloseFromHandler(t *testing.T) {
	lockThread(t)
	parent := win32Host(t)
	var after []Event
	w, err := Open(HWND, parent, Options{Size: Size{40, 40}, Handler: func(w *Window, e Event) bool {
		if w.Native() == 0 {
			after = append(after, e)
		}
		if e.Kind == EventPointerDown {
			w.Capture()
			w.Close() // DestroyWindow nests WM_NCDESTROY inside this dispatch
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	child := w.Native()
	send(child, wmLButtonDown, mkLButton, makeLParam(1, 1))
	send(child, wmMouseMove, mkLButton, makeLParam(2, 2))
	if r, _, _ := procIsWindow.Call(child); r != 0 || w.Alive() || len(after) != 0 {
		t.Fatalf("closed from handler: window %d, events after close %+v", r, after)
	}
	if getCapture() == child {
		t.Fatal("dead child keeps capture")
	}
	w.Close()
}

func TestWin32MenuAlertDialog(t *testing.T) {
	lockThread(t)
	parent := win32Host(t)
	w, err := Open(HWND, parent, Options{Size: Size{100, 80}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Present(win32Pattern(100, 80)); err != nil {
		t.Fatal(err)
	}
	// later runs f from a UI timer while a nested loop is open.
	later := func(f func() bool) func() {
		var stop func()
		stop, err := uitimer.Start(30*time.Millisecond, func() {
			if f() {
				stop()
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		return stop
	}
	items := []MenuItem{{ID: 7, Label: "Seven"}, {Separator: true},
		{Label: "More", Items: []MenuItem{{ID: 9, Label: "Nine", Checked: true}}}, {ID: 3, Label: "Off", Disabled: true},
		{ID: 5, Label: "Five", Checked: true, Radio: true}}

	var checks [2]uint32 // fType|fState of "Seven" and "Five"
	stop := later(func() bool {
		open, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(utf16Ptr("#32768"))), 0)
		if open == 0 {
			return false
		}
		menu := send(open, 0x01E1, 0, 0) // MN_GETHMENU
		for i, pos := range []uintptr{0, 4} {
			info := menuItemInfo{Mask: 0x100 | 0x1} // MIIM_FTYPE | MIIM_STATE
			info.Size = uint32(unsafe.Sizeof(info))
			procGetMenuItemInfoW.Call(menu, pos, 1, uintptr(unsafe.Pointer(&info)))
			checks[i] = info.Type | info.State
		}
		procEndMenu.Call()
		return true
	})
	id, err := w.PopupMenu(items, image.Pt(5, 5))
	stop()
	if id != -1 || err != nil {
		t.Fatalf("dismissed menu = %d, %v", id, err)
	}
	const radioCheck, checked = 0x200, 0x8 // MFT_RADIOCHECK, MFS_CHECKED
	if checks[0]&(radioCheck|checked) != 0 || checks[1]&(radioCheck|checked) != radioCheck|checked {
		t.Fatalf("menu item type|state = %#x, %#x; want plain and radio-checked", checks[0], checks[1])
	}
	w.CancelMenu() // no menu open: nothing to end
	stop = later(func() bool { w.CancelMenu(); return true })
	id, err = w.PopupMenu(items, image.Pt(5, 5))
	stop()
	if id != -1 || err != nil || !w.Alive() {
		t.Fatalf("cancelled menu = %d, %v, alive %v", id, err, w.Alive())
	}

	stop = later(func() bool { title := utf16Ptr("vst3go alert"); return closeDialog(title) })
	if err := w.Alert("vst3go alert", "hello"); err != nil {
		t.Fatalf("alert: %v", err)
	}
	stop()

	stop = later(func() bool { return closeDialog(utf16Ptr("vst3go open")) })
	path, ok, err := w.OpenFile(FileDialog{Title: "vst3go open", Filters: []FileFilter{{"Wave", "*.wav"}}})
	stop()
	if path != "" || ok || err != nil {
		t.Fatalf("cancelled dialog = %q %v %v", path, ok, err)
	}

	// Closing the window inside the menu loop reports ErrClosed.
	stop = later(func() bool { w.Close(); procEndMenu.Call(); return true })
	id, err = w.PopupMenu(items, image.Pt(5, 5))
	stop()
	if id != -1 || !errors.Is(err, ErrClosed) {
		t.Fatalf("menu closed meanwhile = %d, %v", id, err)
	}
}

// menuItemInfo is MENUITEMINFOW.
type menuItemInfo struct {
	Size, Mask, Type, State, ID uint32
	SubMenu, Checked, Unchecked uintptr
	ItemData                    uintptr
	TypeData                    *uint16
	Cch                         uint32
	Item                        uintptr
}

func closeDialog(title *uint16) bool {
	dlg, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(title)))
	if dlg == 0 {
		return false
	}
	procPostMessageW.Call(dlg, wmClose, 0, 0)
	return true
}

func TestWin32DeadParent(t *testing.T) {
	lockThread(t)
	parent := win32Host(t)
	if _, err := Open(HWND, 0x7ffffff0, Options{Size: Size{10, 10}}); err != ErrParentGone {
		t.Fatalf("dead parent: %v", err)
	}
	if _, err := Open(X11, parent, Options{Size: Size{10, 10}}); err != ErrUnsupported {
		t.Fatalf("X11 on Windows: %v", err)
	}
}

func hasWinKind(events []Event, k EventKind) bool { return findWin(events, k).Kind == k }

func findWin(events []Event, k EventKind) Event {
	for _, e := range events {
		if e.Kind == k {
			return e
		}
	}
	return Event{}
}

func TestAllocColorKeepsColors(t *testing.T) {
	var b backend = (*win32Window)(nil)
	for _, c := range [][3]uint8{{0, 0, 0}, {245, 245, 245}, {1, 128, 255}} {
		if r, g, bl := b.allocColor(c[0], c[1], c[2]); [3]uint8{r, g, bl} != c {
			t.Errorf("allocColor(%v) = %d %d %d", c, r, g, bl)
		}
	}
}
