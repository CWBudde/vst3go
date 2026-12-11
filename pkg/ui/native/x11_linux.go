//go:build linux

package native

import (
	"errors"
	"image"
	"io"
	"log"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/cwbudde/vst3go/pkg/ui/native/internal/pixfmt"
)

// quietXGB silences xgb, which logs protocol errors it cannot hand to a
// caller. A plugin must not write to the host's stderr for routine
// BadWindow races.
var quietXGB = sync.OnceFunc(func() { xgb.Logger = log.New(io.Discard, "", 0) })

const (
	maxClipboardBytes = 65536
	x11SizeMask       = xproto.ConfigWindowWidth | xproto.ConfigWindowHeight
	x11BaseEvents     = xproto.EventMaskExposure | xproto.EventMaskStructureNotify |
		xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease |
		xproto.EventMaskButtonMotion | xproto.EventMaskFocusChange
	x11InputEvents = xproto.EventMaskPointerMotion | xproto.EventMaskEnterWindow |
		xproto.EventMaskLeaveWindow | xproto.EventMaskKeyPress | xproto.EventMaskKeyRelease
)

// x11Display is one connection, shared by a child and its popups.
type x11Display struct {
	conn     *xgb.Conn
	screen   *xproto.ScreenInfo
	visual   pixfmt.Visual
	visualID xproto.Visualid
	depth    byte
	colormap xproto.Colormap
	maxRows  int // request size limit, in bytes per PutImage
	keymap   x11Keymap
	atoms    struct {
		embed, embedInfo, clipboard, utf8, targets, paste, wmName xproto.Atom
	}
	windows map[xproto.Window]*x11Window
	cursors map[Cursor]xproto.Cursor
	font    xproto.Font
	colors  map[[3]uint8][3]uint8 // AllocColor results

	// keys holds the last press of each keycode, shared by the child and its
	// popups so that a press in one and its release in the other pair up.
	keys [256]x11HeldKey
	// lastKey is the key event dispatched last, to recognize auto-repeat.
	lastKey x11KeyID
	// echoes are the key events recently handed to the host, oldest first.
	// An XEmbed embedder may send them back, and xgb drops the send_event
	// flag that would tell. Each entry drops one matching event.
	echoes []x11KeyID
}

// x11EchoLimit bounds the forwarded events remembered for echoes.
const x11EchoLimit = 8

// x11HeldKey records what became of a key press.
type x11HeldKey struct {
	forwarded bool          // the press went to the host
	down      bool          // no release followed it yet
	target    xproto.Window // where the press went
	child     xproto.Window // the event's child there
	mask      uint32        // KeyPress if target selects it, else 0 for its creator
}

type x11KeyID struct {
	press bool
	code  xproto.Keycode
	time  xproto.Timestamp
}

type x11Window struct {
	d       *x11Display
	w       *Window
	id      xproto.Window
	gc      xproto.Gcontext
	width   int
	height  int
	input   InputMask
	dead    bool
	passive bool
	popup   bool
	popups  []*Window
	frame   []byte // converted pixels of the last presented frame
	frameOK bool

	embedder       xproto.Window
	copied         string
	pasteRequestor xproto.Window
	pasteTarget    xproto.Atom
}

const backendPlatform = X11

func openBackend(w *Window, platform Platform, parent uintptr, o Options) (backend, error) {
	quietXGB()
	if platform != backendPlatform {
		return nil, ErrUnsupported
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	if o.X11Passive {
		// A host can send XEmbed messages directly even with no events
		// selected. Keep xgb's queue from blocking the reader and replies.
		go func() {
			for {
				event, err := conn.WaitForEvent()
				if event == nil && err == nil {
					return
				}
			}
		}()
	}
	d := &x11Display{conn: conn, windows: map[xproto.Window]*x11Window{}, cursors: map[Cursor]xproto.Cursor{}}
	x, err := d.openChild(w, xproto.Window(parent), o)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return x, nil
}

func (d *x11Display) openChild(w *Window, parent xproto.Window, o Options) (*x11Window, error) {
	c := d.conn
	setup := xproto.Setup(c)
	attr, attrErr := xproto.GetWindowAttributes(c, parent).Reply()
	if attrErr != nil {
		return nil, ErrParentGone
	}
	geom, geomErr := xproto.GetGeometry(c, xproto.Drawable(parent)).Reply()
	if geomErr != nil {
		return nil, ErrParentGone
	}
	if attr.Class != xproto.WindowClassInputOutput {
		return nil, errors.New("native: X11 parent is not an InputOutput window")
	}
	for i := range setup.Roots {
		if setup.Roots[i].Root == geom.Root {
			d.screen = &setup.Roots[i]
		}
	}
	if d.screen == nil {
		return nil, errors.New("native: X11 parent's screen not found")
	}
	if err := d.findVisual(setup, attr.Visual, geom.Depth); err != nil {
		return nil, err
	}
	d.colormap = attr.Colormap
	d.maxRows = int(setup.MaximumRequestLength)*4 - 24
	if !o.X11Passive {
		if err := d.loadKeymap(setup); err != nil {
			return nil, err
		}
	}
	d.internAtoms()

	id, err := xproto.NewWindowId(c)
	if err != nil {
		return nil, err
	}
	x := &x11Window{d: d, w: w, id: id, input: o.Input, passive: o.X11Passive}
	// Match XCreateSimpleWindow: parent's depth and visual, black
	// background and border.
	if err := xproto.CreateWindowChecked(c, 0, id, parent, 0, 0, uint16(o.Size.Width), uint16(o.Size.Height), 0,
		xproto.WindowClassInputOutput, 0, xproto.CwBackPixel|xproto.CwBorderPixel|xproto.CwEventMask,
		[]uint32{0, 0, x.eventMask()}).Check(); err != nil {
		return nil, ErrParentGone
	}
	d.windows[id] = x
	if err := x.setTitle(o.Title); err != nil {
		return nil, err
	}
	info := []byte{0, 0, 0, 0, 1, 0, 0, 0} // XEmbed version 0, XEMBED_MAPPED
	if err := x.setProperty(d.atoms.embedInfo, d.atoms.embedInfo, 32, 2, info); err != nil {
		return nil, err
	}
	if err := x.makeGC(); err != nil {
		if x.passive {
			return nil, x.childError(err)
		}
		x.close()
		return nil, err
	}
	x.width, x.height = int(o.Size.Width), int(o.Size.Height)
	if !x.passive {
		xproto.MapWindow(c, id)
	}
	return x, nil
}

func (d *x11Display) findVisual(setup *xproto.SetupInfo, id xproto.Visualid, depth byte) error {
	for _, dep := range d.screen.AllowedDepths {
		if dep.Depth != depth {
			continue
		}
		for _, v := range dep.Visuals {
			if v.VisualId != id {
				continue
			}
			if v.Class != xproto.VisualClassTrueColor {
				return errors.New("native: X11 visual is not TrueColor")
			}
			d.visual = pixfmt.Visual{Depth: depth, Red: v.RedMask, Green: v.GreenMask, Bl: v.BlueMask,
				MSBFirst: setup.ImageByteOrder == xproto.ImageOrderMSBFirst}
			d.visualID, d.depth = id, depth
			for _, f := range setup.PixmapFormats {
				if f.Depth == depth {
					d.visual.BitsPerPixel, d.visual.ScanlinePad = f.BitsPerPixel, f.ScanlinePad
				}
			}
			if d.visual.BitsPerPixel == 0 {
				return errors.New("native: X11 depth has no pixmap format")
			}
			return nil
		}
	}
	return errors.New("native: X11 parent visual not found")
}

func (d *x11Display) loadKeymap(setup *xproto.SetupInfo) error {
	first, last := setup.MinKeycode, setup.MaxKeycode
	km, err := xproto.GetKeyboardMapping(d.conn, first, byte(int(last)-int(first)+1)).Reply()
	if err != nil {
		return err
	}
	d.keymap = x11Keymap{minKeycode: int(first), perCode: int(km.KeysymsPerKeycode)}
	d.keymap.syms = make([]uint32, len(km.Keysyms))
	for i, s := range km.Keysyms {
		d.keymap.syms[i] = uint32(s)
	}
	mm, err := xproto.GetModifierMapping(d.conn).Reply()
	if err != nil {
		return err
	}
	var rows [8][]byte
	per := int(mm.KeycodesPerModifier)
	for mod := range 8 {
		for _, code := range mm.Keycodes[mod*per : mod*per+per] {
			rows[mod] = append(rows[mod], byte(code))
		}
	}
	d.keymap.setModifiers(&rows)
	return nil
}

func (d *x11Display) internAtoms() {
	names := []string{"_XEMBED", "_XEMBED_INFO", "CLIPBOARD", "UTF8_STRING", "TARGETS", "VST3GO_NATIVE_PASTE"}
	cookies := make([]xproto.InternAtomCookie, len(names))
	for i, n := range names {
		cookies[i] = xproto.InternAtom(d.conn, false, uint16(len(n)), n)
	}
	atoms := []*xproto.Atom{&d.atoms.embed, &d.atoms.embedInfo, &d.atoms.clipboard, &d.atoms.utf8,
		&d.atoms.targets, &d.atoms.paste}
	for i, c := range cookies {
		if r, err := c.Reply(); err == nil {
			*atoms[i] = r.Atom
		}
	}
	d.atoms.wmName = xproto.AtomWmName
}

func (x *x11Window) eventMask() uint32 {
	if x.passive {
		return xproto.EventMaskNoEvent
	}
	if x.popup {
		return xproto.EventMaskExposure | xproto.EventMaskPointerMotion | xproto.EventMaskButtonPress |
			xproto.EventMaskButtonRelease | xproto.EventMaskKeyPress | xproto.EventMaskKeyRelease
	}
	if x.input != 0 {
		return x11BaseEvents | x11InputEvents
	}
	return x11BaseEvents
}

func (x *x11Window) setTitle(title string) error {
	if title == "" {
		return nil
	}
	return x.setProperty(x.d.atoms.wmName, xproto.AtomString, 8, uint32(len(title)), []byte(title))
}

func (x *x11Window) setProperty(property, kind xproto.Atom, format byte, count uint32, data []byte) error {
	c := x.d.conn
	if x.passive {
		return x.childError(xproto.ChangePropertyChecked(c, xproto.PropModeReplace, x.id, property, kind,
			format, count, data).Check())
	}
	xproto.ChangeProperty(c, xproto.PropModeReplace, x.id, property, kind, format, count, data)
	return nil
}

func (x *x11Window) makeGC() error {
	gc, err := xproto.NewGcontextId(x.d.conn)
	if err != nil {
		return err
	}
	x.gc = gc
	return xproto.CreateGCChecked(x.d.conn, gc, xproto.Drawable(x.id), xproto.GcGraphicsExposures, []uint32{0}).Check()
}

func (x *x11Window) present(img *image.RGBA, r image.Rectangle) error {
	if x.dead {
		return ErrParentGone
	}
	v := x.d.visual
	stride := v.Stride(x.width)
	if x.passive && stride > x.d.maxRows {
		return errors.New("native: X11 frame row exceeds request size")
	}
	if len(x.frame) != stride*x.height {
		x.frame = make([]byte, stride*x.height)
		x.frameOK = false
	}
	y0, y1 := 0, x.height
	partial := img.Rect.Dx() == x.width && img.Rect.Dy() == x.height && r != img.Rect && x.frameOK
	if partial {
		y0, y1 = r.Min.Y-img.Rect.Min.Y, r.Max.Y-img.Rect.Min.Y
	}
	if err := v.Convert(x.frame, img, x.width, x.height, y0, y1); err != nil {
		return err
	}
	if x.passive {
		err := x.presentBackground()
		x.frameOK = err == nil
		return err
	}
	x.frameOK = true
	return x.put(xproto.Drawable(x.id), y0, y1)
}

// put sends rows [y0, y1) of the cached frame in strips that fit a request.
func (x *x11Window) put(dst xproto.Drawable, y0, y1 int) error {
	stride := x.d.visual.Stride(x.width)
	rows := max(1, x.d.maxRows/stride)
	var checks []xproto.PutImageCookie
	for y := y0; y < y1; y += rows {
		n := min(rows, y1-y)
		pixels := x.frame[y*stride : (y+n)*stride]
		if x.passive {
			checks = append(checks, xproto.PutImageChecked(x.d.conn, xproto.ImageFormatZPixmap, dst, x.gc,
				uint16(x.width), uint16(n), 0, int16(y), 0, x.d.depth, pixels))
		} else {
			xproto.PutImage(x.d.conn, xproto.ImageFormatZPixmap, dst, x.gc,
				uint16(x.width), uint16(n), 0, int16(y), 0, x.d.depth, pixels)
		}
	}
	// Queue all strips before the first Check synchronizes with the server.
	for _, check := range checks {
		if err := check.Check(); err != nil {
			return err
		}
	}
	return nil
}

// presentBackground installs a complete frame as the server's window
// background. The server repaints from it when the window is exposed or cleared.
func (x *x11Window) presentBackground() error {
	c := x.d.conn
	pixmap, err := xproto.NewPixmapId(c)
	if err != nil {
		return err
	}
	if err := xproto.CreatePixmapChecked(c, x.d.depth, pixmap, xproto.Drawable(x.id),
		uint16(x.width), uint16(x.height)).Check(); err != nil {
		return x.childError(err)
	}
	// The server retains the pixmap after its ID is freed as long as a
	// window uses it as its background.
	defer func() { _ = xproto.FreePixmapChecked(c, pixmap).Check() }()
	if err := x.put(xproto.Drawable(pixmap), 0, x.height); err != nil {
		return err
	}
	if err := xproto.ChangeWindowAttributesChecked(c, x.id, xproto.CwBackPixmap, []uint32{uint32(pixmap)}).Check(); err != nil {
		return x.childError(err)
	}
	// Have the resized background ready before changing the geometry or mapping.
	if err := xproto.ConfigureWindowChecked(c, x.id, x11SizeMask,
		[]uint32{uint32(x.width), uint32(x.height)}).Check(); err != nil {
		return x.childError(err)
	}
	if err := xproto.MapWindowChecked(c, x.id).Check(); err != nil {
		return x.childError(err)
	}
	return x.childError(xproto.ClearAreaChecked(c, false, x.id, 0, 0, 0, 0).Check())
}

// childError translates errors from requests targeting the child window,
// including when the host destroys the parent between requests.
func (x *x11Window) childError(err error) error {
	switch err.(type) {
	case xproto.WindowError, xproto.DrawableError:
		x.dead = true
		return ErrParentGone
	default:
		return err
	}
}

func (x *x11Window) resize(s Size) error {
	if x.dead {
		return ErrParentGone
	}
	if x.passive {
		if _, err := xproto.GetWindowAttributes(x.d.conn, x.id).Reply(); err != nil {
			return x.childError(err)
		}
	}
	if int(s.Width) == x.width && int(s.Height) == x.height {
		return nil
	}
	x.width, x.height = int(s.Width), int(s.Height)
	x.frameOK = false
	if !x.passive {
		xproto.ConfigureWindow(x.d.conn, x.id, x11SizeMask, []uint32{uint32(s.Width), uint32(s.Height)})
	}
	return nil
}

func (x *x11Window) size() Size            { return Size{int32(x.width), int32(x.height)} }
func (x *x11Window) backingScale() float64 { return 1 }

func (x *x11Window) setInput(m InputMask) {
	if x.passive {
		return
	}
	x.input = m
	if !x.dead {
		xproto.ChangeWindowAttributes(x.d.conn, x.id, xproto.CwEventMask, []uint32{x.eventMask()})
	}
}

func (x *x11Window) pump(limit int) int {
	if x.popup || x.passive {
		return 0
	}
	// xgb reads the socket on its own goroutine, so an event the server has
	// already sent may not be queued yet. A round trip queues everything
	// sent before its reply, as Xlib's XPending would have read it: a host
	// that sends events and then fires the timer sees them handled.
	_, _ = xproto.GetInputFocus(x.d.conn).Reply()
	n := 0
	for n < limit {
		ev, err := x.d.conn.PollForEvent()
		if ev == nil && err == nil {
			break
		}
		n++
		if ev != nil {
			x.d.handle(ev)
		}
		if x.w.closed {
			break
		}
	}
	return n
}

// handle routes one event to the window it belongs to.
func (d *x11Display) handle(ev xgb.Event) {
	switch e := ev.(type) {
	case xproto.ExposeEvent:
		if x := d.windows[e.Window]; x != nil && e.Count == 0 {
			if x.frameOK {
				_ = x.put(xproto.Drawable(x.id), 0, x.height)
			}
			x.w.dispatch(Event{Kind: EventExpose})
		}
	case xproto.ButtonPressEvent:
		d.button(e.Event, e.Detail, e.EventX, e.EventY, e.State, true)
	case xproto.ButtonReleaseEvent:
		d.button(e.Event, e.Detail, e.EventX, e.EventY, e.State, false)
	case xproto.MotionNotifyEvent:
		if x := d.windows[e.Event]; x != nil {
			x.w.dispatch(Event{Kind: EventPointerMove, X: float64(e.EventX), Y: float64(e.EventY),
				Buttons: x11Buttons(e.State), Mods: x11Modifiers(e.State), RawState: uint32(e.State)})
		}
	case xproto.EnterNotifyEvent:
		d.crossing(e.Event, e.EventX, e.EventY, e.State, EventPointerEnter)
	case xproto.LeaveNotifyEvent:
		d.crossing(e.Event, e.EventX, e.EventY, e.State, EventPointerLeave)
	case xproto.KeyPressEvent:
		d.key(e, true)
	case xproto.KeyReleaseEvent:
		d.key(xproto.KeyPressEvent(e), false)
	default:
		d.handleSystem(ev)
	}
}

// handleSystem routes the clipboard, XEmbed, focus and lifecycle events.
func (d *x11Display) handleSystem(ev xgb.Event) {
	switch e := ev.(type) {
	case xproto.SelectionRequestEvent:
		if x := d.windows[e.Owner]; x != nil {
			x.supplyClipboard(e)
		}
	case xproto.SelectionClearEvent:
		if x := d.windows[e.Owner]; x != nil && e.Selection == d.atoms.clipboard {
			x.copied = ""
		}
	case xproto.SelectionNotifyEvent:
		for _, x := range d.windows {
			if x.pasteRequestor != 0 && x.pasteRequestor == e.Requestor {
				x.receiveClipboard(e)
				break
			}
		}
	case xproto.ClientMessageEvent:
		d.embedMessage(&e)
	case xproto.FocusInEvent:
		if x := d.windows[e.Event]; x != nil && x.input != 0 && e.Mode == xproto.NotifyModeNormal &&
			e.Detail != xproto.NotifyDetailInferior && e.Detail != xproto.NotifyDetailPointer {
			x.w.dispatch(Event{Kind: EventFocusIn})
		}
	case xproto.FocusOutEvent:
		// Taking direct focus from PointerRoot first drops the implicit
		// pointer focus.
		if x := d.windows[e.Event]; x != nil && e.Mode == xproto.NotifyModeNormal &&
			e.Detail != xproto.NotifyDetailInferior && (x.input == 0 || e.Detail != xproto.NotifyDetailPointer) {
			x.w.dispatch(Event{Kind: EventFocusOut})
		}
	case xproto.UnmapNotifyEvent:
		if x := d.windows[e.Window]; x != nil && e.Event == e.Window && !x.popup {
			d.resetKeys()
			x.w.dispatch(Event{Kind: EventFocusOut})
		}
	case xproto.DestroyNotifyEvent:
		if x := d.windows[e.Window]; x != nil && e.Event == e.Window {
			if !x.popup {
				d.resetKeys()
			}
			x.dead = true
			delete(d.windows, e.Window)
			x.w.dispatch(Event{Kind: EventDestroyed})
		}
	case xproto.MappingNotifyEvent:
		if e.Request == xproto.MappingKeyboard || e.Request == xproto.MappingModifier {
			_ = d.loadKeymap(xproto.Setup(d.conn))
		}
	}
}

// embedMessage handles the XEmbed messages from the embedder.
func (d *x11Display) embedMessage(e *xproto.ClientMessageEvent) {
	x := d.windows[e.Window]
	if x == nil || e.Type != d.atoms.embed || e.Format != 32 {
		return
	}
	data := e.Data.Data32
	switch data[1] {
	case 0: // XEMBED_EMBEDDED_NOTIFY
		x.embedder = xproto.Window(data[3])
	case 4: // XEMBED_FOCUS_IN
		if x.input != 0 {
			x.w.dispatch(Event{Kind: EventFocusIn})
		}
	case 2, 5: // XEMBED_WINDOW_DEACTIVATE, XEMBED_FOCUS_OUT
		x.w.dispatch(Event{Kind: EventFocusOut})
	}
}

func (d *x11Display) button(win xproto.Window, button xproto.Button, x, y int16, state uint16, down bool) {
	w := d.windows[win]
	if w == nil {
		return
	}
	e := Event{X: float64(x), Y: float64(y), Buttons: x11Buttons(state), Mods: x11Modifiers(state),
		RawButton: uint32(button), RawState: uint32(state), Clicks: 1}
	if dx, dy, ok := x11Wheel(byte(button)); ok {
		if !down {
			return
		}
		e.Kind, e.WheelX, e.WheelY = EventWheel, dx, dy
	} else {
		e.Kind, e.Button = EventPointerUp, x11Button(byte(button))
		if down {
			e.Kind = EventPointerDown
		}
	}
	w.w.dispatch(e)
}

func (d *x11Display) crossing(win xproto.Window, x, y int16, state uint16, kind EventKind) {
	if w := d.windows[win]; w != nil {
		w.w.dispatch(Event{Kind: kind, X: float64(x), Y: float64(y), Buttons: x11Buttons(state),
			Mods: x11Modifiers(state), RawState: uint32(state)})
	}
}

// key dispatches a key event and hands a key the child does not use to the
// host, as X would have propagated it had the child not selected keys.
//
// A release goes to the host exactly when its press did, also after the
// focus moved, since X then still delivers it to the child. A press of a
// key that is still down (detectable auto-repeat, or a lost release) and a
// press right after a release of the same key with the same non-zero time
// (X's auto-repeat) are repeats: they are dispatched like any other press but
// keep the decision and target of the press they repeat, so a held key never
// switches between the editor and the host. Popups never hand keys on, and a
// press consumed in a popup keeps its release and repeats from reaching the
// host through the child.
func (d *x11Display) key(ev xproto.KeyPressEvent, press bool) {
	x := d.windows[ev.Event]
	if x == nil {
		return
	}
	id := x11KeyID{press, ev.Detail, ev.Time}
	if d.takeEcho(id) {
		return // an embedder sent back what the child handed on
	}
	sym := d.keymap.lookup(int(ev.Detail), ev.State)
	e := Event{Kind: EventKeyUp, Key: keysymKey(sym), Mods: x11Modifiers(ev.State),
		RawKey: sym, x11Keycode: uint32(ev.Detail), RawState: uint32(ev.State)}
	if press {
		e.Kind = EventKeyDown
	}
	if ev.State&xControlMask == 0 {
		e.Rune = keysymRune(sym)
	}
	used := x.w.dispatch(e)
	last := d.lastKey
	d.lastKey = id
	held := &d.keys[ev.Detail]
	forwards := !x.popup && !x.passive && !x.dead && !x.w.closed
	if !press {
		if held.forwarded && held.down && forwards {
			x.forwardKey(ev, false, held)
		}
		held.down = false
		return
	}
	repeat := held.down || ev.Time != 0 && last == x11KeyID{false, ev.Detail, ev.Time}
	if !repeat {
		*held = x11HeldKey{forwarded: !used && !x.popup}
		if held.forwarded && forwards {
			held.target, held.child, held.mask = x.keyTarget()
		}
	}
	held.down = true
	if held.forwarded && forwards {
		x.forwardKey(ev, true, held)
	}
}

// resetKeys forgets held keys and remembered echoes when the child is
// unmapped or destroyed.
func (d *x11Display) resetKeys() {
	d.keys = [256]x11HeldKey{}
	d.lastKey = x11KeyID{}
	d.echoes = d.echoes[:0]
}

// takeEcho reports whether id matches a forwarded event and forgets that
// entry. An event sent with CurrentTime (time 0) cannot be told from its
// echo: a genuine one that arrives before the echo is dropped in its place.
func (d *x11Display) takeEcho(id x11KeyID) bool {
	for i, e := range d.echoes {
		if e == id {
			d.echoes = append(d.echoes[:i], d.echoes[i+1:]...)
			return true
		}
	}
	return false
}

func (d *x11Display) addEcho(id x11KeyID) {
	if len(d.echoes) == x11EchoLimit {
		d.echoes = append(d.echoes[:0], d.echoes[1:]...)
	}
	d.echoes = append(d.echoes, id)
}

// keyTarget finds the window X propagates a key press to from the child: the
// first ancestor below the root where a client selects KeyPress. It returns
// no target when a window's do-not-propagate mask stops the key first, as X
// then discards it, or when the tree cannot be read. When no window up to the
// root selects keys it returns the parent and no mask, which sends to the
// client that created the parent.
func (x *x11Window) keyTarget() (target, child xproto.Window, mask uint32) {
	c := x.d.conn
	parent := xproto.Window(0)
	for w := x.id; ; {
		tree, err := xproto.QueryTree(c, w).Reply()
		if err != nil {
			return 0, 0, 0
		}
		if tree.Parent == 0 || tree.Parent == tree.Root {
			return parent, x.id, xproto.EventMaskNoEvent
		}
		if parent == 0 {
			parent = tree.Parent
		}
		attr, err := xproto.GetWindowAttributes(c, tree.Parent).Reply()
		if err != nil {
			return 0, 0, 0
		}
		if attr.AllEventMasks&xproto.EventMaskKeyPress != 0 {
			return tree.Parent, w, xproto.EventMaskKeyPress
		}
		if attr.DoNotPropagateMask&xproto.EventMaskKeyPress != 0 {
			return 0, 0, 0
		}
		w = tree.Parent
	}
}

// forwardKey sends the original key event to the window its press went to,
// in that window's coordinates. A release sent by selection reaches only the
// clients that select releases there, as X would have delivered it.
func (x *x11Window) forwardKey(ev xproto.KeyPressEvent, press bool, held *x11HeldKey) {
	if held.target == 0 {
		return
	}
	c := x.d.conn
	tr, err := xproto.TranslateCoordinates(c, ev.Event, held.target, ev.EventX, ev.EventY).Reply()
	if err != nil {
		return
	}
	ev.Event, ev.Child, ev.EventX, ev.EventY = held.target, held.child, tr.DstX, tr.DstY
	bytes, mask := ev.Bytes(), held.mask
	if !press {
		bytes = xproto.KeyReleaseEvent(ev).Bytes()
		if mask != 0 {
			mask = xproto.EventMaskKeyRelease
		}
	}
	xproto.SendEvent(c, false, held.target, mask, string(bytes))
	x.d.addEcho(x11KeyID{press, ev.Detail, ev.Time})
}

func (x *x11Window) capture() bool {
	if x.passive {
		return false
	}
	r, err := xproto.GrabPointer(x.d.conn, false, x.id, xproto.EventMaskButtonMotion|xproto.EventMaskButtonRelease,
		xproto.GrabModeAsync, xproto.GrabModeAsync, 0, 0, xproto.TimeCurrentTime).Reply()
	return err == nil && r.Status == xproto.GrabStatusSuccess
}

func (x *x11Window) releaseCapture() {
	xproto.UngrabPointer(x.d.conn, xproto.TimeCurrentTime)
}

func (x *x11Window) focus() {
	if x.passive {
		return
	}
	if x.embedder != 0 {
		ev := xproto.ClientMessageEvent{Format: 32, Window: x.embedder, Type: x.d.atoms.embed,
			Data: xproto.ClientMessageDataUnionData32New([]uint32{0, 3, 0, 0, 0})} // XEMBED_REQUEST_FOCUS
		xproto.SendEvent(x.d.conn, false, x.embedder, xproto.EventMaskNoEvent, string(ev.Bytes()))
		return
	}
	xproto.SetInputFocus(x.d.conn, xproto.InputFocusParent, x.id, xproto.TimeCurrentTime)
}

// allocColor asks the server for the color, as XAllocColor in the parent's
// colormap did, and returns the levels that convert to the allocated pixel.
func (x *x11Window) allocColor(r, g, b uint8) (red, green, blue uint8) {
	d, key := x.d, [3]uint8{r, g, b}
	if c, ok := d.colors[key]; ok {
		return c[0], c[1], c[2]
	}
	if x.dead {
		return r, g, b
	}
	reply, err := xproto.AllocColor(d.conn, d.colormap, uint16(r)*257, uint16(g)*257, uint16(b)*257).Reply()
	if err != nil {
		return r, g, b
	}
	v := d.visual
	c := [3]uint8{pixfmt.Level(v.Red, reply.Pixel), pixfmt.Level(v.Green, reply.Pixel), pixfmt.Level(v.Bl, reply.Pixel)}
	if d.colors == nil {
		d.colors = make(map[[3]uint8][3]uint8)
	}
	d.colors[key] = c
	return c[0], c[1], c[2]
}

func (x *x11Window) modifiers() (mods Modifiers, raw uint32) {
	r, err := xproto.QueryPointer(x.d.conn, x.id).Reply()
	if err != nil {
		return 0, 0
	}
	return x11Modifiers(r.Mask), uint32(r.Mask)
}

// X cursor font glyphs.
var x11CursorGlyphs = map[Cursor]uint16{
	CursorArrow: 68, CursorHand: 60, CursorIBeam: 152, CursorResizeH: 108, CursorResizeV: 116, CursorCrosshair: 34,
}

func (x *x11Window) setCursor(c Cursor) {
	d := x.d
	cur, ok := d.cursors[c]
	if !ok {
		var err error
		if cur, err = xproto.NewCursorId(d.conn); err != nil {
			return
		}
		if c == CursorHidden {
			var pix xproto.Pixmap
			if pix, err = xproto.NewPixmapId(d.conn); err != nil {
				return
			}
			xproto.CreatePixmap(d.conn, 1, pix, xproto.Drawable(x.id), 1, 1)
			xproto.CreateCursor(d.conn, cur, pix, pix, 0, 0, 0, 0, 0, 0, 0, 0)
			xproto.FreePixmap(d.conn, pix)
		} else {
			if d.font == 0 {
				if d.font, err = xproto.NewFontId(d.conn); err != nil {
					return
				}
				xproto.OpenFont(d.conn, d.font, 6, "cursor")
			}
			glyph := x11CursorGlyphs[c]
			xproto.CreateGlyphCursor(d.conn, cur, d.font, d.font, glyph, glyph+1, 0, 0, 0, 0xffff, 0xffff, 0xffff)
		}
		d.cursors[c] = cur
	}
	xproto.ChangeWindowAttributes(d.conn, x.id, xproto.CwCursor, []uint32{uint32(cur)})
}

func (x *x11Window) setClipboardText(text string) error {
	if x.passive {
		return ErrUnsupported
	}
	if x.dead || text == "" || len(text) > maxClipboardBytes {
		return errors.New("native: clipboard text empty or too long")
	}
	c := x.d.conn
	xproto.SetSelectionOwner(c, x.id, x.d.atoms.clipboard, xproto.TimeCurrentTime)
	r, err := xproto.GetSelectionOwner(c, x.d.atoms.clipboard).Reply()
	if err != nil || r.Owner != x.id {
		return errors.New("native: clipboard ownership refused")
	}
	x.copied = text
	return nil
}

func (x *x11Window) discardPaste() {
	if x.pasteRequestor != 0 {
		xproto.DestroyWindow(x.d.conn, x.pasteRequestor)
	}
	x.pasteRequestor, x.pasteTarget = 0, 0
}

func (x *x11Window) requestPaste(target xproto.Atom) {
	x.pasteTarget = target
	xproto.ConvertSelection(x.d.conn, x.pasteRequestor, x.d.atoms.clipboard, target, x.d.atoms.paste,
		xproto.TimeCurrentTime)
}

func (x *x11Window) requestClipboardText() {
	if x.passive {
		return
	}
	if x.dead {
		x.w.dispatch(Event{Kind: EventClipboard})
		return
	}
	x.discardPaste()
	// A new request replaces an unanswered one. Its window identifies late
	// replies without a timeout or a distinct atom per paste.
	id, err := xproto.NewWindowId(x.d.conn)
	if err == nil {
		err = xproto.CreateWindowChecked(x.d.conn, 0, id, x.id, 0, 0, 1, 1, 0, xproto.WindowClassInputOutput, 0,
			xproto.CwBackPixel|xproto.CwBorderPixel, []uint32{0, 0}).Check()
	}
	if err != nil {
		x.w.dispatch(Event{Kind: EventClipboard})
		return
	}
	x.pasteRequestor = id
	x.requestPaste(x.d.atoms.utf8)
}

func (x *x11Window) supplyClipboard(r xproto.SelectionRequestEvent) {
	c := x.d.conn
	reply := xproto.SelectionNotifyEvent{Time: r.Time, Requestor: r.Requestor, Selection: r.Selection, Target: r.Target}
	property := r.Property
	if property == 0 {
		property = r.Target
	}
	if x.copied != "" && r.Selection == x.d.atoms.clipboard {
		switch r.Target {
		case x.d.atoms.targets:
			data := make([]byte, 12)
			for i, a := range []xproto.Atom{x.d.atoms.targets, x.d.atoms.utf8, xproto.AtomString} {
				xgb.Put32(data[4*i:], uint32(a))
			}
			xproto.ChangeProperty(c, xproto.PropModeReplace, r.Requestor, property, xproto.AtomAtom, 32, 3, data)
			reply.Property = property
		case x.d.atoms.utf8:
			xproto.ChangeProperty(c, xproto.PropModeReplace, r.Requestor, property, x.d.atoms.utf8, 8,
				uint32(len(x.copied)), []byte(x.copied))
			reply.Property = property
		case xproto.AtomString:
			latin1 := latin1Bytes(x.copied)
			xproto.ChangeProperty(c, xproto.PropModeReplace, r.Requestor, property, xproto.AtomString, 8,
				uint32(len(latin1)), latin1)
			reply.Property = property
		}
	}
	xproto.SendEvent(c, false, r.Requestor, xproto.EventMaskNoEvent, string(reply.Bytes()))
}

func (x *x11Window) receiveClipboard(e xproto.SelectionNotifyEvent) {
	if x.pasteTarget == 0 || e.Selection != x.d.atoms.clipboard || e.Target != x.pasteTarget {
		return
	}
	if e.Property == 0 && e.Target == x.d.atoms.utf8 {
		x.requestPaste(xproto.AtomString)
		return
	}
	out := Event{Kind: EventClipboard}
	if e.Property == x.d.atoms.paste {
		r, err := xproto.GetProperty(x.d.conn, true, x.pasteRequestor, x.d.atoms.paste, xproto.GetPropertyTypeAny,
			0, maxClipboardBytes/4).Reply()
		if err == nil && r.Type == e.Target && r.Format == 8 && r.BytesAfter == 0 {
			out.Text, out.Ok = string(r.Value), true
			if r.Type == xproto.AtomString {
				out.Text = latin1String(r.Value)
			}
		}
	}
	x.discardPaste()
	x.w.dispatch(out)
}

func latin1Bytes(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			r = '?'
		}
		out = append(out, byte(r))
	}
	return out
}

func latin1String(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func (x *x11Window) openPopup(owner *Window, o PopupOptions) (*Window, error) {
	if x.passive {
		return nil, ErrUnsupported
	}
	if x.dead {
		return nil, ErrParentGone
	}
	d, c := x.d, x.d.conn
	var px, py int
	if o.AtPointer {
		r, err := xproto.QueryPointer(c, x.id).Reply()
		if err != nil {
			return nil, err
		}
		px, py = int(r.RootX), int(r.RootY)
	} else {
		r, err := xproto.TranslateCoordinates(c, x.id, d.screen.Root, int16(o.At.X), int16(o.At.Y)).Reply()
		if err != nil {
			return nil, err
		}
		px, py = int(r.DstX), int(r.DstY)
	}
	width, height := int(o.Size.Width), int(o.Size.Height)
	px = max(0, min(px, int(d.screen.WidthInPixels)-width))
	py = max(0, min(py, int(d.screen.HeightInPixels)-height))
	id, err := xproto.NewWindowId(c)
	if err != nil {
		return nil, err
	}
	w := &Window{handler: o.Handler, owner: owner}
	p := &x11Window{d: d, w: w, id: id, popup: true, width: width, height: height}
	if err := xproto.CreateWindowChecked(c, d.depth, id, d.screen.Root, int16(px), int16(py), uint16(width),
		uint16(height), 0, xproto.WindowClassInputOutput, d.visualID,
		xproto.CwOverrideRedirect|xproto.CwSaveUnder|xproto.CwEventMask|xproto.CwColormap,
		[]uint32{1, 1, p.eventMask(), uint32(d.colormap)}).Check(); err != nil {
		return nil, err
	}
	w.backend = p
	d.windows[id] = p
	_ = p.setTitle(o.Title) // interactive windows set the title asynchronously
	if err := p.makeGC(); err != nil {
		p.close()
		return nil, err
	}
	xproto.ConfigureWindow(c, id, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove})
	xproto.MapWindow(c, id)
	pg, err1 := xproto.GrabPointer(c, false, id, xproto.EventMaskPointerMotion|xproto.EventMaskButtonPress|
		xproto.EventMaskButtonRelease, xproto.GrabModeAsync, xproto.GrabModeAsync, 0, 0, xproto.TimeCurrentTime).Reply()
	kg, err2 := xproto.GrabKeyboard(c, false, id, xproto.TimeCurrentTime, xproto.GrabModeAsync, xproto.GrabModeAsync).Reply()
	if err1 != nil || err2 != nil || pg.Status != xproto.GrabStatusSuccess || kg.Status != xproto.GrabStatusSuccess {
		w.Close()
		return nil, errors.New("native: popup could not grab input")
	}
	x.popups = append(x.popups, w)
	return w, nil
}

func (x *x11Window) popupMenu([]MenuItem, image.Point) (int, error) { return -1, ErrUnsupported }

func (x *x11Window) cancelMenu()                {}
func (x *x11Window) alert(string, string) error { return ErrUnsupported }
func (x *x11Window) openFile(FileDialog) (path string, ok bool, err error) {
	return "", false, ErrUnsupported
}

func (x *x11Window) alive() bool {
	if x.dead {
		return false
	}
	_, err := xproto.GetWindowAttributes(x.d.conn, x.id).Reply()
	return err == nil
}

func (x *x11Window) native() uintptr { return uintptr(x.id) }

func (x *x11Window) close() {
	d := x.d
	if x.popup {
		xproto.UngrabKeyboard(d.conn, xproto.TimeCurrentTime)
		xproto.UngrabPointer(d.conn, xproto.TimeCurrentTime)
		xproto.DestroyWindow(d.conn, x.id)
		delete(d.windows, x.id)
		if owner := x.w.owner; owner != nil {
			if ow, ok := owner.backend.(*x11Window); ok {
				for i, p := range ow.popups {
					if p == x.w {
						ow.popups = append(ow.popups[:i], ow.popups[i+1:]...)
						break
					}
				}
			}
		}
		// Make the ungrab and destroy take effect before the caller moves on.
		_, _ = xproto.GetInputFocus(d.conn).Reply()
		return
	}
	for _, p := range append([]*Window(nil), x.popups...) {
		p.Close()
	}
	if !x.dead {
		if x.passive {
			_ = xproto.DestroyWindowChecked(d.conn, x.id).Check()
		} else {
			xproto.DestroyWindow(d.conn, x.id)
			_, _ = xproto.GetInputFocus(d.conn).Reply() // flush before closing
		}
	}
	x.dead = true
	d.conn.Close() // also releases the GC, cursors and font
}
