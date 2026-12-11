// Package native embeds a pixel surface in the parent window a VST3 host
// passes to IPlugView::attached, without C code.
//
// A Window presents RGBA frames that the caller renders, delivers input as
// Events, and offers capture, cursors, the clipboard, popup surfaces and the
// platform's own menus and dialogs where they exist. X11 uses the X protocol
// directly, Windows uses user32 and gdi32, and macOS uses AppKit through the
// Objective-C runtime.
//
// Threading: create and use a Window only on the host UI thread, which is the
// thread that calls IPlugView. Event handlers and timers run on that thread
// too. Never touch a Window from another goroutine. On X11 the package serves
// copied text from a goroutine of its own, which touches no Window.
package native

import (
	"errors"
	"image"
	"image/color"
)

// Platform names the kind of parent handle. The values match the VST3
// platform type strings.
type Platform string

// Parent handle kinds.
const (
	HWND   Platform = "HWND"
	NSView Platform = "NSView"
	X11    Platform = "X11EmbedWindowID"
)

var (
	// ErrUnsupported reports a platform or feature this build cannot provide.
	ErrUnsupported = errors.New("native: unsupported")
	// ErrWrongThread reports a call from a thread that cannot own the window.
	ErrWrongThread = errors.New("native: not on the UI thread")
	// ErrParentGone reports a parent handle the host has already destroyed.
	ErrParentGone = errors.New("native: parent window is gone")
	// ErrClosed reports use of a closed window.
	ErrClosed = errors.New("native: window closed")
)

// Size is a width and height in host units: pixels on X11 and Windows,
// points on macOS.
type Size struct {
	Width, Height int32
}

// InputMask selects optional input. Buttons, drags, wheel, focus changes and
// exposure are always delivered.
type InputMask uint8

const (
	// InputHover delivers pointer motion without a pressed button, and
	// enter and leave events.
	InputHover InputMask = 1 << iota
	// InputKeyboard delivers keys and the focus changes that come with
	// keyboard focus.
	InputKeyboard
	// InputKeyEquivalents adds EventKeyEquivalent to InputKeyboard while the
	// window has the keyboard focus. It has no effect on X11 and Windows,
	// whose hosts have no menu that takes keys from a focused child.
	InputKeyEquivalents
)

// Handler receives events synchronously, while the window processes the
// native message. Return true when the event was consumed. A key that is not
// consumed goes on to the host: on X11 the window sends it to the host's
// window above it, as X propagates an unselected key, and its release and
// auto-repeats follow the press; on macOS it travels up the responder chain;
// on Windows it goes to DefWindowProc. The handler may call any Window
// method, including Close.
type Handler func(w *Window, e Event) bool

// Options configures a window.
type Options struct {
	Size    Size
	Title   string
	Input   InputMask
	Handler Handler
	// X11Passive creates a display-only X11 child. The child selects no
	// events, maps when the first frame is ready, and keeps its pixels in
	// the X server for repaint without Pump.
	X11Passive bool
}

// Cursor is a pointer shape.
type Cursor uint8

// Pointer shapes.
const (
	CursorArrow Cursor = iota
	CursorHand
	CursorIBeam
	CursorResizeH
	CursorResizeV
	CursorCrosshair
	CursorHidden
)

// MenuItem is one entry of a native popup menu.
type MenuItem struct {
	ID int
	// Label may mark a mnemonic with "&" as on Windows ("&Open"; "&&" is a
	// literal ampersand). macOS shows the letter as the item's key
	// equivalent, without modifiers.
	Label   string
	Checked bool
	// Radio shows a checked item with a bullet, as one choice among
	// several, on Windows. macOS shows a check mark either way.
	Radio     bool
	Disabled  bool
	Separator bool
	Items     []MenuItem // submenu entries
}

// PopupOptions places a popup surface. At is relative to the owner window's
// top-left corner unless AtPointer is set. The popup is clamped to the
// screen. While it is open it receives pointer and keyboard input, including
// presses outside its bounds, which have coordinates outside its size.
type PopupOptions struct {
	At        image.Point
	AtPointer bool
	Size      Size
	Title     string
	Handler   Handler
}

// FileFilter restricts a file dialog, for example {"Wave files", "*.wav"}.
type FileFilter struct {
	Name    string
	Pattern string
}

// FileDialog configures an open-file dialog.
type FileDialog struct {
	Title   string
	Dir     string
	Filters []FileFilter
}

// Window is a native child of a host-supplied parent.
type Window struct {
	backend backend
	handler Handler
	owner   *Window
	closed  bool
}

// backend is implemented once per platform.
type backend interface {
	present(img *image.RGBA, r image.Rectangle) error
	resize(Size) error
	size() Size
	backingScale() float64
	pump(limit int) int
	setInput(InputMask)
	capture() bool
	releaseCapture()
	focus()
	modifiers() (Modifiers, uint32)
	allocColor(r, g, b uint8) (red, green, blue uint8)
	setCursor(Cursor)
	setClipboardText(string) error
	requestClipboardText()
	openPopup(owner *Window, o PopupOptions) (*Window, error)
	popupMenu(items []MenuItem, at image.Point) (int, error)
	cancelMenu()
	alert(title, text string) error
	openFile(FileDialog) (string, bool, error)
	alive() bool
	native() uintptr
	close()
}

// Supports reports whether Open can handle platform in this build: X11 on
// Linux, HWND on Windows and NSView on macOS.
func Supports(platform Platform) bool { return platform != "" && platform == backendPlatform }

// Open creates a child of parent. It returns ErrUnsupported for a platform
// this build does not handle and ErrParentGone if parent no longer exists.
func Open(platform Platform, parent uintptr, o Options) (*Window, error) {
	if parent == 0 || o.Size.Width <= 0 || o.Size.Height <= 0 {
		return nil, errors.New("native: invalid parent or size")
	}
	w := &Window{handler: o.Handler}
	b, err := openBackend(w, platform, parent, o)
	if err != nil {
		return nil, err
	}
	w.backend = b
	return w, nil
}

// dispatch hands e to the handler. Backends call it for every event.
// It returns the handler's result, false when nothing handled e.
func (w *Window) dispatch(e Event) bool {
	if w.closed || w.handler == nil {
		return false
	}
	return w.handler(w, e)
}

// SetHandler replaces the event handler.
func (w *Window) SetHandler(h Handler) { w.handler = h }

// Present shows img, stretched with nearest-neighbor sampling to the
// window's backing size when the sizes differ. The window keeps the frame and
// repaints it on exposure.
func (w *Window) Present(img *image.RGBA) error {
	if w.closed {
		return ErrClosed
	}
	return w.backend.present(img, img.Bounds())
}

// PresentRect updates only r of a frame that has the window's backing size.
func (w *Window) PresentRect(img *image.RGBA, r image.Rectangle) error {
	if w.closed {
		return ErrClosed
	}
	return w.backend.present(img, r.Intersect(img.Bounds()))
}

// Resize changes the child's size in host units. A passive X11 child resizes
// when the next Present or PresentRect installs a frame at the new size.
func (w *Window) Resize(s Size) error {
	if w.closed {
		return ErrClosed
	}
	if s.Width <= 0 || s.Height <= 0 {
		return errors.New("native: invalid size")
	}
	return w.backend.resize(s)
}

// Size returns the child's size in host units, including a pending resize
// for a passive X11 child.
func (w *Window) Size() Size {
	if w.closed {
		return Size{}
	}
	return w.backend.size()
}

// BackingScale is the number of device pixels per host unit: the display's
// backing scale factor on macOS, 1 elsewhere. VST3 content scaling is
// separate and applies to the host units themselves.
func (w *Window) BackingScale() float64 {
	if w.closed {
		return 1
	}
	return w.backend.backingScale()
}

// BackingSize is Size in device pixels, the frame size Present shows without
// stretching.
func (w *Window) BackingSize() image.Point {
	s, scale := w.Size(), w.BackingScale()
	return image.Pt(int(float64(s.Width)*scale+0.5), int(float64(s.Height)*scale+0.5))
}

// Pump dispatches up to limit pending events and returns how many it handled.
// X11 queues events until Pump runs, so call it from a UI timer. Windows and
// macOS deliver events as they arrive, and Pump returns 0 there.
func (w *Window) Pump(limit int) int {
	if w.closed {
		return 0
	}
	return w.backend.pump(limit)
}

// SetInput selects optional input.
func (w *Window) SetInput(m InputMask) {
	if !w.closed {
		w.backend.setInput(m)
	}
}

// Capture routes all pointer events to the window until ReleaseCapture, and
// reports whether it succeeded. Call it from a PointerDown handler.
func (w *Window) Capture() bool { return !w.closed && w.backend.capture() }

// ReleaseCapture ends a capture.
func (w *Window) ReleaseCapture() {
	if !w.closed {
		w.backend.releaseCapture()
	}
}

// Focus asks for keyboard focus.
func (w *Window) Focus() {
	if !w.closed {
		w.backend.focus()
	}
}

// Modifiers returns the keyboard modifiers and pressed buttons now.
func (w *Window) Modifiers() Modifiers {
	if w.closed {
		return 0
	}
	m, _ := w.backend.modifiers()
	return m
}

// AllocColor returns the color the window shows for c, as Xlib editors that
// called XAllocColor saw it. On X11 it is the server's allocation in the
// window's colormap, which on visuals with fewer than 8 bits per channel can
// differ from the frame conversion's rounding; painting with the returned
// color presents the pixel XAllocColor gave. Elsewhere it returns c.
func (w *Window) AllocColor(c color.RGBA) color.RGBA {
	if w.closed {
		return c
	}
	c.R, c.G, c.B = w.backend.allocColor(c.R, c.G, c.B)
	return c
}

// RawModifiers returns the platform's own modifier state: the X11 state
// mask, the Windows MK_ flags or the AppKit modifier flags.
func (w *Window) RawModifiers() uint32 {
	if w.closed {
		return 0
	}
	_, raw := w.backend.modifiers()
	return raw
}

// SetCursor sets the pointer shape over the window.
func (w *Window) SetCursor(c Cursor) {
	if !w.closed {
		w.backend.setCursor(c)
	}
}

// SetClipboardText offers text on the system clipboard. On X11 a process-wide
// owner with its own connection serves the text, so it stays on the clipboard
// after the window closes, until another client copies.
func (w *Window) SetClipboardText(text string) error {
	if w.closed {
		return ErrClosed
	}
	return w.backend.setClipboardText(text)
}

// RequestClipboardText asks for the clipboard's text. It always arrives
// later as an EventClipboard, with Ok false when no text was available.
func (w *Window) RequestClipboardText() {
	if !w.closed {
		w.backend.requestClipboardText()
	}
}

// OpenPopup creates a top-level popup surface owned by w, for drawn menus
// and tooltips. Close it when done; closing w closes it too.
func (w *Window) OpenPopup(o PopupOptions) (*Window, error) {
	if w.closed {
		return nil, ErrClosed
	}
	if o.Size.Width <= 0 || o.Size.Height <= 0 {
		return nil, errors.New("native: invalid popup size")
	}
	return w.backend.openPopup(w, o)
}

// PopupMenu shows the platform's own menu at a point relative to the window
// and returns the chosen item's ID, or -1 when dismissed. It runs a nested
// event loop: timers keep firing and the window may be closed meanwhile.
// X11 has no native menus and returns ErrUnsupported.
func (w *Window) PopupMenu(items []MenuItem, at image.Point) (int, error) {
	if w.closed {
		return -1, ErrClosed
	}
	return w.backend.popupMenu(items, at)
}

// CancelMenu closes a PopupMenu this window has open, which then returns -1.
// It does nothing when no menu is open.
func (w *Window) CancelMenu() {
	if !w.closed {
		w.backend.cancelMenu()
	}
}

// Alert shows a modal information box with an OK button. X11 returns
// ErrUnsupported.
func (w *Window) Alert(title, text string) error {
	if w.closed {
		return ErrClosed
	}
	return w.backend.alert(title, text)
}

// OpenFile shows the platform's open-file dialog. X11 returns
// ErrUnsupported.
func (w *Window) OpenFile(d FileDialog) (path string, ok bool, err error) {
	if w.closed {
		return "", false, ErrClosed
	}
	return w.backend.openFile(d)
}

// Alive reports whether the native child still exists. A host may destroy
// the parent, and with it the child, without calling IPlugView::removed.
func (w *Window) Alive() bool { return !w.closed && w.backend.alive() }

// Native returns the platform handle: the X Window ID, the HWND or the
// NSView pointer.
func (w *Window) Native() uintptr {
	if w.closed {
		return 0
	}
	return w.backend.native()
}

// Close releases the window. It is safe to call repeatedly, from a handler,
// and after the host destroyed the parent.
func (w *Window) Close() {
	if w.closed {
		return
	}
	w.closed = true
	w.backend.close()
}
