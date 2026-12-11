//go:build darwin

package native

// Run on a Mac with a window server session:
//
//	go test ./pkg/ui/native/            (CGO_ENABLED=0 and =1)
//
// AppKit must run on the main thread. init locks the main goroutine to it,
// TestMain keeps that goroutine serving onMain, and m.Run runs elsewhere.

import (
	"errors"
	"image"
	"image/color"
	"math"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/cwbudde/vst3go/pkg/ui/uitimer"
)

func init() { runtime.LockOSThread() }

var mainQueue = make(chan func())

func TestMain(m *testing.M) {
	done := make(chan int)
	go func() { done <- m.Run() }()
	for {
		select {
		case f := <-mainQueue:
			f()
		case code := <-done:
			os.Exit(code)
		}
	}
}

// onMain runs f on the main thread inside an autorelease pool. Use t.Error
// in f, never t.Fatal: Goexit must not run on the main goroutine.
func onMain(f func()) {
	ch := make(chan struct{})
	mainQueue <- func() {
		defer close(ch)
		defer cocoaPool()()
		f()
	}
	<-ch
}

var (
	testOnce       sync.Once
	testErr        error
	clsNSWindow    objc.Class
	clsNSApp       objc.Class
	runInMode      func(mode uintptr, seconds float64, returnAfterSource bool) int32
	defaultMode    uintptr
	scrollEvent2   func(source uintptr, units, count uint32, w1, w2, w3 int32) uintptr
	mouseEventWith func(cls objc.ID, sel objc.SEL, t uint64, loc cgPoint, flags uint64, ts float64, wn int64,
		ctx objc.ID, en, clicks int64, pressure float32) objc.ID
	keyEventWith func(cls objc.ID, sel objc.SEL, t uint64, loc cgPoint, flags uint64, ts float64, wn int64,
		ctx, chars, ignoring objc.ID, repeat bool, code uint16) objc.ID
	msgRectID func(id objc.ID, sel objc.SEL, r cgRect, arg objc.ID)
)

func setupCocoaTest(t *testing.T) {
	t.Helper()
	testOnce.Do(func() {
		onMain(func() {
			if testErr = cocoaLoad(); testErr != nil {
				return
			}
			clsNSWindow, clsNSApp = objc.GetClass("NSWindow"), objc.GetClass("NSApplication")
			cocoaClassSend(clsNSApp, objc.RegisterName("sharedApplication"))
			cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW)
			if err != nil {
				testErr = err
				return
			}
			purego.RegisterLibFunc(&runInMode, cf, "CFRunLoopRunInMode")
			mode, err := cocoaGlobal(cf, "kCFRunLoopDefaultMode")
			if err != nil {
				testErr = err
				return
			}
			defaultMode = uintptr(mode)
			if cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW); err == nil {
				if sym, err := purego.Dlsym(cg, "CGEventCreateScrollWheelEvent2"); err == nil {
					purego.RegisterFunc(&scrollEvent2, sym) // macOS 13+; the classic one is variadic
				}
			}
			lobjc, _ := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW)
			send, _ := purego.Dlsym(lobjc, "objc_msgSend")
			purego.RegisterFunc(&mouseEventWith, send)
			purego.RegisterFunc(&keyEventWith, send)
			purego.RegisterFunc(&msgRectID, send)
		})
	})
	if testErr != nil {
		t.Fatal(testErr)
	}
}

func spin(seconds float64) { runInMode(defaultMode, seconds, false) }

// spinUntil runs the main run loop until ok or a second passes.
func spinUntil(ok func() bool) bool {
	deadline := time.Now().Add(time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			return false
		}
		spin(0.01)
	}
	return true
}

type testHost struct {
	window, parent objc.ID
	events         []Event
	captured       bool
	consumeKeys    bool
}

func newTestHost() *testHost {
	h := &testHost{consumeKeys: true}
	h.window = msgInitPanel(cocoaAlloc(clsNSWindow), selInitPanel, cgRect{X: 200, Y: 200, W: 240, H: 180}, 0,
		cocoaBackingBuffered, false)
	h.window.Send(selSetReleasedClose, false)
	h.parent = h.window.Send(objc.RegisterName("contentView"))
	return h
}

func (h *testHost) close() {
	h.window.Send(selOrderOut, objc.ID(0))
	cocoaRelease(h.window)
}

func (h *testHost) handler(w *Window, e Event) bool {
	h.events = append(h.events, e)
	if e.Kind == EventPointerDown {
		h.captured = w.Capture()
	}
	return (e.Kind == EventKeyDown || e.Kind == EventKeyUp) && h.consumeKeys
}

func (h *testHost) take() []Event {
	e := h.events
	h.events = nil
	return e
}

var mouseSelectors = map[uint64]objc.SEL{
	cocoaLeftMouseDown: selMouseDown, cocoaLeftMouseDragged: selMouseDragged, cocoaLeftMouseUp: selMouseUp,
	cocoaRightMouseDown: selRightMouseDown, cocoaRightMouseDragged: selRightMouseDragged,
	cocoaRightMouseUp: selRightMouseUp,
}

// mouse sends a synthesized event straight to the view, as the
// editor-cocoa-host capture harness does.
func mouse(view objc.ID, typ uint64, x, y float64, flags uint64) {
	defer cocoaPool()()
	win := view.Send(selWindow)
	loc := msgPointConv(view, selConvertToView, cgPoint{X: x, Y: y}, 0)
	wn := int64(msgU(win, objc.RegisterName("windowNumber")))
	ev := mouseEventWith(objc.ID(clsNSEvent),
		objc.RegisterName("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:"),
		typ, loc, flags, 0, wn, 0, 0, 1, 1)
	view.Send(mouseSelectors[typ], ev)
}

func key(view objc.ID, typ uint64, code uint16, chars string, flags uint64) {
	defer cocoaPool()()
	ev := keyEvent(view.Send(selWindow), typ, code, chars, flags)
	if typ == cocoaKeyDown {
		view.Send(selKeyDown, ev)
	} else {
		view.Send(selKeyUp, ev)
	}
}

// keyEvent returns an autoreleased key event of the window.
func keyEvent(window objc.ID, typ uint64, code uint16, chars string, flags uint64) objc.ID {
	wn := int64(msgU(window, objc.RegisterName("windowNumber")))
	s := cocoaString(chars)
	return keyEventWith(objc.ID(clsNSEvent),
		objc.RegisterName("keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:"),
		typ, cgPoint{}, flags, 0, wn, 0, s, s, false, code)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestCocoaWrongThread(t *testing.T) {
	setupCocoaTest(t)
	// This goroutine cannot run on the main thread, which init locked.
	_, err := Open(NSView, 1, Options{Size: Size{10, 10}})
	if !errors.Is(err, ErrWrongThread) {
		t.Fatalf("Open off the main thread: %v, want ErrWrongThread", err)
	}
}

func TestCocoaWindow(t *testing.T) {
	setupCocoaTest(t)
	onMain(func() { cocoaWindowTest(t) })
}

func cocoaWindowTest(t *testing.T) {
	h := newTestHost()
	defer h.close()
	if _, err := Open(X11, uintptr(h.parent), Options{Size: Size{10, 10}}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("X11 platform on macOS: %v", err)
	}
	w, err := Open(NSView, uintptr(h.parent), Options{Size: Size{200, 100}, Input: InputHover | InputKeyboard,
		Handler: h.handler})
	if err != nil {
		t.Errorf("Open: %v", err)
		return
	}
	view := objc.ID(w.Native())
	if view.Send(selSuperview) != h.parent {
		t.Error("child is not a subview of the parent")
	}
	if f := msgRect(view, selFrame); f != (cgRect{X: 0, Y: 80, W: 200, H: 100}) {
		t.Errorf("child frame %+v, want top-left in the unflipped parent", f)
	}
	if !msgBool(view, selIsFlipped) || !w.Alive() || w.Size() != (Size{200, 100}) {
		t.Error("flipped, alive or size wrong")
	}
	scale := w.BackingScale()
	bs := w.BackingSize()
	if scale < 1 || bs != image.Pt(int(200*scale+0.5), int(100*scale+0.5)) {
		t.Errorf("backing scale %v size %v", scale, bs)
	}

	// Present quadrants and read them back like the capture harness.
	img := image.NewRGBA(image.Rectangle{Max: bs})
	for y := range bs.Y {
		for x := range bs.X {
			c := color.RGBA{255, 0, 0, 255}
			switch {
			case x >= bs.X/2 && y < bs.Y/2:
				c = color.RGBA{0, 255, 0, 255}
			case x < bs.X/2 && y >= bs.Y/2:
				c = color.RGBA{0, 0, 255, 255}
			case x >= bs.X/2:
				c = color.RGBA{255, 255, 255, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	if err := w.Present(img); err != nil {
		t.Errorf("Present: %v", err)
	}
	checkCapture(t, view, [4][3]int{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {1, 1, 1}})
	// A half-size frame is stretched.
	small := image.NewRGBA(image.Rect(0, 0, 2, 2))
	small.SetRGBA(0, 0, color.RGBA{0, 0, 255, 255})
	small.SetRGBA(1, 0, color.RGBA{0, 0, 255, 255})
	if err := w.Present(small); err != nil {
		t.Errorf("Present small: %v", err)
	}
	checkCapture(t, view, [4][3]int{{0, 0, 1}, {0, 0, 1}, {0, 0, 0}, {0, 0, 0}})

	// Pointer input, including the harness's shift-drag.
	mouse(view, cocoaLeftMouseDown, 20, 30, cocoaFlagShift)
	mouse(view, cocoaLeftMouseDragged, 25, 40, cocoaFlagShift)
	mouse(view, cocoaLeftMouseUp, 25, 40, 0)
	ev := h.take()
	if len(ev) != 3 {
		t.Errorf("drag events: %+v", ev)
	} else {
		d, m, u := ev[0], ev[1], ev[2]
		if d.Kind != EventPointerDown || d.Button != ButtonLeft || !near(d.X, 20) || !near(d.Y, 30) ||
			d.Mods != ModShift || d.Clicks != 1 || d.RawState&cocoaFlagShift == 0 {
			t.Errorf("down %+v", d)
		}
		if m.Kind != EventPointerMove || !m.Buttons.Has(ButtonLeft) || !near(m.X, 25) || !near(m.Y, 40) {
			t.Errorf("drag %+v", m)
		}
		if u.Kind != EventPointerUp || u.Button != ButtonLeft || !near(u.Y, 40) {
			t.Errorf("up %+v", u)
		}
	}
	if !h.captured || w.Capture() {
		t.Error("capture should hold exactly while a button is down")
	}
	mouse(view, cocoaRightMouseDown, 5, 6, cocoaFlagControl)
	mouse(view, cocoaRightMouseUp, 5, 6, 0)
	if ev := h.take(); len(ev) != 2 || ev[0].Button != ButtonRight || ev[0].Mods != ModControl || ev[1].Button != ButtonRight {
		t.Errorf("right button: %+v", ev)
	}

	if scrollEvent2 != nil {
		ref := scrollEvent2(0, 1, 1, 1, 0, 0) // kCGScrollEventUnitLine, one line up
		ns := cocoaClassSend(clsNSEvent, objc.RegisterName("eventWithCGEvent:"), objc.ID(ref))
		view.Send(selScrollWheel, ns)
		cfRelease(ref)
		if ev := h.take(); len(ev) != 1 || ev[0].Kind != EventWheel || ev[0].WheelY <= 0 || ev[0].Precise {
			t.Errorf("wheel: %+v", ev)
		}
	}

	key(view, cocoaKeyDown, 0x00, "a", 0)
	key(view, cocoaKeyDown, 0x7b, "", 0)
	key(view, cocoaKeyUp, 0x7b, "", 0)
	if ev := h.take(); len(ev) != 3 || ev[0].Rune != 'a' || ev[0].Key != KeyNone || ev[1].Key != KeyLeft ||
		ev[1].Rune != 0 || ev[1].RawKey != 0x7b || ev[2].Kind != EventKeyUp {
		t.Errorf("keys: %+v", ev)
	}

	// Focus, and the window resigning key during a drag, as the harness
	// checks: the drag ends with CaptureLost, then FocusOut.
	w.Focus()
	if ev := h.take(); len(ev) != 1 || ev[0].Kind != EventFocusIn {
		t.Errorf("focus: %+v", ev)
	}
	mouse(view, cocoaLeftMouseDown, 20, 30, 0)
	h.take()
	cocoaClassSend(clsNSNotificationCenter, selDefaultCenter).Send(
		objc.RegisterName("postNotificationName:object:"), cocoaResignKeyName, h.window)
	if ev := h.take(); len(ev) != 2 || ev[0].Kind != EventCaptureLost || ev[1].Kind != EventFocusOut {
		t.Errorf("resign key: %+v", ev)
	}
	if w.Capture() {
		t.Error("capture survived the window resigning key")
	}

	cocoaClipboardTest(t, w, h)
	owned := cocoaPopupTest(t, w, h, view)

	w.SetCursor(CursorHand)
	w.SetCursor(CursorHidden)
	w.SetCursor(CursorArrow)
	_ = w.Modifiers()

	if err := w.Resize(Size{120, 60}); err != nil {
		t.Errorf("Resize: %v", err)
	}
	if f := msgRect(view, selFrame); f != (cgRect{X: 0, Y: 120, W: 120, H: 60}) {
		t.Errorf("resized frame %+v", f)
	}

	w.Close()
	w.Close()
	if n := msgU(h.parent.Send(objc.RegisterName("subviews")), objc.RegisterName("count")); n != 0 {
		t.Errorf("%d subviews left after Close", n)
	}
	if w.Alive() || w.Present(img) != ErrClosed {
		t.Error("closed window still usable")
	}
	if owned != nil && owned.Alive() {
		t.Error("popup outlived its owner")
	}
}

// checkCapture renders the view offscreen and compares the dominant colour
// of each quadrant (TL, TR, BL, BR). Colour management may shift values, so
// it only checks which channels are high.
func checkCapture(t *testing.T, view objc.ID, want [4][3]int) {
	t.Helper()
	bounds := msgRect(view, selBounds)
	rep := msgInitRect(view, objc.RegisterName("bitmapImageRepForCachingDisplayInRect:"), bounds)
	if rep == 0 {
		t.Error("no bitmap rep")
		return
	}
	msgRectID(view, objc.RegisterName("cacheDisplayInRect:toBitmapImageRep:"), bounds, rep)
	// The cache is in the display's colour space (Display P3 on recent
	// Macs); the frame was presented as sRGB, so read it back as sRGB.
	srgb := cocoaClassSend(objc.GetClass("NSColorSpace"), objc.RegisterName("sRGBColorSpace"))
	if conv := rep.Send(objc.RegisterName("bitmapImageRepByConvertingToColorSpace:renderingIntent:"), srgb, 0); conv != 0 {
		rep = conv
	}
	pw := int64(msgU(rep, objc.RegisterName("pixelsWide")))
	ph := int64(msgU(rep, objc.RegisterName("pixelsHigh")))
	alphaFirst := msgU(rep, objc.RegisterName("bitmapFormat"))&1 != 0
	for i, at := range [4][2]int64{{pw / 4, ph / 4}, {3 * pw / 4, ph / 4}, {pw / 4, 3 * ph / 4}, {3 * pw / 4, 3 * ph / 4}} {
		var px [5]uint64
		rep.Send(objc.RegisterName("getPixel:atX:y:"), &px[0], at[0], at[1])
		rgb := px[:3]
		if alphaFirst {
			rgb = px[1:4]
		}
		for ch := range 3 {
			high := rgb[ch] > 160
			low := rgb[ch] < 96
			if (want[i][ch] == 1 && !high) || (want[i][ch] == 0 && !low) {
				t.Errorf("quadrant %d pixel %v, want channels %v", i, rgb, want[i])
				break
			}
		}
	}
}

func cocoaClipboardTest(t *testing.T, w *Window, h *testHost) {
	pb := cocoaClassSend(clsNSPasteboard, selGeneralPboard)
	saved := pb.Send(selStringForType, cocoaPasteboardType)
	had, old := saved != 0, cocoaGoString(saved)
	defer func() {
		if had {
			pb.Send(selClearContents)
			pb.Send(selSetStringForType, cocoaString(old), cocoaPasteboardType)
		}
	}()
	const text = "vst3go native ✓"
	if err := w.SetClipboardText(text); err != nil {
		t.Errorf("SetClipboardText: %v", err)
	}
	h.take()
	w.RequestClipboardText()
	w.RequestClipboardText() // coalesces
	if len(h.events) != 0 {
		t.Error("clipboard answered synchronously")
	}
	spinUntil(func() bool { return len(h.events) > 0 })
	spin(0.02)
	if ev := h.take(); len(ev) != 1 || ev[0].Kind != EventClipboard || !ev[0].Ok || ev[0].Text != text {
		t.Errorf("clipboard: %+v", ev)
	}
}

// cocoaPopupTest leaves one popup open, for the owner's Close to close.
func cocoaPopupTest(t *testing.T, w *Window, h *testHost, view objc.ID) *Window {
	var pev []Event
	p, err := w.OpenPopup(PopupOptions{At: image.Pt(10, 10), Size: Size{60, 40},
		Handler: func(_ *Window, e Event) bool { pev = append(pev, e); return true }})
	if err != nil {
		t.Errorf("OpenPopup: %v", err)
		return nil
	}
	pview := objc.ID(p.Native())
	panel := pview.Send(selWindow)
	if !msgBool(panel, selIsKindOfClass, objc.ID(clsNSPanel)) || msgU(panel, objc.RegisterName("level")) != cocoaPopUpMenuLevel {
		t.Error("popup is not a pop-up-menu-level panel")
	}
	if p.Size() != (Size{60, 40}) {
		t.Errorf("popup size %v", p.Size())
	}
	if err := p.Present(image.NewRGBA(image.Rect(0, 0, 60, 40))); err != nil {
		t.Errorf("popup Present: %v", err)
	}
	// A press on the owner goes to the popup, in popup coordinates.
	f := msgRect(panel, selFrame)
	pt := msgPointConv(view, selConvertToView, cgPoint{X: 5, Y: 5}, 0)
	scr := msgRectConv(view.Send(selWindow), selRectToScreen, cgRect{X: pt.X, Y: pt.Y})
	wantX, wantY := scr.X-f.X, f.Y+f.H-scr.Y
	h.take()
	mouse(view, cocoaLeftMouseDown, 5, 5, 0)
	mouse(view, cocoaLeftMouseUp, 5, 5, 0)
	if len(h.events) != 0 {
		t.Errorf("owner got input while the popup was open: %+v", h.events)
	}
	if len(pev) != 2 || pev[0].Kind != EventPointerDown || !near(pev[0].X, wantX) || !near(pev[0].Y, wantY) {
		t.Errorf("popup outside press: %+v, want at %v,%v", pev, wantX, wantY)
	}
	pev = nil
	key(view, cocoaKeyDown, 0x35, "\x1b", 0)
	if len(pev) != 1 || pev[0].Key != KeyEscape {
		t.Errorf("popup key: %+v", pev)
	}
	p.Close()
	p.Close()
	mouse(view, cocoaLeftMouseDown, 5, 5, 0)
	mouse(view, cocoaLeftMouseUp, 5, 5, 0)
	if ev := h.take(); len(ev) != 2 {
		t.Errorf("owner input after popup close: %+v", ev)
	}
	p2, err := w.OpenPopup(PopupOptions{AtPointer: true, Size: Size{20, 20}})
	if err != nil {
		t.Errorf("OpenPopup at pointer: %v", err)
		return nil
	}
	return p2
}

func TestCocoaPopupMenuClosedDuringTracking(t *testing.T) {
	setupCocoaTest(t)
	onMain(func() {
		h := newTestHost()
		defer h.close()
		h.window.Send(selOrderFront, objc.ID(0))
		w, err := Open(NSView, uintptr(h.parent), Options{Size: Size{100, 100}, Handler: h.handler})
		if err != nil {
			t.Errorf("Open: %v", err)
			return
		}
		// The timer closes the window inside the menu's nested loop; close
		// cancels tracking and the menu must report no choice.
		var stop func()
		stop, err = uitimer.Start(200*time.Millisecond, func() {
			stop()
			w.Close()
		})
		if err != nil {
			t.Errorf("uitimer: %v", err)
			return
		}
		id, err := w.PopupMenu([]MenuItem{{ID: 7, Label: "Seven"}, {Separator: true},
			{Label: "More", Items: []MenuItem{{ID: 8, Label: "Eight", Checked: true}}}}, image.Pt(10, 10))
		if id != -1 || err != nil {
			t.Errorf("PopupMenu after close: %d, %v", id, err)
		}
		w.Close()
		stop()
	})
}

func TestCocoaCancelMenu(t *testing.T) {
	setupCocoaTest(t)
	onMain(func() {
		h := newTestHost()
		defer h.close()
		h.window.Send(selOrderFront, objc.ID(0))
		w, err := Open(NSView, uintptr(h.parent), Options{Size: Size{100, 100}, Handler: h.handler})
		if err != nil {
			t.Errorf("Open: %v", err)
			return
		}
		defer w.Close()
		w.CancelMenu() // no menu open
		var stop func()
		stop, err = uitimer.Start(200*time.Millisecond, func() {
			stop()
			w.CancelMenu()
		})
		if err != nil {
			t.Errorf("uitimer: %v", err)
			return
		}
		id, err := w.PopupMenu([]MenuItem{{ID: 7, Label: "&Seven"}, {ID: 8, Label: "E&ight"}}, image.Pt(10, 10))
		stop()
		if id != -1 || err != nil || !w.Alive() {
			t.Errorf("cancelled menu: %d, %v, alive %v", id, err, w.Alive())
		}
	})
}

func TestCocoaUITimer(t *testing.T) {
	setupCocoaTest(t)
	onMain(func() {
		n := 0
		stop, err := uitimer.Start(20*time.Millisecond, func() { n++ })
		if err != nil {
			t.Errorf("Start: %v", err)
			return
		}
		spinUntil(func() bool { return n >= 3 })
		stop()
		stop()
		got := n
		spin(0.1)
		if got < 3 || n != got {
			t.Errorf("ticks %d then %d after stop", got, n)
		}
		self := 0
		var stopSelf func()
		stopSelf, err = uitimer.Start(10*time.Millisecond, func() { self++; stopSelf() })
		if err != nil {
			t.Errorf("Start: %v", err)
			return
		}
		spin(0.15)
		if self != 1 {
			t.Errorf("self-stopping timer ticked %d times", self)
		}
	})
}

func TestAllocColorKeepsColors(t *testing.T) {
	var b backend = (*cocoaWindow)(nil)
	for _, c := range [][3]uint8{{0, 0, 0}, {245, 245, 245}, {1, 128, 255}} {
		if r, g, bl := b.allocColor(c[0], c[1], c[2]); [3]uint8{r, g, bl} != c {
			t.Errorf("allocColor(%v) = %d %d %d", c, r, g, bl)
		}
	}
}

// equivalent sends a key to the window as NSApplication does before the
// menus, and reports whether a view took it.
func equivalent(window objc.ID, code uint16, chars string, flags uint64) bool {
	defer cocoaPool()()
	ev := keyEvent(window, cocoaKeyDown, code, chars, flags)
	return msgBool(window, objc.RegisterName("performKeyEquivalent:"), ev)
}

func TestCocoaKeyEquivalent(t *testing.T) {
	setupCocoaTest(t)
	onMain(func() {
		h := newTestHost()
		defer h.close()
		var got []Event
		var use, closing bool
		w, err := Open(NSView, uintptr(h.parent), Options{Size: Size{200, 100}, Input: InputKeyboard,
			Handler: func(w *Window, e Event) bool {
				if e.Kind != EventKeyEquivalent && e.Kind != EventKeyDown {
					return false
				}
				got = append(got, e)
				if closing {
					w.Close()
				}
				return use
			}})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		// check sends Command+C and wants it at the handler or not.
		check := func(name string, want bool) {
			t.Helper()
			got = nil
			used := equivalent(h.window, 8, "c", cocoaFlagCommand)
			if used != (want && use) {
				t.Errorf("%s: the host was told %v", name, used)
			}
			if !want && len(got) != 0 {
				t.Errorf("%s: got %+v", name, got)
			}
			if want && (len(got) != 1 || got[0].Kind != EventKeyEquivalent || got[0].Rune != 'c' ||
				got[0].Mods != ModMeta || got[0].RawKey != 8 || got[0].Key != KeyNone) {
				t.Errorf("%s: got %+v", name, got)
			}
		}
		use = true
		w.Focus()
		check("not asked for", false)
		w.SetInput(InputKeyboard | InputKeyEquivalents)
		check("used", true)
		use = false
		check("left to the host", true)
		use = true
		w.SetInput(InputKeyEquivalents)
		check("without InputKeyboard", false)
		w.SetInput(InputKeyboard | InputKeyEquivalents)

		// The letter is the layout's, not the key position's.
		got = nil
		equivalent(h.window, 0, "q", cocoaFlagCommand|cocoaFlagShift)
		if len(got) != 1 || got[0].Rune != 'q' || got[0].Mods != ModMeta|ModShift {
			t.Errorf("another layout: got %+v", got)
		}
		// AppKit's characters for arrows and the like are no letters.
		got = nil
		equivalent(h.window, 0x7b, "\uf702", cocoaFlagCommand)
		equivalent(h.window, 0x30, "\x19", cocoaFlagCommand|cocoaFlagShift)
		if len(got) != 2 || got[0].Key != KeyLeft || got[0].Rune != 0 || got[1].Key != KeyBackTab || got[1].Rune != 0 {
			t.Errorf("keys without a letter: got %+v", got)
		}
		// Keys without Command stay ordinary keys.
		got = nil
		if equivalent(h.window, 8, "c", 0) || equivalent(h.window, 8, "\x03", cocoaFlagControl) || len(got) != 0 {
			t.Errorf("without Command: got %+v", got)
		}

		p, err := w.OpenPopup(PopupOptions{Size: Size{20, 20}})
		if err != nil {
			t.Error(err)
			return
		}
		check("under a popup", false)
		p.Close()

		h.window.Send(selMakeFirstResp, objc.ID(0))
		check("without the focus", false)

		w.Focus()
		closing = true
		check("closed by the handler", true)
	})
}
