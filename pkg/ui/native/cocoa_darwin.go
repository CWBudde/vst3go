//go:build darwin

package native

// AppKit backend: an NSView subclass registered at run time through the
// Objective-C runtime, with purego instead of cgo. See
// cocoa_runtime_darwin.go for the bindings and their ABI notes.
//
// Memory management is manual (no ARC): every object we alloc or retain is
// released in close, and each entry point from Go or from AppKit runs in
// its own autorelease pool.
//
// No Go pointer is handed to Objective-C. Views map to their Go state
// through cocoaViews, keyed by the NSView pointer; the entry is removed in
// close while the view is still retained, so a later view at the same
// address can never reach a stale entry.

import (
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"unicode/utf8"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/cwbudde/vst3go/pkg/ui/native/internal/pixfmt"
)

const (
	cocoaTrackingOptions = 0x01 | 0x02 | 0x80 | 0x200 | 0x400 // EnteredAndExited, MouseMoved, ActiveAlways, InVisibleRect, EnabledDuringMouseDrag
	cocoaPanelStyle      = 1 << 7                             // NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
	cocoaBackingBuffered = 2
	cocoaPopUpMenuLevel  = 101 // NSPopUpMenuWindowLevel
	cocoaBitmapInfo      = 4<<12 | 5
	cocoaModalOK         = 1
	cocoaInterpNone      = 1
	cocoaAlertInfo       = 1 // NSAlertStyleInformational
)

// cocoaMonitorMask selects the events a popup takes from the rest of the
// application: presses, releases, drags, wheel and keys.
const cocoaMonitorMask = 1<<cocoaLeftMouseDown | 1<<cocoaLeftMouseUp | 1<<cocoaRightMouseDown |
	1<<cocoaRightMouseUp | 1<<cocoaLeftMouseDragged | 1<<cocoaRightMouseDragged | 1<<cocoaKeyDown |
	1<<cocoaKeyUp | 1<<cocoaScrollWheel | 1<<cocoaOtherMouseDown | 1<<cocoaOtherMouseUp |
	1<<cocoaOtherMouseDragged

var cocoaSelectorTypes = map[objc.SEL]uint64{
	selMouseDown: cocoaLeftMouseDown, selMouseUp: cocoaLeftMouseUp, selMouseDragged: cocoaLeftMouseDragged,
	selRightMouseDown: cocoaRightMouseDown, selRightMouseUp: cocoaRightMouseUp,
	selRightMouseDragged: cocoaRightMouseDragged, selOtherMouseDown: cocoaOtherMouseDown,
	selOtherMouseUp: cocoaOtherMouseUp, selOtherMouseDragged: cocoaOtherMouseDragged,
	selScrollWheel: cocoaScrollWheel, selMouseEntered: cocoaMouseEntered, selMouseMoved: cocoaMouseMoved,
	selMouseExited: cocoaMouseExited, selKeyDown: cocoaKeyDown, selKeyUp: cocoaKeyUp,
}

// cocoaViews maps our views to their state. Main thread only.
var cocoaViews = map[objc.ID]*cocoaWindow{}

type cocoaWindow struct {
	w      *Window
	view   objc.ID
	panel  objc.ID // popups only
	popup  bool
	owner  *cocoaWindow
	popups []*Window
	dead   bool

	width, height int32
	scale         float64 // backing scale last reported; 0 while opening
	input         InputMask
	buttons       ButtonMask

	image   uintptr // CGImageRef of the last frame
	frame   []byte
	frameW  int
	frameH  int
	frameOK bool

	tracking     objc.ID
	cursor       Cursor
	hidden       bool
	pastePending bool

	menu       objc.ID
	menuGen    uint64
	choice     int
	choiceGen  uint64
	monitor    objc.ID
	monitorBlk objc.Block
	inMonitor  int
	passEvent  objc.ID
}

const backendPlatform = NSView

func openBackend(w *Window, platform Platform, parent uintptr, o Options) (backend, error) {
	if platform != backendPlatform {
		return nil, ErrUnsupported
	}
	if err := cocoaLoad(); err != nil {
		return nil, err
	}
	if !cocoaMainThread() {
		return nil, ErrWrongThread
	}
	defer cocoaPool()()
	p := objc.ID(parent)
	if !msgBool(p, selIsKindOfClass, objc.ID(clsNSView)) {
		return nil, errors.New("native: parent is not an NSView")
	}
	frame := cocoaChildFrame(msgRect(p, selBounds), msgBool(p, selIsFlipped),
		float64(o.Size.Width), float64(o.Size.Height))
	view := msgInitRect(cocoaAlloc(cocoaViewClass), selInitWithFrame, frame)
	if view == 0 {
		return nil, errors.New("native: could not create the NSView")
	}
	c := &cocoaWindow{w: w, view: view, width: o.Size.Width, height: o.Size.Height, input: o.Input}
	// Handlers can run during addSubview: (backing changes), and may call
	// Window methods, so the backend must be in place first.
	w.backend = c
	cocoaViews[view] = c
	view.Send(selSetAutoresizing, uint64(0))
	c.updateTracking()
	p.Send(selAddSubview, view)
	c.scale = c.backingScale()
	return c, nil
}

// Class registration.

var cocoaCustomTypes = []byte("v@:@\x00")

func cocoaRegisterViewClass() error {
	// Objective-C classes are process-wide, while every vst3go plugin has
	// its own Go runtime and callbacks. The address of a package variable
	// makes the name unique per loaded image.
	name := fmt.Sprintf("VST3GoNativeView_%x", uintptr(unsafe.Pointer(&cocoaOnce)))
	cls := objcAllocClassPair(clsNSView, name, 0)
	if cls == 0 {
		return fmt.Errorf("native: class %s already exists", name)
	}
	// One purego callback per signature, shared by the selectors of that
	// signature; each callback switches on _cmd. drawRect: is declared
	// without its NSRect: the caller passes self and _cmd in x0/x1 (arm64)
	// or rdi/rsi (amd64) and the rect in d0-d3 (arm64) or on the stack
	// (amd64, MEMORY class), so a callee that reads only the first two
	// integer arguments is ABI-safe and never touches the rect.
	var (
		impVoid   = purego.NewCallback(cocoaImpVoid)
		impVoidID = purego.NewCallback(cocoaImpVoidID)
		impBool   = purego.NewCallback(cocoaImpBool)
		impBoolID = purego.NewCallback(cocoaImpBoolID)
	)
	override := func(sel objc.SEL, imp uintptr) bool {
		m := objcGetInstMethod(clsNSView, sel)
		return m != 0 && objcAddMethod(cls, sel, imp, objcMethodTypes(m))
	}
	ok := true
	for _, s := range []objc.SEL{selDrawRect, selBackingChanged, selResetCursorRects} {
		ok = ok && override(s, impVoid)
	}
	for _, s := range []objc.SEL{selIsFlipped, selIsOpaque, selAcceptsFirstResp, selBecomeFirstResp, selResignFirstResp} {
		ok = ok && override(s, impBool)
	}
	for _, s := range []objc.SEL{selAcceptsFirstMouse, selKeyEquivalent} {
		ok = ok && override(s, impBoolID)
	}
	for s := range cocoaSelectorTypes {
		ok = ok && override(s, impVoidID)
	}
	ok = ok && override(selWillMoveToWindow, impVoidID)
	types := uintptr(unsafe.Pointer(&cocoaCustomTypes[0])) // copied by the runtime
	for _, s := range []objc.SEL{selMenuSelect, selWindowResign, selClipboardRead} {
		ok = ok && objcAddMethod(cls, s, impVoidID, types)
	}
	if !ok {
		return errors.New("native: could not add NSView methods")
	}
	objcRegisterClass(cls)
	cocoaViewClass = cls
	return nil
}

func cocoaRecover() {
	if r := recover(); r != nil {
		// Never unwind through AppKit frames.
		log.Printf("native: panic in Cocoa callback: %v", r)
	}
}

// cocoaSuper calls NSView's implementation. The super class is fixed rather
// than taken from the object, so KVO's isa swizzling cannot cause a loop.
func cocoaSuper(self objc.ID, sel objc.SEL, args ...any) uintptr {
	return objcMsgSendSuper(&objcSuper{receiver: self, superClass: clsNSView}, sel, args...)
}

func cocoaSuperBool(self objc.ID, sel objc.SEL, args ...any) bool {
	return objcMsgSendSuperBool(&objcSuper{receiver: self, superClass: clsNSView}, sel, args...)
}

func cocoaImpVoid(self objc.ID, cmd objc.SEL) {
	defer cocoaRecover()
	defer cocoaPool()()
	c := cocoaViews[self]
	switch cmd {
	case selDrawRect:
		cocoaDraw(self, c)
	case selBackingChanged:
		cocoaSuper(self, cmd)
		self.Send(selSetNeedsDisplay, true)
		// AppKit also calls this when the view joins a window, and on
		// changes that keep the scale; report only real scale changes.
		if c != nil && c.scale != 0 && c.backingScale() != c.scale {
			c.scale = c.backingScale()
			cocoaRetain(self)
			defer cocoaRelease(self)
			c.w.dispatch(Event{Kind: EventBackingChanged})
		}
	case selResetCursorRects:
		cocoaSuper(self, cmd)
		if c != nil {
			msgRectCursor(self, selAddCursorRect, msgRect(self, selBounds), cocoaCursor(c.cursor))
		}
	}
}

func cocoaImpBool(self objc.ID, cmd objc.SEL) bool {
	defer cocoaRecover()
	switch cmd {
	case selIsFlipped, selIsOpaque:
		return true
	}
	defer cocoaPool()()
	c := cocoaViews[self]
	switch cmd {
	case selAcceptsFirstResp:
		return c != nil && !c.dead && !c.popup && c.input&InputKeyboard != 0
	case selBecomeFirstResp, selResignFirstResp:
		cocoaRetain(self)
		defer cocoaRelease(self)
		accepted := cocoaSuperBool(self, cmd)
		if accepted && c != nil && !c.dead && c.input&InputKeyboard != 0 {
			kind := EventFocusIn
			if cmd == selResignFirstResp {
				kind = EventFocusOut
			}
			c.w.dispatch(Event{Kind: kind})
		}
		return accepted
	}
	return false
}

func cocoaImpBoolID(self objc.ID, cmd objc.SEL, arg objc.ID) bool {
	defer cocoaRecover()
	switch cmd {
	case selAcceptsFirstMouse:
		return true
	case selKeyEquivalent:
		defer cocoaPool()()
		// The handler may close the window; keep the view alive until the
		// method returns.
		cocoaRetain(self)
		defer cocoaRelease(self)
		if c := cocoaViews[self]; c != nil && !c.dead && c.keyEquivalent(arg) {
			return true
		}
		return cocoaSuperBool(self, cmd, arg)
	}
	return false
}

func cocoaImpVoidID(self objc.ID, cmd objc.SEL, arg objc.ID) {
	defer cocoaRecover()
	defer cocoaPool()()
	c := cocoaViews[self]
	if c != nil {
		// The handler may close the window; keep the view alive until the
		// method returns.
		cocoaRetain(self)
		defer cocoaRelease(self)
	}
	switch cmd {
	case selWillMoveToWindow:
		cocoaWillMoveToWindow(self, c, arg)
		return
	case selMenuSelect:
		if c != nil {
			c.choice, c.choiceGen = int(int64(msgU(arg, selTag))), c.menuGen
		}
		return
	case selWindowResign:
		if c != nil && !c.dead {
			c.blur()
		}
		return
	case selClipboardRead:
		if c != nil && !c.dead {
			c.deliverClipboard()
		}
		return
	}
	t, ok := cocoaSelectorTypes[cmd]
	if !ok || c == nil || c.dead {
		return
	}
	c.event(self, cmd, arg, t)
}

func cocoaWillMoveToWindow(self objc.ID, c *cocoaWindow, window objc.ID) {
	previous := self.Send(selWindow)
	center := cocoaClassSend(clsNSNotificationCenter, selDefaultCenter)
	center.Send(selRemoveObsName, self, cocoaResignKeyName, objc.ID(0))
	cocoaSuper(self, selWillMoveToWindow, window)
	if c == nil || c.dead {
		return
	}
	if window != 0 {
		center.Send(selAddObserver, self, selWindowResign, cocoaResignKeyName, window)
	}
	if previous != 0 && previous != window {
		c.blur()
	}
}

// blur reports lost focus, as the cgo editors did when the window resigned
// key or the view left it, and ends a drag in progress.
func (c *cocoaWindow) blur() {
	if c.buttons != 0 {
		c.buttons = 0
		c.w.dispatch(Event{Kind: EventCaptureLost})
		if c.dead {
			return
		}
	}
	c.w.dispatch(Event{Kind: EventFocusOut})
}

func cocoaDraw(self objc.ID, c *cocoaWindow) {
	ctx := uintptr(cocoaClassSend(clsNSGraphicsContext, selCurrentContext).Send(selCGContext))
	if ctx == 0 {
		return
	}
	bounds := msgRect(self, selBounds)
	if c == nil || c.image == 0 {
		// The view is opaque: never leave its area undefined.
		cgSetRGBFill(ctx, 0, 0, 0, 1)
		cgFillRect(ctx, bounds)
		return
	}
	cgSaveGState(ctx)
	cgSetInterpolation(ctx, cocoaInterpNone)
	// The view is flipped; CGContextDrawImage draws bottom-up, so flip the
	// CTM back, as draw_panel did.
	cgTranslateCTM(ctx, 0, bounds.H)
	cgScaleCTM(ctx, 1, -1)
	cgDrawImage(ctx, bounds, c.image)
	cgRestoreGState(ctx)
}

// Events.

func (c *cocoaWindow) hover() bool    { return c.popup || c.input&InputHover != 0 }
func (c *cocoaWindow) keyboard() bool { return c.popup || c.input&InputKeyboard != 0 }

func (c *cocoaWindow) topPopup() *cocoaWindow {
	if len(c.popups) == 0 {
		return nil
	}
	p, _ := c.popups[len(c.popups)-1].backend.(*cocoaWindow)
	return p
}

func (c *cocoaWindow) event(self objc.ID, cmd objc.SEL, ev objc.ID, t uint64) {
	kind := cocoaEventKind(t)
	isKey := kind == EventKeyDown || kind == EventKeyUp
	hoverKind := t == cocoaMouseMoved || kind == EventPointerEnter || kind == EventPointerLeave
	// While a popup is open it takes the owner's input. Real events reach
	// it through the local event monitor first; this covers events sent to
	// the owner directly, as capture harnesses do.
	if p := c.topPopup(); p != nil && !hoverKind {
		switch {
		case isKey && ev == c.passEvent:
			c.passEvent = 0 // the popup already declined it
		case isKey:
			if p.key(ev, kind) || c.dead {
				return
			}
		default:
			p.pointer(ev, t, p.pointFrom(ev, c.view.Send(selWindow)))
			return
		}
	}
	switch {
	case hoverKind && !c.hover():
		cocoaSuper(self, cmd, ev)
	case isKey && !c.keyboard():
		cocoaSuper(self, cmd, ev)
	case isKey:
		if !c.key(ev, kind) && !c.dead {
			cocoaSuper(self, cmd, ev) // let the host see unhandled keys
		}
	default:
		point := msgPointConv(c.view, selConvertFromView, msgPoint(ev, selLocationInWindow), 0)
		if !c.pointer(ev, t, point) && !c.dead {
			switch t {
			case cocoaScrollWheel, cocoaOtherMouseDown, cocoaOtherMouseUp, cocoaOtherMouseDragged:
				cocoaSuper(self, cmd, ev)
			}
		}
	}
}

// pointFrom converts an event's location to this view, from the window the
// location is relative to (screen coordinates for a nil window).
func (c *cocoaWindow) pointFrom(ev, window objc.ID) cgPoint {
	loc := msgPoint(ev, selLocationInWindow)
	if window != 0 {
		r := msgRectConv(window, selRectToScreen, cgRect{X: loc.X, Y: loc.Y})
		loc = cgPoint{X: r.X, Y: r.Y}
	}
	win := c.view.Send(selWindow)
	if win == 0 {
		return loc
	}
	r := msgRectConv(win, selRectFromScreen, cgRect{X: loc.X, Y: loc.Y})
	return msgPointConv(c.view, selConvertFromView, cgPoint{X: r.X, Y: r.Y}, 0)
}

func (c *cocoaWindow) pointer(ev objc.ID, t uint64, at cgPoint) bool {
	flags := msgU(ev, selModifierFlags)
	e := Event{Kind: cocoaEventKind(t), X: at.X, Y: at.Y, Buttons: c.buttons, Mods: cocoaModifiers(flags),
		RawState: uint32(flags)}
	switch e.Kind {
	case EventPointerDown, EventPointerUp:
		number := int64(msgU(ev, selButtonNumber))
		e.Button, e.RawButton = cocoaButton(number), uint32(number)
		switch t {
		case cocoaLeftMouseDown, cocoaLeftMouseUp:
			e.Button = ButtonLeft
		case cocoaRightMouseDown, cocoaRightMouseUp:
			e.Button = ButtonRight
		}
		e.Clicks = int(int64(msgU(ev, selClickCount)))
		if e.Button != ButtonNone {
			if e.Kind == EventPointerDown {
				c.buttons |= 1 << e.Button
			} else {
				c.buttons &^= 1 << e.Button
			}
		}
	case EventPointerMove:
		if t == cocoaOtherMouseDragged {
			e.RawButton = uint32(msgU(ev, selButtonNumber))
		}
	case EventWheel:
		e.WheelX, e.WheelY, e.Precise = cocoaWheel(msgFloat(ev, selDeltaX), msgFloat(ev, selDeltaY))
	}
	return c.w.dispatch(e)
}

func (c *cocoaWindow) key(ev objc.ID, kind EventKind) bool {
	flags := msgU(ev, selModifierFlags)
	code := uint16(msgU(ev, selKeyCode))
	chars := cocoaGoString(ev.Send(selCharacters))
	first, _ := utf8.DecodeRuneInString(chars)
	return c.w.dispatch(Event{Kind: kind, Key: cocoaKey(code, first), Rune: cocoaKeyRune(chars, flags),
		Repeat: msgBool(ev, selIsARepeat), Mods: cocoaModifiers(flags), RawKey: uint32(code),
		RawState: uint32(flags)})
}

// keyEquivalent offers a key pressed with Command to the handler. AppKit asks
// every view of the key window before it asks the menus, so only the view
// with the focus answers.
func (c *cocoaWindow) keyEquivalent(ev objc.ID) bool {
	const want = InputKeyboard | InputKeyEquivalents
	flags := msgU(ev, selModifierFlags)
	if c.popup || c.input&want != want || c.topPopup() != nil || flags&cocoaFlagCommand == 0 ||
		msgU(ev, selType) != cocoaKeyDown || c.view.Send(selWindow).Send(selFirstResp) != c.view {
		return false
	}
	code := uint16(msgU(ev, selKeyCode))
	letter, size := utf8.DecodeRuneInString(cocoaGoString(ev.Send(selCharacters)))
	if size == 0 {
		letter = 0
	}
	return c.w.dispatch(Event{Kind: EventKeyEquivalent, Key: cocoaKey(code, letter), Rune: letter,
		Repeat: msgBool(ev, selIsARepeat), Mods: cocoaModifiers(flags), RawKey: uint32(code),
		RawState: uint32(flags)})
}

// Backend methods.

func (c *cocoaWindow) backingPixels() (int, int) {
	b := msgRect(c.view, selBounds)
	s := msgSizeConv(c.view, selSizeToBacking, cgSize{W: b.W, H: b.H})
	return max(1, int(math.Round(s.W))), max(1, int(math.Round(s.H)))
}

func (c *cocoaWindow) present(img *image.RGBA, r image.Rectangle) error {
	if c.dead {
		return ErrParentGone
	}
	defer cocoaPool()()
	bw, bh := c.backingPixels()
	if c.frameW != bw || c.frameH != bh {
		c.frame, c.frameW, c.frameH, c.frameOK = make([]byte, 4*bw*bh), bw, bh, false
	}
	partial := img.Rect.Dx() == bw && img.Rect.Dy() == bh && r != img.Rect && c.frameOK
	if partial {
		if r.Empty() {
			return nil
		}
		sub := img.SubImage(image.Rect(img.Rect.Min.X, r.Min.Y, img.Rect.Max.X, r.Max.Y)).(*image.RGBA)
		y0 := r.Min.Y - img.Rect.Min.Y
		if err := pixfmt.RGBX(c.frame[4*bw*y0:], sub, bw, r.Dy()); err != nil {
			return err
		}
	} else if err := pixfmt.RGBX(c.frame, img, bw, bh); err != nil {
		return err
	}
	c.frameOK = true
	data := cfDataCreate(0, &c.frame[0], len(c.frame)) // copies the pixels
	if data == 0 {
		return errors.New("native: CFDataCreate failed")
	}
	provider := cgProviderCreate(data)
	cfRelease(data)
	if provider == 0 {
		return errors.New("native: CGDataProviderCreateWithCFData failed")
	}
	im := cgImageCreateRaw(uintptr(bw), uintptr(bh), 8, 32, uintptr(4*bw), cocoaSRGB, cocoaBitmapInfo, provider, 0,
		false, 0)
	cgProviderRelease(provider)
	if im == 0 {
		return errors.New("native: CGImageCreate failed")
	}
	if c.image != 0 {
		cgImageRelease(c.image)
	}
	c.image = im
	c.view.Send(selSetNeedsDisplay, true)
	c.view.Send(selDisplayIfNeeded)
	return nil
}

func (c *cocoaWindow) resize(s Size) error {
	if c.dead {
		return ErrParentGone
	}
	defer cocoaPool()()
	w, h := float64(s.Width), float64(s.Height)
	c.width, c.height = s.Width, s.Height
	c.frameOK = false
	switch parent := c.view.Send(selSuperview); {
	case c.popup:
		f := msgRect(c.panel, selFrame)
		msgFrameDisp(c.panel, selSetFrameDisplay, cgRect{X: f.X, Y: f.Y + f.H - h, W: w, H: h}, true)
	case parent != 0:
		msgSetRect(c.view, selSetFrame, cocoaChildFrame(msgRect(parent, selBounds), msgBool(parent, selIsFlipped), w, h))
	default:
		msgSetSize(c.view, selSetFrameSize, cgSize{W: w, H: h})
	}
	c.view.Send(selSetNeedsDisplay, true)
	return nil
}

func (c *cocoaWindow) size() Size { return Size{c.width, c.height} }

func (c *cocoaWindow) backingScale() float64 {
	if c.dead {
		return 1
	}
	if c.view.Send(selWindow) == 0 {
		return 1
	}
	// Ask the view, as present and the cgo editors' backing size did, so
	// BackingSize is exactly the frame present shows unstretched.
	b := msgRect(c.view, selBounds)
	if b.W <= 0 {
		return 1
	}
	if f := msgSizeConv(c.view, selSizeToBacking, cgSize{W: b.W, H: b.H}).W / b.W; f > 0 {
		return f
	}
	return 1
}

func (c *cocoaWindow) pump(int) int { return 0 }

func (c *cocoaWindow) setInput(m InputMask) {
	c.input = m
	if !c.dead {
		defer cocoaPool()()
		c.updateTracking()
	}
}

func (c *cocoaWindow) updateTracking() {
	switch want := c.hover(); {
	case want && c.tracking == 0:
		c.tracking = msgInitTrack(cocoaAlloc(clsNSTrack), selInitTracking, cgRect{}, cocoaTrackingOptions, c.view, 0)
		if c.tracking != 0 {
			c.view.Send(selAddTracking, c.tracking)
		}
	case !want && c.tracking != 0:
		c.view.Send(selRemoveTracking, c.tracking)
		cocoaRelease(c.tracking)
		c.tracking = 0
	}
}

// capture: AppKit already sends the drags and the release to the view that
// received the press, so a capture is in effect while a button is held.
func (c *cocoaWindow) capture() bool   { return !c.dead && c.buttons != 0 }
func (c *cocoaWindow) releaseCapture() {}

func (c *cocoaWindow) focus() {
	if c.dead {
		return
	}
	defer cocoaPool()()
	if win := c.view.Send(selWindow); win != 0 {
		win.Send(selMakeFirstResp, c.view)
	}
}

// allocColor returns the color: Quartz presents 8-bit channels as given.
func (*cocoaWindow) allocColor(r, g, b uint8) (red, green, blue uint8) { return r, g, b }

func (c *cocoaWindow) modifiers() (Modifiers, uint32) {
	defer cocoaPool()()
	flags := msgU(objc.ID(clsNSEvent), selModifierFlags)
	return cocoaModifiers(flags), uint32(flags)
}

func cocoaCursor(c Cursor) objc.ID {
	sel := selArrowCursor
	switch c {
	case CursorHand:
		sel = selHandCursor
	case CursorIBeam:
		sel = selIBeamCursor
	case CursorResizeH:
		sel = selResizeLRCursor
	case CursorResizeV:
		sel = selResizeUDCursor
	case CursorCrosshair:
		sel = selCrosshairCursor
	}
	return cocoaClassSend(clsNSCursor, sel)
}

// setCursor sets the shape now and installs it as the view's cursor rect, so
// AppKit restores it whenever the pointer re-enters. CursorHidden uses
// +[NSCursor hide], which is application-wide until the shape changes.
func (c *cocoaWindow) setCursor(cur Cursor) {
	if c.dead {
		return
	}
	defer cocoaPool()()
	c.cursor = cur
	if hidden := cur == CursorHidden; hidden != c.hidden {
		c.hidden = hidden
		if hidden {
			cocoaClassSend(clsNSCursor, selHide)
		} else {
			cocoaClassSend(clsNSCursor, selUnhide)
		}
	}
	cocoaCursor(cur).Send(selSet)
	if win := c.view.Send(selWindow); win != 0 {
		win.Send(selInvalidateCursor, c.view)
	}
}

func (c *cocoaWindow) setClipboardText(text string) error {
	if c.dead {
		return ErrParentGone
	}
	if text == "" {
		return errors.New("native: clipboard text empty")
	}
	defer cocoaPool()()
	pb := cocoaClassSend(clsNSPasteboard, selGeneralPboard)
	pb.Send(selClearContents)
	if !msgBool(pb, selSetStringForType, cocoaString(text), cocoaPasteboardType) {
		return errors.New("native: pasteboard refused the text")
	}
	return nil
}

// requestClipboardText answers from the run loop, in the common modes so
// that it also arrives during menu tracking and modal sessions. Requests
// made before the answer coalesce into one event.
func (c *cocoaWindow) requestClipboardText() {
	if c.dead {
		c.w.dispatch(Event{Kind: EventClipboard})
		return
	}
	if c.pastePending {
		return
	}
	defer cocoaPool()()
	c.pastePending = true
	modes := cocoaClassSend(clsNSArray, selArrayWithObject, cocoaCommonModes)
	msgPerform(c.view, selPerformAfter, selClipboardRead, 0, 0, modes)
}

func (c *cocoaWindow) deliverClipboard() {
	c.pastePending = false
	pb := cocoaClassSend(clsNSPasteboard, selGeneralPboard)
	str := pb.Send(selStringForType, cocoaPasteboardType)
	c.w.dispatch(Event{Kind: EventClipboard, Text: cocoaGoString(str), Ok: str != 0})
}

func (c *cocoaWindow) openPopup(owner *Window, o PopupOptions) (*Window, error) {
	if c.dead {
		return nil, ErrParentGone
	}
	defer cocoaPool()()
	w, h := float64(o.Size.Width), float64(o.Size.Height)
	win := c.view.Send(selWindow)
	var anchor cgPoint
	if o.AtPointer {
		anchor = msgPoint(objc.ID(clsNSEvent), selMouseLocation)
	} else {
		if win == 0 {
			return nil, errors.New("native: popup owner is not in a window")
		}
		p := msgPointConv(c.view, selConvertToView, cgPoint{X: float64(o.At.X), Y: float64(o.At.Y)}, 0)
		r := msgRectConv(win, selRectToScreen, cgRect{X: p.X, Y: p.Y})
		anchor = cgPoint{X: r.X, Y: r.Y}
	}
	var screen objc.ID
	if win != 0 {
		screen = win.Send(selScreen)
	}
	if screen == 0 {
		screen = cocoaClassSend(clsNSScreen, selMainScreen)
	}
	var visible cgRect
	if screen != 0 {
		visible = msgRect(screen, selVisibleFrame)
	}
	frame := cocoaPopupFrame(anchor, w, h, visible)
	panel := msgInitPanel(cocoaAlloc(clsNSPanel), selInitPanel, frame, cocoaPanelStyle, cocoaBackingBuffered, false)
	if panel == 0 {
		return nil, errors.New("native: could not create the popup panel")
	}
	view := msgInitRect(cocoaAlloc(cocoaViewClass), selInitWithFrame, cgRect{W: w, H: h})
	if view == 0 {
		cocoaRelease(panel)
		return nil, errors.New("native: could not create the popup view")
	}
	panel.Send(selSetReleasedClose, false)
	panel.Send(selSetLevel, int64(cocoaPopUpMenuLevel))
	panel.Send(selSetHasShadow, true)
	if o.Title != "" {
		panel.Send(selSetTitle, cocoaString(o.Title))
	}
	pw := &Window{handler: o.Handler, owner: owner}
	p := &cocoaWindow{w: pw, view: view, panel: panel, popup: true, owner: c, width: o.Size.Width,
		height: o.Size.Height}
	pw.backend = p
	cocoaViews[view] = p
	p.updateTracking()
	panel.Send(selSetContentView, view)
	panel.Send(selOrderFront, objc.ID(0))
	p.scale = p.backingScale()
	c.popups = append(c.popups, pw)
	c.ensureMonitor()
	return pw, nil
}

// ensureMonitor installs a local event monitor while popups are open, so
// presses and keys anywhere in the application reach the top popup, like
// the pointer and keyboard grab of the X11 backend.
func (c *cocoaWindow) ensureMonitor() {
	if c.monitor != 0 {
		return
	}
	key := c.view
	blk := objc.NewBlock(func(_ objc.Block, ev objc.ID) objc.ID { return cocoaMonitor(key, ev) })
	mon := cocoaClassSend(clsNSEvent, selAddLocalMonitor, uint64(cocoaMonitorMask), objc.ID(blk))
	if mon == 0 {
		blk.Release()
		return
	}
	cocoaRetain(mon)
	c.monitor, c.monitorBlk = mon, blk
}

// flushMonitor removes the monitor once no popup is left, but not from
// inside the monitor's own handler.
func (c *cocoaWindow) flushMonitor() {
	if c.monitor == 0 || c.inMonitor > 0 || (len(c.popups) > 0 && !c.dead) {
		return
	}
	cocoaClassSend(clsNSEvent, selRemoveMonitor, c.monitor)
	cocoaRelease(c.monitor)
	c.monitorBlk.Release()
	c.monitor, c.monitorBlk = 0, 0
}

func cocoaMonitor(owner, ev objc.ID) (out objc.ID) {
	out = ev
	defer cocoaRecover()
	defer cocoaPool()()
	c := cocoaViews[owner]
	if c == nil || c.dead {
		return ev
	}
	p := c.topPopup()
	if p == nil {
		return ev
	}
	window := ev.Send(selWindow)
	if window == p.panel {
		return ev
	}
	t := msgU(ev, selType)
	kind := cocoaEventKind(t)
	if kind == EventNone {
		return ev
	}
	c.inMonitor++
	defer func() {
		c.inMonitor--
		c.flushMonitor()
	}()
	if kind == EventKeyDown || kind == EventKeyUp {
		if p.key(ev, kind) {
			return 0
		}
		c.passEvent = ev
		return ev
	}
	p.pointer(ev, t, p.pointFrom(ev, window))
	return 0
}

func (c *cocoaWindow) popupMenu(items []MenuItem, at image.Point) (int, error) {
	if c.dead {
		return -1, ErrParentGone
	}
	defer cocoaPool()()
	if c.view.Send(selWindow) == 0 {
		return -1, errors.New("native: menu owner is not in a window")
	}
	ids := cocoaMenuCommands(items, nil)
	next := 0
	menu := c.buildMenu(items, &next)
	view := c.view
	cocoaRetain(view)
	defer cocoaRelease(view)
	c.menuGen++
	gen := c.menuGen
	c.menu, c.choice = menu, -1
	// Runs a nested tracking loop; timers and handlers may close c.
	msgPopUpMenu(menu, selPopUpMenu, 0, cgPoint{X: float64(at.X), Y: float64(at.Y)}, view)
	if c.menu == menu {
		c.menu = 0
	}
	cocoaRelease(menu)
	if c.dead || c.choiceGen != gen || c.choice < 0 || c.choice >= len(ids) {
		return -1, nil
	}
	return ids[c.choice], nil
}

func (c *cocoaWindow) cancelMenu() {
	if c.menu != 0 && !c.dead {
		defer cocoaPool()()
		c.menu.Send(selCancelTracking)
	}
}

func (c *cocoaWindow) buildMenu(items []MenuItem, next *int) objc.ID {
	menu := cocoaAlloc(clsNSMenu).Send(selInitWithTitle, cocoaString(""))
	menu.Send(selSetAutoenables, false)
	for _, it := range items {
		if it.Separator {
			menu.Send(selAddItem, cocoaClassSend(clsNSMenuItem, selSeparatorItem))
			continue
		}
		action := selMenuSelect
		if len(it.Items) > 0 {
			action = 0
		}
		title, key := cocoaMenuLabel(it.Label)
		item := cocoaAlloc(clsNSMenuItem).Send(selInitMenuItem, cocoaString(title), action, cocoaString(key))
		if key != "" {
			item.Send(selSetKeyEquivMask, uint64(0))
		}
		if len(it.Items) > 0 {
			sub := c.buildMenu(it.Items, next)
			item.Send(selSetSubmenu, sub)
			cocoaRelease(sub)
		} else {
			item.Send(selSetTarget, c.view)
			item.Send(selSetTag, int64(*next))
			*next++
		}
		if it.Checked {
			item.Send(selSetState, int64(1))
		}
		item.Send(selSetEnabled, !it.Disabled)
		menu.Send(selAddItem, item)
		cocoaRelease(item)
	}
	return menu
}

func (c *cocoaWindow) alert(title, text string) error {
	defer cocoaPool()()
	a := cocoaAlloc(clsNSAlert).Send(selInit)
	if a == 0 {
		return errors.New("native: could not create NSAlert")
	}
	defer cocoaRelease(a)
	if title == "" {
		title, text = text, ""
	}
	a.Send(selSetAlertStyle, uint64(cocoaAlertInfo))
	a.Send(selSetMessageText, cocoaString(title))
	if text != "" {
		a.Send(selSetInfoText, cocoaString(text))
	}
	a.Send(selRunModal)
	return nil
}

func (c *cocoaWindow) openFile(d FileDialog) (string, bool, error) {
	defer cocoaPool()()
	panel := cocoaClassSend(clsNSOpenPanel, selOpenPanel)
	if panel == 0 {
		return "", false, errors.New("native: could not create NSOpenPanel")
	}
	panel.Send(selSetChooseFiles, true)
	panel.Send(selSetChooseDirs, false)
	panel.Send(selSetMultiple, false)
	if d.Title != "" {
		panel.Send(selSetTitle, cocoaString(d.Title))
		panel.Send(selSetMessage, cocoaString(d.Title))
	}
	// allowedFileTypes is deprecated since macOS 12 in favour of
	// allowedContentTypes (UTType), but it still works and takes plain
	// extensions, which is what FileFilter carries.
	if types := cocoaFileTypes(d.Filters); len(types) > 0 && msgBool(panel, selRespondsTo, selSetAllowedTypes) {
		objs := make([]objc.ID, len(types))
		for i, t := range types {
			objs[i] = cocoaString(t)
		}
		arr := cocoaClassSend(clsNSArray, selArrayWithObjects, &objs[0], uint64(len(objs)))
		panel.Send(selSetAllowedTypes, arr)
	}
	if d.Dir != "" {
		if url := cocoaClassSend(clsNSURL, selFileURLWithPath, cocoaString(d.Dir), true); url != 0 {
			panel.Send(selSetDirectoryURL, url)
		}
	}
	if int64(msgU(panel, selRunModal)) != cocoaModalOK {
		return "", false, nil
	}
	url := panel.Send(selURLs).Send(selFirstObject)
	if url == 0 {
		return "", false, nil
	}
	path := cocoaGoString(url.Send(selPath))
	return path, path != "", nil
}

// alive: the view must still have its superview. When the host destroys the
// parent, NSView's dealloc detaches its subviews, so this turns false; no
// EventDestroyed is sent on macOS.
func (c *cocoaWindow) alive() bool {
	if c.dead {
		return false
	}
	if c.popup {
		return true
	}
	defer cocoaPool()()
	return c.view.Send(selSuperview) != 0
}

func (c *cocoaWindow) native() uintptr { return uintptr(c.view) }

func (c *cocoaWindow) close() {
	if c.view == 0 {
		return
	}
	defer cocoaPool()()
	c.dead = true
	if c.popup {
		if o := c.owner; o != nil {
			for i, p := range o.popups {
				if p == c.w {
					o.popups = append(o.popups[:i], o.popups[i+1:]...)
					break
				}
			}
			o.flushMonitor()
		}
		c.panel.Send(selOrderOut, objc.ID(0))
		c.panel.Send(selSetContentView, objc.ID(0)) // detach before release
		c.releaseView()
		c.panel.Send(selClose)
		cocoaRelease(c.panel)
		c.panel = 0
		return
	}
	for _, p := range append([]*Window(nil), c.popups...) {
		p.Close()
	}
	if c.menu != 0 {
		c.menu.Send(selCancelTracking)
	}
	c.flushMonitor()
	cocoaClassSend(clsNSObject, selCancelPerform, c.view)
	if c.hidden {
		cocoaClassSend(clsNSCursor, selUnhide)
		c.hidden = false
	}
	c.releaseView()
}

func (c *cocoaWindow) releaseView() {
	view := c.view
	delete(cocoaViews, view)
	cocoaClassSend(clsNSNotificationCenter, selDefaultCenter).Send(selRemoveObserver, view)
	if c.tracking != 0 {
		view.Send(selRemoveTracking, c.tracking)
		cocoaRelease(c.tracking)
		c.tracking = 0
	}
	view.Send(selRemoveFromSuper)
	cocoaRelease(view)
	c.view = 0
	if c.image != 0 {
		cgImageRelease(c.image)
		c.image = 0
	}
	c.frame = nil
}
