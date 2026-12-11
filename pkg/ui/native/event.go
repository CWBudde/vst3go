package native

// EventKind classifies an Event.
type EventKind uint8

// Event kinds.
const (
	EventNone EventKind = iota
	// EventExpose means part of the window needs repainting. The window
	// repaints the last presented frame itself; handle it to render a fresh
	// one.
	EventExpose
	EventPointerDown
	EventPointerUp
	EventPointerMove
	EventPointerEnter
	EventPointerLeave
	EventWheel
	EventKeyDown
	EventKeyUp
	EventFocusIn
	// EventFocusOut means keyboard focus left, or the child was hidden.
	EventFocusOut
	// EventCaptureLost means another window took the pointer capture.
	EventCaptureLost
	// EventDestroyed means the child is gone, usually with the host's parent.
	// Close the Window to release the remaining resources.
	EventDestroyed
	// EventClipboard answers RequestClipboardText.
	EventClipboard
	// EventBackingChanged means the backing scale changed, for example when
	// the window moved to another display.
	EventBackingChanged
	// EventKeyEquivalent is a key pressed with Command on macOS, before the
	// menus of the host see it. Rune is the letter in the user's keyboard
	// layout, or 0 for keys without one. Return false to leave the key to
	// the host. See InputKeyEquivalents.
	EventKeyEquivalent
)

// Button identifies a pointer button.
type Button uint8

// Pointer buttons.
const (
	ButtonNone Button = iota
	ButtonLeft
	ButtonMiddle
	ButtonRight
	ButtonX1
	ButtonX2
)

// ButtonMask has a bit per held button, 1<<ButtonLeft and so on.
type ButtonMask uint8

// Has reports whether b is held.
func (m ButtonMask) Has(b Button) bool { return b != ButtonNone && m&(1<<b) != 0 }

// Modifiers is the keyboard modifier state.
type Modifiers uint8

// Modifier keys.
const (
	ModShift Modifiers = 1 << iota
	ModControl
	ModAlt
	// ModMeta is Command on macOS, the Windows key elsewhere.
	ModMeta
	ModCapsLock
)

// Key is a layout-independent key for navigation and editing. Printable keys
// arrive as KeyNone with Rune set.
type Key uint8

// Keys without a printable rune.
const (
	KeyNone Key = iota
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyTab
	// KeyBackTab is Shift+Tab where the platform reports it as its own key.
	KeyBackTab
	KeyEnter
	KeyEscape
	KeyBackspace
	KeyDelete
	KeyInsert
	KeySpace
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// Event is one input or window notification. Coordinates are in host units
// relative to the window's top-left corner.
type Event struct {
	Kind EventKind
	X, Y float64

	// Button is the button pressed or released; Buttons the ones held.
	Button  Button
	Buttons ButtonMask
	Mods    Modifiers
	// Clicks counts rapid presses: 2 for a double click, where reported.
	Clicks int

	// WheelX and WheelY are in notches; positive Y scrolls up, away from
	// the user. Precise marks fractional trackpad deltas.
	WheelX, WheelY float64
	Precise        bool

	Key    Key
	Rune   rune
	Repeat bool

	// RawButton is the platform's button number: X11 buttons 1 to 7, with 4
	// to 7 for the wheel.
	RawButton uint32
	// RawKey is the X keysym, the Windows virtual key or the macOS key code.
	RawKey uint32
	// RawState is the X state mask, the Windows MK_ flags or the AppKit
	// modifier flags at the time of the event.
	RawState uint32

	// Text and Ok carry an EventClipboard result.
	Text string
	Ok   bool

	x11Keycode uint32
}

// X11Keycode returns the hardware keycode for X11 key events. It returns
// zero for other events and platforms.
func (e Event) X11Keycode() uint32 { return e.x11Keycode }
