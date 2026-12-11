//go:build linux

package native

import (
	"image"
	"image/color"
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// x11Host plays the DAW: it owns a mapped top-level parent window.
type x11Host struct {
	t      *testing.T
	conn   *xgb.Conn
	screen *xproto.ScreenInfo
	parent xproto.Window
}

func newX11Host(t *testing.T) *x11Host {
	t.Helper()
	if os.Getenv("DISPLAY") == "" {
		t.Skip("DISPLAY not set; run under xvfb-run")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		t.Skipf("no X server: %v", err)
	}
	if err := xtest.Init(conn); err != nil {
		conn.Close()
		t.Skipf("XTEST missing: %v", err)
	}
	screen := xproto.Setup(conn).DefaultScreen(conn)
	parent, _ := xproto.NewWindowId(conn)
	if err := xproto.CreateWindowChecked(conn, 0, parent, screen.Root, 10, 10, 400, 300, 0,
		xproto.WindowClassInputOutput, 0, xproto.CwBackPixel, []uint32{screen.WhitePixel}).Check(); err != nil {
		t.Fatal(err)
	}
	xproto.MapWindow(conn, parent)
	roundTrip(conn)
	h := &x11Host{t: t, conn: conn, screen: screen, parent: parent}
	t.Cleanup(func() { conn.Close() })
	return h
}

// roundTrip waits until the server has processed every request sent so far.
func roundTrip(c *xgb.Conn) { _, _ = xproto.GetInputFocus(c).Reply() }

// pumpUntil pumps w until ok returns true or a second passes.
func pumpUntil(t *testing.T, ws []*Window, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for X events")
		}
		for _, w := range ws {
			w.Pump(64)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (h *x11Host) fake(kind, detail byte, x, y int16) {
	xtest.FakeInput(h.conn, kind, detail, 0, h.screen.Root, x, y, 0)
	roundTrip(h.conn)
}

func testPattern(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8((x + y) % 256), 255})
		}
	}
	return img
}

// TestX11PumpReadsSentEvents checks that one Pump handles every event the
// server sent before it, without waiting for xgb's reader goroutine: hosts
// send input and then fire the timer once.
func TestX11PumpReadsSentEvents(t *testing.T) {
	h := newX11Host(t)
	presses := 0
	w, err := Open(X11, uintptr(h.parent), Options{Size: Size{50, 50}, Handler: func(_ *Window, e Event) bool {
		if e.Kind == EventPointerDown {
			presses++
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	child := xproto.Window(w.Native())
	for i := range 200 {
		ev := xproto.ButtonPressEvent{Detail: 1, Root: h.screen.Root, Event: child, EventX: 5, EventY: 5, SameScreen: true}
		xproto.SendEvent(h.conn, false, child, xproto.EventMaskButtonPress, string(ev.Bytes()))
		roundTrip(h.conn)
		w.Pump(64)
		if presses != i+1 {
			t.Fatalf("after %d sent presses Pump handled %d", i+1, presses)
		}
	}
}

func TestX11WindowDeactivateEndsFocus(t *testing.T) {
	h := newX11Host(t)
	var focusOut int
	w, err := Open(X11, uintptr(h.parent), Options{
		Size: Size{50, 50},
		Handler: func(_ *Window, event Event) bool {
			if event.Kind == EventFocusOut {
				focusOut++
			}
			return true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	atom, err := xproto.InternAtom(h.conn, false, 7, "_XEMBED").Reply()
	if err != nil {
		t.Fatal(err)
	}
	child := xproto.Window(w.Native())
	event := xproto.ClientMessageEvent{
		Format: 32, Window: child, Type: atom.Atom,
		Data: xproto.ClientMessageDataUnionData32New([]uint32{0, 2, 0, 0, 0}),
	}
	if err := xproto.SendEventChecked(h.conn, false, child, xproto.EventMaskNoEvent, string(event.Bytes())).Check(); err != nil {
		t.Fatal(err)
	}
	w.Pump(64)
	if focusOut != 1 {
		t.Fatalf("XEMBED_WINDOW_DEACTIVATE emitted %d focus-out events, want 1", focusOut)
	}
}

func TestX11ChildPresentAndEvents(t *testing.T) {
	h := newX11Host(t)
	var events []Event
	w, err := Open(X11, uintptr(h.parent), Options{Size: Size{200, 120}, Title: "probe", Input: InputHover | InputKeyboard,
		Handler: func(w *Window, e Event) bool {
			events = append(events, e)
			if e.Kind == EventPointerDown && e.Button == ButtonLeft {
				if !w.Capture() {
					t.Error("capture failed")
				}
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

	// The child sits in the host's parent with XEmbed info.
	tree, err := xproto.QueryTree(h.conn, h.parent).Reply()
	if err != nil || len(tree.Children) != 1 || uintptr(tree.Children[0]) != w.Native() {
		t.Fatalf("parent children = %v, %v", tree, err)
	}
	info, _ := xproto.InternAtom(h.conn, false, 12, "_XEMBED_INFO").Reply()
	prop, err := xproto.GetProperty(h.conn, false, xproto.Window(w.Native()), info.Atom, info.Atom, 0, 2).Reply()
	if err != nil || prop.ValueLen != 2 || xgb.Get32(prop.Value[4:]) != 1 {
		t.Fatalf("_XEMBED_INFO = %+v, %v", prop, err)
	}
	pumpUntil(t, []*Window{w}, func() bool { return hasKind(events, EventExpose) })

	img := testPattern(200, 120)
	if err = w.Present(img); err != nil {
		t.Fatal(err)
	}
	roundTrip(w.backend.(*x11Window).d.conn)
	got, err := xproto.GetImage(h.conn, xproto.ImageFormatZPixmap, xproto.Drawable(w.Native()), 0, 0, 200, 120, ^uint32(0)).Reply()
	if err != nil {
		t.Fatal(err)
	}
	v := w.backend.(*x11Window).d.visual
	stride := v.Stride(200)
	if v.BitsPerPixel == 32 {
		for _, p := range []image.Point{{0, 0}, {199, 0}, {57, 91}, {199, 119}} {
			c := img.RGBAAt(p.X, p.Y)
			want := v.Pixel(c.R, c.G, c.B)
			o := got.Data[p.Y*stride+4*p.X:]
			have := uint32(o[0]) | uint32(o[1])<<8 | uint32(o[2])<<16 | uint32(o[3])<<24
			if have&0xffffff != want&0xffffff {
				t.Fatalf("pixel %v = %#x, want %#x", p, have, want)
			}
		}
	}

	// A drag with capture: press inside, move outside, release.
	tr, _ := xproto.TranslateCoordinates(h.conn, xproto.Window(w.Native()), h.screen.Root, 50, 40).Reply()
	events = nil
	h.fake(xproto.MotionNotify, 0, tr.DstX, tr.DstY)
	h.fake(xproto.ButtonPress, 1, 0, 0)
	h.fake(xproto.MotionNotify, 0, tr.DstX+300, tr.DstY+10)
	h.fake(xproto.ButtonRelease, 1, 0, 0)
	pumpUntil(t, []*Window{w}, func() bool { return hasKind(events, EventPointerUp) })
	down := find(events, EventPointerDown)
	if down.X != 50 || down.Y != 40 || down.Button != ButtonLeft {
		t.Fatalf("down = %+v", down)
	}
	var dragged bool
	for _, e := range events {
		if e.Kind == EventPointerMove && e.X == 350 && e.Buttons.Has(ButtonLeft) {
			dragged = true
		}
	}
	if !dragged {
		t.Fatalf("captured drag missing: %+v", events)
	}

	// Wheel buttons arrive as wheel events.
	events = nil
	h.fake(xproto.MotionNotify, 0, tr.DstX, tr.DstY)
	h.fake(xproto.ButtonPress, 4, 0, 0)
	h.fake(xproto.ButtonRelease, 4, 0, 0)
	pumpUntil(t, []*Window{w}, func() bool { return hasKind(events, EventWheel) })
	if e := find(events, EventWheel); e.WheelY != 1 || e.RawButton != 4 {
		t.Fatalf("wheel = %+v", e)
	}

	// Physical shifted keys retain the X11 keycode on both edges.
	setup := xproto.Setup(h.conn)
	first, count := setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)
	mapping, err := xproto.GetKeyboardMapping(h.conn, first, count).Reply()
	if err != nil {
		t.Fatal(err)
	}
	var digit byte
	width := int(mapping.KeysymsPerKeycode)
	if width >= 2 {
		for i := range int(count) {
			if symbols := mapping.Keysyms[i*width:]; symbols[0] == '1' && symbols[1] == '!' {
				digit = byte(first) + byte(i)
				break
			}
		}
	}
	mods, err := xproto.GetModifierMapping(h.conn).Reply()
	if err != nil {
		t.Fatal(err)
	}
	if digit != 0 && mods.KeycodesPerModifier != 0 && mods.Keycodes[0] != 0 {
		if err := xproto.SetInputFocusChecked(h.conn, xproto.InputFocusParent, xproto.Window(w.Native()),
			xproto.TimeCurrentTime).Check(); err != nil {
			t.Fatal(err)
		}
		shift := byte(mods.Keycodes[0]) // The first modifier group is Shift.
		events = nil
		h.fake(xproto.KeyPress, shift, 0, 0)
		h.fake(xproto.KeyPress, digit, 0, 0)
		h.fake(xproto.KeyRelease, digit, 0, 0)
		h.fake(xproto.KeyRelease, shift, 0, 0)
		var keys []Event
		pumpUntil(t, []*Window{w}, func() bool {
			keys = keys[:0]
			for _, event := range events {
				if event.Kind == EventKeyDown || event.Kind == EventKeyUp {
					keys = append(keys, event)
				}
			}
			return len(keys) >= 4
		})
		if len(keys) != 4 {
			t.Fatalf("physical key event count = %d, want 4: %+v", len(keys), events)
		}
		for i, kind := range []EventKind{EventKeyDown, EventKeyUp} {
			e := keys[i+1]
			if e.Kind != kind || e.X11Keycode() != uint32(digit) || e.RawKey != '!' || e.RawState&xproto.KeyButMaskShift == 0 {
				t.Fatalf("physical key event = %+v, want kind %v, X11 keycode %d, keysym ! and Shift", e, kind, digit)
			}
		}
	}

	if err := w.Resize(Size{240, 130}); err != nil || w.Size() != (Size{240, 130}) {
		t.Fatalf("resize: %v %v", err, w.Size())
	}
	geom, _ := xproto.GetGeometry(h.conn, xproto.Drawable(w.Native())).Reply()
	if geom.Width != 240 || geom.Height != 130 {
		t.Fatalf("geometry = %dx%d", geom.Width, geom.Height)
	}
}

func TestX11Clipboard(t *testing.T) {
	h := newX11Host(t)
	var pasted Event
	a, err := Open(X11, uintptr(h.parent), Options{Size: Size{50, 50}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(X11, uintptr(h.parent), Options{Size: Size{50, 50}, Handler: func(_ *Window, e Event) bool {
		if e.Kind == EventClipboard {
			pasted = e
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := a.SetClipboardText("Gain 3 dB ÄÖ"); err != nil {
		t.Fatal(err)
	}
	b.RequestClipboardText()
	pumpUntil(t, []*Window{a, b}, func() bool { return pasted.Kind == EventClipboard })
	if !pasted.Ok || pasted.Text != "Gain 3 dB ÄÖ" {
		t.Fatalf("pasted %+v", pasted)
	}
}

func TestX11PopupAndDestroyedParent(t *testing.T) {
	h := newX11Host(t)
	var destroyed bool
	w, err := Open(X11, uintptr(h.parent), Options{Size: Size{100, 80}, Handler: func(w *Window, e Event) bool {
		if e.Kind == EventDestroyed {
			destroyed = true
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var presses []Event
	p, err := w.OpenPopup(PopupOptions{At: image.Pt(10, 10), Size: Size{60, 40}, Handler: func(_ *Window, e Event) bool {
		if e.Kind == EventPointerDown {
			presses = append(presses, e)
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Present(testPattern(60, 40)); err != nil {
		t.Fatal(err)
	}
	tr, _ := xproto.TranslateCoordinates(h.conn, xproto.Window(p.Native()), h.screen.Root, 5, 5).Reply()
	h.fake(xproto.MotionNotify, 0, tr.DstX, tr.DstY)
	h.fake(xproto.ButtonPress, 1, 0, 0)
	h.fake(xproto.ButtonRelease, 1, 0, 0)
	// A press far outside still reaches the popup through its grab.
	h.fake(xproto.MotionNotify, 0, tr.DstX+200, tr.DstY+150)
	h.fake(xproto.ButtonPress, 1, 0, 0)
	h.fake(xproto.ButtonRelease, 1, 0, 0)
	pumpUntil(t, []*Window{w}, func() bool { return len(presses) == 2 })
	if presses[0].X != 5 || presses[1].X != 205 {
		t.Fatalf("popup presses = %+v", presses)
	}
	p.Close()

	// The host destroys its parent without removing the view.
	xproto.DestroyWindow(h.conn, h.parent)
	roundTrip(h.conn)
	pumpUntil(t, []*Window{w}, func() bool { return destroyed })
	if w.Alive() {
		t.Fatal("child alive after parent destroyed")
	}
	if err := w.Present(testPattern(100, 80)); err == nil {
		t.Fatal("present after destroy succeeded")
	}
	w.Close()
	w.Close()
}

func TestX11DeadParent(t *testing.T) {
	h := newX11Host(t)
	if _, err := Open(X11, 0x7ffffff, Options{Size: Size{10, 10}}); err != ErrParentGone {
		t.Fatalf("dead parent: %v", err)
	}
	if _, err := Open(HWND, uintptr(h.parent), Options{Size: Size{10, 10}}); err != ErrUnsupported {
		t.Fatalf("HWND on Linux: %v", err)
	}
}

func hasKind(events []Event, k EventKind) bool { return find(events, k).Kind == k }

func find(events []Event, k EventKind) Event {
	for _, e := range events {
		if e.Kind == k {
			return e
		}
	}
	return Event{}
}

// TestX11AllocColor checks that a color from AllocColor presents the pixel
// the server allocates for the requested color, as XAllocColor gave it.
func TestX11AllocColor(t *testing.T) {
	h := newX11Host(t)
	w, err := Open(X11, uintptr(h.parent), Options{Size: Size{8, 8}, Handler: func(*Window, Event) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	d := w.backend.(*x11Window).d
	for _, gray := range []uint8{0, 67, 166, 174, 196, 245, 254, 255} {
		want, err := xproto.AllocColor(h.conn, h.screen.DefaultColormap, uint16(gray)*257, uint16(gray)*257, uint16(gray)*257).Reply()
		if err != nil {
			t.Fatal(err)
		}
		c := w.AllocColor(color.RGBA{gray, gray, gray, 255})
		if got := d.visual.Pixel(c.R, c.G, c.B); got != want.Pixel {
			t.Errorf("gray %d: color %v converts to %#x, server allocated %#x", gray, c, got, want.Pixel)
		}
		if d.visual.Depth == 24 && c != (color.RGBA{gray, gray, gray, 255}) {
			t.Errorf("gray %d changed at depth 24: %v", gray, c)
		}
	}
}
