package native

// AppKit event translation in plain Go, used by the Cocoa backend and
// testable on every platform.

import (
	"strings"
	"structs"
	"unicode/utf8"
)

// cgPoint, cgSize and cgRect mirror CGPoint, CGSize and CGRect on 64-bit
// Apple platforms, where CGFloat is double. cgRect is flattened to four
// doubles; that is ABI-identical to the nested {CGPoint, CGSize}: a
// homogeneous float aggregate of four doubles on arm64 (d0-d3), and a 32-byte
// aggregate passed and returned in memory on amd64.
type cgPoint struct {
	_    structs.HostLayout
	X, Y float64
}

type cgSize struct {
	_    structs.HostLayout
	W, H float64
}

type cgRect struct {
	_          structs.HostLayout
	X, Y, W, H float64
}

// NSEventModifierFlags bits.
const (
	cocoaFlagCapsLock = 1 << 16
	cocoaFlagShift    = 1 << 17
	cocoaFlagControl  = 1 << 18
	cocoaFlagOption   = 1 << 19
	cocoaFlagCommand  = 1 << 20
)

// NSEventType values.
const (
	cocoaLeftMouseDown     = 1
	cocoaLeftMouseUp       = 2
	cocoaRightMouseDown    = 3
	cocoaRightMouseUp      = 4
	cocoaMouseMoved        = 5
	cocoaLeftMouseDragged  = 6
	cocoaRightMouseDragged = 7
	cocoaMouseEntered      = 8
	cocoaMouseExited       = 9
	cocoaKeyDown           = 10
	cocoaKeyUp             = 11
	cocoaScrollWheel       = 22
	cocoaOtherMouseDown    = 25
	cocoaOtherMouseUp      = 26
	cocoaOtherMouseDragged = 27
)

// cocoaEventKind maps an NSEventType to the Event it produces.
func cocoaEventKind(t uint64) EventKind {
	switch t {
	case cocoaLeftMouseDown, cocoaRightMouseDown, cocoaOtherMouseDown:
		return EventPointerDown
	case cocoaLeftMouseUp, cocoaRightMouseUp, cocoaOtherMouseUp:
		return EventPointerUp
	case cocoaMouseMoved, cocoaLeftMouseDragged, cocoaRightMouseDragged, cocoaOtherMouseDragged:
		return EventPointerMove
	case cocoaMouseEntered:
		return EventPointerEnter
	case cocoaMouseExited:
		return EventPointerLeave
	case cocoaScrollWheel:
		return EventWheel
	case cocoaKeyDown:
		return EventKeyDown
	case cocoaKeyUp:
		return EventKeyUp
	}
	return EventNone
}

// cocoaModifiers converts NSEventModifierFlags.
func cocoaModifiers(flags uint64) Modifiers {
	var m Modifiers
	if flags&cocoaFlagShift != 0 {
		m |= ModShift
	}
	if flags&cocoaFlagControl != 0 {
		m |= ModControl
	}
	if flags&cocoaFlagOption != 0 {
		m |= ModAlt
	}
	if flags&cocoaFlagCommand != 0 {
		m |= ModMeta
	}
	if flags&cocoaFlagCapsLock != 0 {
		m |= ModCapsLock
	}
	return m
}

// cocoaButton converts -[NSEvent buttonNumber]: 0 left, 1 right, 2 middle,
// 3 and 4 the back and forward buttons.
func cocoaButton(number int64) Button {
	switch number {
	case 0:
		return ButtonLeft
	case 1:
		return ButtonRight
	case 2:
		return ButtonMiddle
	case 3:
		return ButtonX1
	case 4:
		return ButtonX2
	}
	return ButtonNone
}

// Virtual key codes from HIToolbox/Events.h (kVK_*). They name physical
// keys and do not depend on the layout.
var cocoaKeys = map[uint16]Key{
	0x7b: KeyLeft, 0x7c: KeyRight, 0x7d: KeyDown, 0x7e: KeyUp,
	0x73: KeyHome, 0x77: KeyEnd, 0x74: KeyPageUp, 0x79: KeyPageDown,
	0x30: KeyTab, 0x24: KeyEnter, 0x4c: KeyEnter, 0x35: KeyEscape,
	0x33: KeyBackspace, 0x75: KeyDelete, 0x72: KeyInsert, 0x31: KeySpace,
	0x7a: KeyF1, 0x78: KeyF2, 0x63: KeyF3, 0x76: KeyF4, 0x60: KeyF5, 0x61: KeyF6,
	0x62: KeyF7, 0x64: KeyF8, 0x65: KeyF9, 0x6d: KeyF10, 0x67: KeyF11, 0x6f: KeyF12,
}

// cocoaKey maps a key code to a Key. first is the first character of the
// event's characters: AppKit reports Shift+Tab as Tab with U+0019, which
// becomes KeyBackTab. kVK_Help (0x72) sits where PC keyboards have Insert.
func cocoaKey(code uint16, first rune) Key {
	k := cocoaKeys[code]
	if k == KeyTab && first == 0x19 {
		return KeyBackTab
	}
	return k
}

// cocoaKeyRune returns the printable character of a key event: the first
// rune of -[NSEvent characters]. Control characters and the private-use
// range AppKit uses for function keys (U+F700 to U+F8FF) give 0, and so do
// Control and Command chords, like X11 does for Control, so shortcuts do
// not insert text.
func cocoaKeyRune(chars string, flags uint64) rune {
	if flags&(cocoaFlagControl|cocoaFlagCommand) != 0 || chars == "" {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(chars)
	switch {
	case r == utf8.RuneError, r < 0x20, r == 0x7f, r >= 0xf700 && r <= 0xf8ff:
		return 0
	}
	return r
}

// cocoaPreciseScale converts trackpad pixel deltas to approximate wheel
// notches: a classic wheel notch scrolls about ten points in AppKit.
const cocoaPreciseScale = 0.1

// cocoaWheel converts -[NSEvent scrollingDeltaX/Y] to notches. AppKit's
// positive Y already means up, away from the user; its positive X means
// left, the opposite of Event.WheelX (positive right, as X11 buttons 7).
func cocoaWheel(dx, dy float64, precise bool) (wx, wy float64) {
	if precise {
		dx, dy = dx*cocoaPreciseScale, dy*cocoaPreciseScale
	}
	return -dx, dy
}

// cocoaChildFrame places a child of the given size at the parent's top-left
// corner, in the parent's coordinate system: the child_frame rule of the
// cgo editors.
func cocoaChildFrame(parent cgRect, flipped bool, w, h float64) cgRect {
	y := parent.Y + parent.H - h
	if flipped {
		y = parent.Y
	}
	return cgRect{X: parent.X, Y: y, W: w, H: h}
}

// cocoaPopupFrame returns the screen frame of a w × h popup whose top-left
// corner is at anchor, in AppKit screen coordinates (origin bottom-left, y
// up), clamped into the visible frame of the screen.
func cocoaPopupFrame(anchor cgPoint, w, h float64, visible cgRect) cgRect {
	x, top := anchor.X, anchor.Y
	if visible.W > 0 && visible.H > 0 {
		x = max(visible.X, min(x, visible.X+visible.W-w))
		top = min(visible.Y+visible.H, max(top, visible.Y+h))
	}
	return cgRect{X: x, Y: top - h, W: w, H: h}
}

// cocoaFileTypes turns filter patterns such as "*.wav;*.aif" into the file
// extensions NSOpenPanel accepts. A match-all pattern lifts the restriction
// and returns nil.
func cocoaFileTypes(filters []FileFilter) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range filters {
		for _, p := range strings.FieldsFunc(f.Pattern, func(r rune) bool {
			return r == ';' || r == ',' || r == ' '
		}) {
			ext := strings.TrimPrefix(strings.TrimPrefix(p, "*"), ".")
			if ext == "" || ext == "*" {
				return nil
			}
			if !seen[ext] {
				seen[ext] = true
				out = append(out, ext)
			}
		}
	}
	return out
}

// cocoaMenuCommands flattens menu items depth-first into the IDs the menu
// item tags index.
// cocoaMenuLabel turns a Windows-style label into an NSMenuItem title and
// key equivalent: the letter after the first single "&", lowercased, as
// the cgo editors did. "&&" is a literal ampersand.
func cocoaMenuLabel(label string) (title, key string) {
	var b strings.Builder
	for i := 0; i < len(label); i++ {
		if label[i] != '&' {
			b.WriteByte(label[i])
			continue
		}
		if i+1 < len(label) && label[i+1] == '&' {
			b.WriteByte('&')
			i++
			continue
		}
		if key == "" && i+1 < len(label) {
			r, _ := utf8.DecodeRuneInString(label[i+1:])
			key = strings.ToLower(string(r))
		}
	}
	return b.String(), key
}

func cocoaMenuCommands(items []MenuItem, out []int) []int {
	for _, it := range items {
		switch {
		case it.Separator:
		case len(it.Items) > 0:
			out = cocoaMenuCommands(it.Items, out)
		default:
			out = append(out, it.ID)
		}
	}
	return out
}
