//go:build linux

package native

import (
	"image"
	"image/color"
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func TestX11PassiveWindow(t *testing.T) {
	h := newX11Host(t)
	size := Size{321, 255}
	w, openErr := Open(X11, uintptr(h.parent), Options{
		Size: size, Title: "Passive panel", X11Passive: true, Input: InputHover | InputKeyboard,
		Handler: func(*Window, Event) bool { t.Error("passive window dispatched an event"); return false },
	})
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer w.Close()
	child := xproto.Window(w.Native())
	w.SetInput(InputHover | InputKeyboard)
	attr, attrErr := xproto.GetWindowAttributes(h.conn, child).Reply()
	if attrErr != nil {
		t.Fatal(attrErr)
	}
	if attr.AllEventMasks != 0 || attr.Visual != h.screen.RootVisual || attr.MapState != xproto.MapStateUnmapped {
		t.Fatalf("child attributes = %+v", attr)
	}
	tree, treeErr := xproto.QueryTree(h.conn, child).Reply()
	if treeErr != nil || tree.Parent != h.parent {
		t.Fatalf("child tree = %+v, %v", tree, treeErr)
	}
	title, titleErr := xproto.GetProperty(h.conn, false, child, xproto.AtomWmName, xproto.AtomString, 0, 16).Reply()
	if titleErr != nil || string(title.Value) != "Passive panel" {
		t.Fatalf("WM_NAME = %+v, %v", title, titleErr)
	}
	atom, atomErr := xproto.InternAtom(h.conn, true, 12, "_XEMBED_INFO").Reply()
	if atomErr != nil {
		t.Fatal(atomErr)
	}
	info, infoErr := xproto.GetProperty(h.conn, false, child, atom.Atom, atom.Atom, 0, 2).Reply()
	if infoErr != nil || info.Format != 32 || info.ValueLen != 2 || xgb.Get32(info.Value) != 0 || xgb.Get32(info.Value[4:]) != 1 {
		t.Fatalf("_XEMBED_INFO = %+v, %v", info, infoErr)
	}

	img := testPattern(int(size.Width), int(size.Height))
	if err := w.Present(img); err != nil {
		t.Fatal(err)
	}
	if attr, err := xproto.GetWindowAttributes(h.conn, child).Reply(); err != nil || attr.MapState != xproto.MapStateViewable {
		t.Fatalf("child attributes after first Present = %+v, %v", attr, err)
	}
	inside, outside := image.Pt(150, 227), image.Pt(311, 253)
	visual := w.backend.(*x11Window).d.visual
	assertPixel := func(p image.Point, want color.RGBA) {
		t.Helper()
		reply, err := xproto.GetImage(h.conn, xproto.ImageFormatZPixmap, xproto.Drawable(child),
			int16(p.X), int16(p.Y), 1, 1, ^uint32(0)).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if reply.Depth != h.screen.RootDepth {
			t.Fatalf("child depth = %d, want %d", reply.Depth, h.screen.RootDepth)
		}
		var pixel uint32
		bytes := int(visual.BitsPerPixel) / 8
		for i := range bytes {
			j := i
			if visual.MSBFirst {
				j = bytes - 1 - i
			}
			pixel |= uint32(reply.Data[j]) << (8 * i)
		}
		mask := visual.Red | visual.Green | visual.Bl
		if want := visual.Pixel(want.R, want.G, want.B) & mask; pixel&mask != want {
			t.Fatalf("pixel %v = %#x, want %#x", p, pixel&mask, want)
		}
	}
	assertPixel(inside, img.RGBAAt(inside.X, inside.Y))
	assertPixel(outside, img.RGBAAt(outside.X, outside.Y))

	// ClearArea draws the background and optionally sends an Expose. Read
	// immediately using the host connection, without pumping the child.
	clearChild := func() {
		t.Helper()
		if err := xproto.ClearAreaChecked(h.conn, true, child, 0, 0, 0, 0).Check(); err != nil {
			t.Fatal(err)
		}
	}
	clearChild()
	assertPixel(inside, img.RGBAAt(inside.X, inside.Y))
	assertPixel(outside, img.RGBAAt(outside.X, outside.Y))

	before := img.RGBAAt(outside.X, outside.Y)
	green := color.RGBA{G: 255, A: 255}
	img.SetRGBA(inside.X, inside.Y, green)
	img.SetRGBA(outside.X, outside.Y, green)
	if err := w.PresentRect(img, image.Rectangle{Min: inside, Max: inside.Add(image.Pt(1, 1))}); err != nil {
		t.Fatal(err)
	}
	clearChild()
	assertPixel(inside, green)
	assertPixel(outside, before)

	if err := w.Resize(Size{33, 23}); err != nil {
		t.Fatal(err)
	}
	if got := w.Size(); got != (Size{33, 23}) {
		t.Fatalf("size = %v", got)
	}
	geom, geomErr := xproto.GetGeometry(h.conn, xproto.Drawable(child)).Reply()
	if geomErr != nil || geom.Width != uint16(size.Width) || geom.Height != uint16(size.Height) {
		t.Fatalf("geometry after staging size = %+v, %v", geom, geomErr)
	}
	clearChild()
	assertPixel(inside, green)
	assertPixel(outside, before)

	// Exercise a scaled source whose bounds have a non-zero origin.
	frame := img.SubImage(image.Rect(20, 50, 53, 96)).(*image.RGBA)
	if err := w.Present(frame); err != nil {
		t.Fatal(err)
	}
	geom, geomErr = xproto.GetGeometry(h.conn, xproto.Drawable(child)).Reply()
	if geomErr != nil || geom.Width != 33 || geom.Height != 23 {
		t.Fatalf("geometry after presenting resized frame = %+v, %v", geom, geomErr)
	}
	clearChild()
	assertPixel(image.Pt(32, 22), img.RGBAAt(52, 94))

	if err := xproto.DestroyWindowChecked(h.conn, h.parent).Check(); err != nil {
		t.Fatal(err)
	}
	if w.Alive() {
		t.Fatal("child alive after parent destruction")
	}
	if err := w.Present(frame); err != ErrParentGone {
		t.Fatalf("present after parent destruction = %v, want %v", err, ErrParentGone)
	}
	if err := w.Resize(w.Size()); err != ErrParentGone {
		t.Fatalf("resize after parent destruction = %v, want %v", err, ErrParentGone)
	}
	w.Close()
	w.Close()
}

func TestX11PassiveButtonsReachParent(t *testing.T) {
	h := newX11Host(t)
	if err := xproto.ChangeWindowAttributesChecked(h.conn, h.parent, xproto.CwEventMask,
		[]uint32{xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease}).Check(); err != nil {
		t.Fatal(err)
	}
	w, err := Open(X11, uintptr(h.parent), Options{Size: Size{50, 50}, X11Passive: true})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err = w.Present(testPattern(50, 50)); err != nil {
		t.Fatal(err)
	}
	child := xproto.Window(w.Native())
	at, err := xproto.TranslateCoordinates(h.conn, child, h.screen.Root, 20, 20).Reply()
	if err != nil {
		t.Fatal(err)
	}
	h.fake(xproto.MotionNotify, 0, at.DstX, at.DstY)
	h.fake(xproto.ButtonPress, 1, 0, 0)
	h.fake(xproto.ButtonRelease, 1, 0, 0)
	ev, err := h.conn.PollForEvent()
	press, ok := ev.(xproto.ButtonPressEvent)
	if err != nil || !ok || press.Event != h.parent || press.Child != child {
		t.Fatalf("host press = %+v, %v", ev, err)
	}
	ev, err = h.conn.PollForEvent()
	release, ok := ev.(xproto.ButtonReleaseEvent)
	if err != nil || !ok || release.Event != h.parent || release.Child != child {
		t.Fatalf("host release = %+v, %v", ev, err)
	}
}

func TestX11PassiveDiscardsDirectEvents(t *testing.T) {
	h := newX11Host(t)
	w, err := Open(X11, uintptr(h.parent), Options{
		Size: Size{13, 11}, X11Passive: true,
		Handler: func(*Window, Event) bool {
			t.Error("passive window dispatched an XEmbed event")
			return false
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	embed, err := xproto.InternAtom(h.conn, true, 7, "_XEMBED").Reply()
	if err != nil {
		t.Fatal(err)
	}
	child := xproto.Window(w.Native())
	event := xproto.ClientMessageEvent{
		Format: 32, Window: child, Type: embed.Atom,
		Data: xproto.ClientMessageDataUnionData32New([]uint32{0, 2, 0, 0, 0}),
	}
	// XEmbed messages are delivered with a zero event mask. Exceed xgb's
	// 5000-event buffer before waiting on a reply on the child connection.
	wire := string(event.Bytes())
	for range 5200 {
		xproto.SendEvent(h.conn, false, child, xproto.EventMaskNoEvent, wire)
	}
	roundTrip(h.conn)
	if err = w.Present(testPattern(13, 11)); err != nil {
		t.Fatal(err)
	}
	if n := w.Pump(64); n != 0 {
		t.Fatalf("passive Pump handled %d events", n)
	}
}
