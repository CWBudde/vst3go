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

// x11Requestor is another X client that reads and takes CLIPBOARD.
type x11Requestor struct {
	t         *testing.T
	conn      *xgb.Conn
	win       xproto.Window
	clipboard xproto.Atom
}

func newX11Requestor(t *testing.T, h *x11Host) *x11Requestor {
	t.Helper()
	conn, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	win, _ := xproto.NewWindowId(conn)
	if err := xproto.CreateWindowChecked(conn, 0, win, h.screen.Root, 0, 0, 1, 1, 0,
		xproto.WindowClassInputOutput, 0, 0, nil).Check(); err != nil {
		t.Fatal(err)
	}
	r := &x11Requestor{t: t, conn: conn, win: win}
	r.clipboard = r.atom("CLIPBOARD")
	return r
}

func (r *x11Requestor) atom(name string) xproto.Atom {
	r.t.Helper()
	a, err := xproto.InternAtom(r.conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		r.t.Fatal(err)
	}
	return a.Atom
}

func (r *x11Requestor) owner() xproto.Window {
	r.t.Helper()
	o, err := xproto.GetSelectionOwner(r.conn, r.clipboard).Reply()
	if err != nil {
		r.t.Fatal(err)
	}
	return o.Owner
}

// convert asks the CLIPBOARD owner for target and returns the reply's type
// and value, with ok false when the owner refused.
func (r *x11Requestor) convert(target xproto.Atom) (kind xproto.Atom, value []byte, ok bool) {
	r.t.Helper()
	property := r.atom("VST3GO_TEST_PASTE")
	xproto.ConvertSelection(r.conn, r.win, r.clipboard, target, property, xproto.TimeCurrentTime)
	deadline := time.Now().Add(time.Second)
	for {
		ev, err := r.conn.PollForEvent()
		if e, isNotify := ev.(xproto.SelectionNotifyEvent); isNotify && e.Requestor == r.win && e.Target == target {
			if e.Property == 0 {
				return 0, nil, false
			}
			p, err := xproto.GetProperty(r.conn, true, r.win, e.Property, xproto.GetPropertyTypeAny, 0,
				maxClipboardBytes/4).Reply()
			if err != nil {
				r.t.Fatal(err)
			}
			return p.Type, p.Value, true
		}
		if ev == nil && err == nil {
			if time.Now().After(deadline) {
				r.t.Fatal("timed out waiting for SelectionNotify")
			}
			time.Sleep(2 * time.Millisecond)
			roundTrip(r.conn)
		}
	}
}

// text converts to UTF8_STRING and fails unless the owner sends want.
func (r *x11Requestor) text(want string) {
	r.t.Helper()
	kind, value, ok := r.convert(r.atom(x11UTF8String))
	if !ok || kind != r.atom(x11UTF8String) || string(value) != want {
		r.t.Fatalf("UTF8_STRING = %v %q %v, want %q", kind, value, ok, want)
	}
}

func x11ClipboardOwnerNow() *x11ClipboardOwner {
	x11Clipboard.mu.Lock()
	defer x11Clipboard.mu.Unlock()
	return x11Clipboard.owner
}

// TestX11ClipboardOutlivesEditor checks that text copied in an editor stays
// on the clipboard after the editor closes, and that the process-wide owner
// shuts down when another client takes the selection.
func TestX11ClipboardOutlivesEditor(t *testing.T) {
	h := newX11Host(t)
	r := newX11Requestor(t, h)
	a, err := Open(X11, uintptr(h.parent), Options{Size: Size{50, 50}})
	if err != nil {
		t.Fatal(err)
	}
	const text = "Gain −3 dB ÄÖ" // U+2212 has no Latin-1 form
	if err := a.SetClipboardText(text); err != nil {
		t.Fatal(err)
	}
	o := x11ClipboardOwnerNow()
	if o == nil || r.owner() != o.win {
		t.Fatalf("CLIPBOARD owner = %#x, want the process-wide owner %p", r.owner(), o)
	}
	a.Close()

	r.text(text)
	kind, value, ok := r.convert(r.atom("TARGETS"))
	if !ok || kind != xproto.AtomAtom || len(value) != 16 {
		t.Fatalf("TARGETS = %v %v %v", kind, value, ok)
	}
	targets := map[xproto.Atom]bool{}
	for i := 0; i < len(value); i += 4 {
		targets[xproto.Atom(xgb.Get32(value[i:]))] = true
	}
	for _, name := range []string{"TARGETS", x11UTF8String, "STRING", "TEXT"} {
		if !targets[r.atom(name)] {
			t.Errorf("TARGETS lacks %s", name)
		}
	}
	if kind, value, ok := r.convert(xproto.AtomString); !ok || kind != xproto.AtomString ||
		string(value) != "Gain ?3 dB \xc4\xd6" {
		t.Errorf("STRING = %v %q %v", kind, value, ok)
	}
	if kind, value, ok := r.convert(r.atom("TEXT")); !ok || kind != r.atom(x11UTF8String) || string(value) != text {
		t.Errorf("TEXT = %v %q %v", kind, value, ok)
	}
	if _, _, ok := r.convert(r.atom("image/png")); ok {
		t.Error("owner supplied image/png")
	}

	// A SelectionClear while the owner still owns CLIPBOARD, such as one
	// sent before a later copy, keeps the text.
	stale := xproto.SelectionClearEvent{Owner: o.win, Selection: r.clipboard}
	xproto.SendEvent(r.conn, false, o.win, xproto.EventMaskNoEvent, string(stale.Bytes()))
	r.text(text)
	if x11ClipboardOwnerNow() != o {
		t.Fatal("owner replaced after a stale SelectionClear")
	}

	// Another client copies: the owner lets go and shuts down.
	xproto.SetSelectionOwner(r.conn, r.win, r.clipboard, xproto.TimeCurrentTime)
	select {
	case <-o.done:
	case <-time.After(time.Second):
		t.Fatal("owner still running after SelectionClear")
	}
	if now := x11ClipboardOwnerNow(); now != nil {
		t.Fatalf("owner after SelectionClear = %p", now)
	}
	if owner := r.owner(); owner != r.win {
		t.Fatalf("CLIPBOARD owner = %#x, want the other client %#x", owner, r.win)
	}
}

// TestX11ClipboardOwnerSharedByEditors checks that a copy in a second editor
// replaces the text, that an editor pastes text the shared owner serves, also
// its own, and that a copy after the owner shut down starts a new one.
func TestX11ClipboardOwnerSharedByEditors(t *testing.T) {
	h := newX11Host(t)
	r := newX11Requestor(t, h)
	var pasted []Event
	open := func() *Window {
		w, err := Open(X11, uintptr(h.parent), Options{Size: Size{50, 50}, Handler: func(_ *Window, e Event) bool {
			if e.Kind == EventClipboard {
				pasted = append(pasted, e)
			}
			return true
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w.Close)
		return w
	}
	a, b := open(), open()
	paste := func(w *Window, want string) {
		t.Helper()
		pasted = nil
		w.RequestClipboardText()
		pumpUntil(t, []*Window{w}, func() bool { return len(pasted) == 1 })
		if !pasted[0].Ok || pasted[0].Text != want {
			t.Fatalf("pasted %+v, want %q", pasted[0], want)
		}
	}

	if err := a.SetClipboardText("first"); err != nil {
		t.Fatal(err)
	}
	o := x11ClipboardOwnerNow()
	paste(a, "first")
	if err := b.SetClipboardText("second"); err != nil {
		t.Fatal(err)
	}
	if x11ClipboardOwnerNow() != o {
		t.Fatal("a second copy started another owner")
	}
	r.text("second")
	paste(a, "second")
	paste(b, "second")

	xproto.SetSelectionOwner(r.conn, r.win, r.clipboard, xproto.TimeCurrentTime)
	select {
	case <-o.done:
	case <-time.After(time.Second):
		t.Fatal("owner still running after SelectionClear")
	}
	if err := b.SetClipboardText("third"); err != nil {
		t.Fatal(err)
	}
	if now := x11ClipboardOwnerNow(); now == nil || now == o {
		t.Fatalf("owner after a new copy = %p, the old one %p", now, o)
	}
	b.Close()
	paste(a, "third")
	r.text("third")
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

// hostKeys returns the key events the host's connection received, after the
// server has processed everything w sent.
func (h *x11Host) hostKeys(w *Window) []xgb.Event {
	h.t.Helper()
	roundTrip(w.backend.(*x11Window).d.conn)
	roundTrip(h.conn)
	var keys []xgb.Event
	for {
		ev, err := h.conn.PollForEvent()
		if ev == nil && err == nil {
			return keys
		}
		switch ev.(type) {
		case xproto.KeyPressEvent, xproto.KeyReleaseEvent:
			keys = append(keys, ev)
		}
	}
}

// selectKeys makes the host listen for key events on win, as a DAW does on
// its window.
func (h *x11Host) selectKeys(win xproto.Window) {
	h.t.Helper()
	if err := xproto.ChangeWindowAttributesChecked(h.conn, win, xproto.CwEventMask,
		[]uint32{xproto.EventMaskKeyPress | xproto.EventMaskKeyRelease}).Check(); err != nil {
		h.t.Fatal(err)
	}
}

// sendKey sends a key event to win as the server would deliver it, with an
// explicit time, so that tests can produce auto-repeat pairs.
func (h *x11Host) sendKey(win xproto.Window, press bool, code xproto.Keycode, timestamp xproto.Timestamp, state uint16) {
	h.t.Helper()
	ev := xproto.KeyPressEvent{Detail: code, Time: timestamp, Root: h.screen.Root, Event: win, RootX: 30, RootY: 40,
		EventX: 5, EventY: 6, State: state, SameScreen: true}
	bytes, mask := ev.Bytes(), uint32(xproto.EventMaskKeyPress)
	if !press {
		bytes, mask = xproto.KeyReleaseEvent(ev).Bytes(), xproto.EventMaskKeyRelease
	}
	if err := xproto.SendEventChecked(h.conn, false, win, mask, string(bytes)).Check(); err != nil {
		h.t.Fatal(err)
	}
}

// spaceKeycode returns a keycode whose first keysym is a space.
func (h *x11Host) spaceKeycode() xproto.Keycode {
	h.t.Helper()
	setup := xproto.Setup(h.conn)
	first, count := setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)
	mapping, err := xproto.GetKeyboardMapping(h.conn, first, count).Reply()
	if err != nil {
		h.t.Fatal(err)
	}
	width := int(mapping.KeysymsPerKeycode)
	for i := range int(count) {
		if mapping.Keysyms[i*width] == ' ' {
			return first + xproto.Keycode(i)
		}
	}
	h.t.Skip("no keycode for space")
	return 0
}

// keyKinds summarizes host key events as "P" and "R" for press and release.
func keyKinds(events []xgb.Event) string {
	s := ""
	for _, ev := range events {
		if _, ok := ev.(xproto.KeyPressEvent); ok {
			s += "P"
		} else {
			s += "R"
		}
	}
	return s
}

// openKeyChild opens a keyboard child of parent whose handler reports keys
// as used when used returns true.
func openKeyChild(t *testing.T, parent xproto.Window, used func(Event) bool, seen *[]Event) *Window {
	t.Helper()
	w, err := Open(X11, uintptr(parent), Options{Size: Size{100, 80}, Input: InputKeyboard,
		Handler: func(_ *Window, e Event) bool {
			if e.Kind == EventKeyDown || e.Kind == EventKeyUp {
				*seen = append(*seen, e)
				return used(e)
			}
			return true
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	roundTrip(w.backend.(*x11Window).d.conn)
	return w
}

// TestX11UnusedKeyReachesHost presses Space in a focused editor that does not
// use it. The host gets the press on the window where it listens for keys,
// two levels up, as if X had propagated it there.
func TestX11UnusedKeyReachesHost(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	mid, _ := xproto.NewWindowId(h.conn)
	if err := xproto.CreateWindowChecked(h.conn, 0, mid, h.parent, 20, 30, 200, 150, 0,
		xproto.WindowClassInputOutput, 0, 0, nil).Check(); err != nil {
		t.Fatal(err)
	}
	xproto.MapWindow(h.conn, mid)
	var seen []Event
	w := openKeyChild(t, mid, func(Event) bool { return false }, &seen)
	child := xproto.Window(w.Native())
	if err := xproto.SetInputFocusChecked(h.conn, xproto.InputFocusParent, child, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatal(err)
	}
	space := h.spaceKeycode()
	h.fake(xproto.KeyPress, byte(space), 0, 0)
	h.fake(xproto.KeyRelease, byte(space), 0, 0)
	pumpUntil(t, []*Window{w}, func() bool { return len(seen) == 2 })

	keys := h.hostKeys(w)
	if keyKinds(keys) != "PR" {
		t.Fatalf("host key events = %v, want a press and a release", keys)
	}
	origin, err := xproto.TranslateCoordinates(h.conn, h.parent, h.screen.Root, 0, 0).Reply()
	if err != nil {
		t.Fatal(err)
	}
	press := keys[0].(xproto.KeyPressEvent)
	release := xproto.KeyPressEvent(keys[1].(xproto.KeyReleaseEvent))
	for _, e := range []xproto.KeyPressEvent{press, release} {
		if e.Event != h.parent || e.Child != mid || e.Detail != space || e.Root != h.screen.Root || !e.SameScreen {
			t.Fatalf("host key event = %+v, want window %d, child %d, keycode %d", e, h.parent, mid, space)
		}
		if e.RootX-e.EventX != origin.DstX || e.RootY-e.EventY != origin.DstY {
			t.Fatalf("host key event at %d,%d (root %d,%d), want coordinates relative to the parent at %d,%d",
				e.EventX, e.EventY, e.RootX, e.RootY, origin.DstX, origin.DstY)
		}
	}
}

// TestX11UsedKeyStaysInEditor checks that a key the handler consumes never
// reaches the host.
func TestX11UsedKeyStaysInEditor(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	w := openKeyChild(t, h.parent, func(Event) bool { return true }, &seen)
	child := xproto.Window(w.Native())
	code := h.spaceKeycode()
	h.sendKey(child, true, code, 100, 0)
	h.sendKey(child, false, code, 200, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if len(seen) != 2 {
		t.Fatalf("editor saw %d key events, want 2", len(seen))
	}
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("host got used keys: %v", keys)
	}
}

// TestX11KeyReleaseFollowsPress checks that a release goes to the host
// exactly when its press did, whatever the handler says about the release,
// and that auto-repeat keeps the decision of the first press.
func TestX11KeyReleaseFollowsPress(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	var usePress, useRelease bool
	w := openKeyChild(t, h.parent, func(e Event) bool {
		if e.Kind == EventKeyDown {
			return usePress
		}
		return useRelease
	}, &seen)
	child := xproto.Window(w.Native())
	code := h.spaceKeycode()
	send := func(press bool, timestamp xproto.Timestamp) {
		h.sendKey(child, press, code, timestamp, xproto.KeyButMaskShift)
		roundTrip(h.conn)
		w.Pump(64)
	}

	// A used press keeps its release, even one the handler does not use.
	usePress, useRelease = true, false
	send(true, 100)
	send(false, 110)
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("used press: host got %v", keys)
	}

	// A forwarded press takes its release along, even a used one.
	usePress, useRelease = false, true
	send(true, 200)
	send(false, 210)
	keys := h.hostKeys(w)
	if keyKinds(keys) != "PR" {
		t.Fatalf("forwarded press: host got %v, want a press and a release", keys)
	}
	if e := keys[0].(xproto.KeyPressEvent); e.Time != 200 || e.State != xproto.KeyButMaskShift || e.Detail != code {
		t.Fatalf("forwarded press = %+v, want the original time, state and keycode", e)
	}
	if e := keys[1].(xproto.KeyReleaseEvent); e.Time != 210 {
		t.Fatalf("forwarded release = %+v, want time 210", e)
	}

	// Auto-repeat sends a release and a press with the same time. The repeat
	// of a forwarded press goes to the host even when the handler now uses it.
	usePress, useRelease = false, false
	send(true, 300)
	usePress = true
	send(false, 330)
	send(true, 330)
	send(false, 360)
	if got := keyKinds(h.hostKeys(w)); got != "PRPR" {
		t.Fatalf("repeated forwarded key: host got %q, want PRPR", got)
	}

	// The repeat of a used press stays in the editor.
	usePress = true
	send(true, 400)
	usePress = false
	send(false, 430)
	send(true, 430)
	send(false, 460)
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("repeated used key: host got %v", keys)
	}
	if len(seen) != 12 {
		t.Fatalf("editor saw %d key events, want all 12", len(seen))
	}
}

// TestX11PopupKeysStayInEditor checks that popups never hand keys to the host,
// and that a key whose press closed a popup does not leak its release or
// auto-repeat to the host through the child.
func TestX11PopupKeysStayInEditor(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	w := openKeyChild(t, h.parent, func(Event) bool { return false }, &seen)
	child := xproto.Window(w.Native())
	var popupKeys int
	p, err := w.OpenPopup(PopupOptions{At: image.Pt(10, 10), Size: Size{60, 40}, Handler: func(_ *Window, e Event) bool {
		if e.Kind == EventKeyDown || e.Kind == EventKeyUp {
			popupKeys++
		}
		return false
	}})
	if err != nil {
		t.Fatal(err)
	}
	popup := xproto.Window(p.Native())
	code := h.spaceKeycode()
	h.sendKey(popup, true, code, 100, 0)
	h.sendKey(popup, false, code, 110, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if popupKeys != 2 {
		t.Fatalf("popup saw %d key events, want 2", popupKeys)
	}
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("host got popup keys: %v", keys)
	}

	// Escape closes the popup; the key stays held and repeats in the child.
	p.SetHandler(func(p *Window, e Event) bool {
		if e.Kind == EventKeyDown {
			p.Close()
		}
		return true
	})
	h.sendKey(popup, true, code, 200, 0)
	roundTrip(h.conn)
	w.Pump(64)
	h.sendKey(child, false, code, 230, 0)
	h.sendKey(child, true, code, 230, 0)
	h.sendKey(child, false, code, 260, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if len(seen) != 3 {
		t.Fatalf("child saw %d key events, want 3", len(seen))
	}
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("host got the keys of a press that closed a popup: %v", keys)
	}
}

// TestX11ForwardedKeyEchoIsDropped plays an XEmbed embedder that sends a
// forwarded key back to the child: the child drops it instead of looping.
func TestX11ForwardedKeyEchoIsDropped(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	w := openKeyChild(t, h.parent, func(Event) bool { return false }, &seen)
	child := xproto.Window(w.Native())
	h.sendKey(child, true, h.spaceKeycode(), 100, 0)
	roundTrip(h.conn)
	w.Pump(64)
	keys := h.hostKeys(w)
	if len(keys) != 1 {
		t.Fatalf("host got %v, want the press", keys)
	}
	echo := keys[0].(xproto.KeyPressEvent)
	echo.Event, echo.Child = child, 0
	if err := xproto.SendEventChecked(h.conn, false, child, xproto.EventMaskKeyPress, string(echo.Bytes())).Check(); err != nil {
		t.Fatal(err)
	}
	roundTrip(h.conn)
	w.Pump(64)
	if len(seen) != 1 {
		t.Fatalf("child handled the echo: %+v", seen)
	}
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("echo went to the host again: %v", keys)
	}
}

// TestX11KeyReleaseSurvivesFocusChange moves the focus to the host's window
// while a forwarded key is held over the child. X still delivers the release
// to the child, which hands it on so that the host's key does not stick.
// Unmapping the child forgets held keys.
func TestX11KeyReleaseSurvivesFocusChange(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	w := openKeyChild(t, h.parent, func(Event) bool { return false }, &seen)
	child := xproto.Window(w.Native())
	code := h.spaceKeycode()
	if err := xproto.SetInputFocusChecked(h.conn, xproto.InputFocusParent, child, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatal(err)
	}
	h.sendKey(child, true, code, 100, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if got := keyKinds(h.hostKeys(w)); got != "P" {
		t.Fatalf("host got %q, want the press", got)
	}
	xproto.SetInputFocus(h.conn, xproto.InputFocusParent, h.parent, xproto.TimeCurrentTime)
	h.sendKey(child, false, code, 110, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if got := keyKinds(h.hostKeys(w)); got != "R" {
		t.Fatalf("release after the focus moved to the host: host got %q, want the release", got)
	}

	h.sendKey(child, true, code, 200, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if got := keyKinds(h.hostKeys(w)); got != "P" {
		t.Fatalf("host got %q, want the press", got)
	}
	xproto.UnmapWindow(h.conn, child)
	h.sendKey(child, false, code, 210, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("release after unmap went to the host: %v", keys)
	}
	if len(seen) != 4 {
		t.Fatalf("child saw %d key events, want 4", len(seen))
	}
}

// TestX11ForwardedKeyEchoesAreDropped plays an embedder that sends a forwarded
// press and release back together: both are dropped, once each.
func TestX11ForwardedKeyEchoesAreDropped(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	w := openKeyChild(t, h.parent, func(Event) bool { return false }, &seen)
	child := xproto.Window(w.Native())
	code := h.spaceKeycode()
	h.sendKey(child, true, code, 100, 0)
	h.sendKey(child, false, code, 110, 0)
	roundTrip(h.conn)
	w.Pump(64)
	keys := h.hostKeys(w)
	if keyKinds(keys) != "PR" {
		t.Fatalf("host got %v, want a press and a release", keys)
	}
	press := keys[0].(xproto.KeyPressEvent)
	release := xproto.KeyPressEvent(keys[1].(xproto.KeyReleaseEvent))
	press.Event, press.Child, release.Event, release.Child = child, 0, child, 0
	xproto.SendEvent(h.conn, false, child, xproto.EventMaskKeyPress, string(press.Bytes()))
	xproto.SendEvent(h.conn, false, child, xproto.EventMaskKeyRelease, string(xproto.KeyReleaseEvent(release).Bytes()))
	roundTrip(h.conn)
	w.Pump(64)
	if len(seen) != 2 {
		t.Fatalf("child handled echoes: %+v", seen)
	}
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("echoes went to the host again: %v", keys)
	}
}

// TestX11KeyTimeZeroIsNotRepeat checks that keys sent with CurrentTime, as
// embedders do, are not taken for auto-repeat: each press decides afresh.
func TestX11KeyTimeZeroIsNotRepeat(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	usePress := true
	w := openKeyChild(t, h.parent, func(e Event) bool { return e.Kind == EventKeyDown && usePress }, &seen)
	child := xproto.Window(w.Native())
	code := h.spaceKeycode()
	h.sendKey(child, true, code, 0, 0)
	h.sendKey(child, false, code, 0, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("used press: host got %v", keys)
	}
	usePress = false
	h.sendKey(child, true, code, 0, 0)
	h.sendKey(child, false, code, 0, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if got := keyKinds(h.hostKeys(w)); got != "PR" {
		t.Fatalf("unused press at time 0 after a used one: host got %q, want PR", got)
	}
}

// TestX11KeyEchoSwallowsOnlyItsEcho checks that a remembered forwarded event
// drops one matching event only, and that unmapping forgets it, so genuine
// keys with the same time (CurrentTime) are not lost.
func TestX11KeyEchoSwallowsOnlyItsEcho(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	w := openKeyChild(t, h.parent, func(Event) bool { return false }, &seen)
	child := xproto.Window(w.Native())
	code := h.spaceKeycode()
	send := func(press bool) {
		h.sendKey(child, press, code, 0, 0)
		roundTrip(h.conn)
		w.Pump(64)
	}
	send(true) // forwarded
	keys := h.hostKeys(w)
	if len(keys) != 1 {
		t.Fatalf("host got %v, want the press", keys)
	}
	echo := keys[0].(xproto.KeyPressEvent)
	echo.Event, echo.Child = child, 0
	xproto.SendEvent(h.conn, false, child, xproto.EventMaskKeyPress, string(echo.Bytes()))
	roundTrip(h.conn)
	w.Pump(64)
	send(true)  // genuine, forwarded: the echo was used up
	send(false) // forwarded
	if len(seen) != 3 {
		t.Fatalf("child saw %d key events, want 3: the echo dropped, the rest handled", len(seen))
	}
	if got := keyKinds(h.hostKeys(w)); got != "PR" {
		t.Fatalf("host got %q, want PR", got)
	}

	// Unmapping forgets what was forwarded; the same events are genuine again.
	xproto.UnmapWindow(h.conn, child)
	roundTrip(h.conn)
	w.Pump(64)
	send(true)
	send(false)
	if len(seen) != 5 {
		t.Fatalf("after unmap the child saw %d key events, want 5", len(seen))
	}
}

// TestX11KeyPressWhileHeldKeepsDecision sends a second press of a held key,
// as detectable auto-repeat does: it keeps the decision of the first press,
// and the final release reaches the host.
func TestX11KeyPressWhileHeldKeepsDecision(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	var seen []Event
	usePress := false
	w := openKeyChild(t, h.parent, func(e Event) bool { return e.Kind == EventKeyDown && usePress }, &seen)
	child := xproto.Window(w.Native())
	code := h.spaceKeycode()
	h.sendKey(child, true, code, 100, 0)
	roundTrip(h.conn)
	w.Pump(64)
	usePress = true
	h.sendKey(child, true, code, 150, 0)
	h.sendKey(child, false, code, 200, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if got := keyKinds(h.hostKeys(w)); got != "PPR" {
		t.Fatalf("host got %q, want PPR", got)
	}

	// The repeat of a used press stays in the editor.
	h.sendKey(child, true, code, 300, 0)
	roundTrip(h.conn)
	w.Pump(64)
	usePress = false
	h.sendKey(child, true, code, 350, 0)
	h.sendKey(child, false, code, 400, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("repeat of a used press: host got %v", keys)
	}
}

// TestX11KeyStopsAtDoNotPropagate checks that a window whose do-not-propagate
// mask blocks key presses keeps an unused key from the host, as X does.
func TestX11KeyStopsAtDoNotPropagate(t *testing.T) {
	h := newX11Host(t)
	h.selectKeys(h.parent)
	mid, _ := xproto.NewWindowId(h.conn)
	if err := xproto.CreateWindowChecked(h.conn, 0, mid, h.parent, 0, 0, 200, 150, 0,
		xproto.WindowClassInputOutput, 0, xproto.CwDontPropagate,
		[]uint32{xproto.EventMaskKeyPress | xproto.EventMaskKeyRelease}).Check(); err != nil {
		t.Fatal(err)
	}
	xproto.MapWindow(h.conn, mid)
	var seen []Event
	w := openKeyChild(t, mid, func(Event) bool { return false }, &seen)
	child := xproto.Window(w.Native())
	h.sendKey(child, true, h.spaceKeycode(), 100, 0)
	h.sendKey(child, false, h.spaceKeycode(), 110, 0)
	roundTrip(h.conn)
	w.Pump(64)
	if len(seen) != 2 {
		t.Fatalf("child saw %d key events, want 2", len(seen))
	}
	if keys := h.hostKeys(w); len(keys) != 0 {
		t.Fatalf("host got keys past a do-not-propagate window: %v", keys)
	}
}

// TestX11UnusedKeyWithoutListener sends an unused key to the creator of the
// parent when no window above the child listens for keys.
func TestX11UnusedKeyWithoutListener(t *testing.T) {
	h := newX11Host(t)
	var seen []Event
	w := openKeyChild(t, h.parent, func(Event) bool { return false }, &seen)
	child := xproto.Window(w.Native())
	h.sendKey(child, true, h.spaceKeycode(), 100, 0)
	h.sendKey(child, false, h.spaceKeycode(), 110, 0)
	roundTrip(h.conn)
	w.Pump(64)
	keys := h.hostKeys(w)
	if keyKinds(keys) != "PR" {
		t.Fatalf("host got %v, want a press and a release", keys)
	}
	if e := keys[0].(xproto.KeyPressEvent); e.Event != h.parent || e.Child != child {
		t.Fatalf("press = %+v, want window %d and child %d", e, h.parent, child)
	}
}
