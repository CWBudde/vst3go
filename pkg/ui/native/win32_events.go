package native

// Win32 message translation in plain Go, used by the Windows backend and
// tested on every platform. Nothing here calls the system.

import (
	"image"
	"unicode/utf16"
)

// Window messages.
const (
	wmSize           = 0x0005
	wmSetFocus       = 0x0007
	wmKillFocus      = 0x0008
	wmPaint          = 0x000f
	wmEraseBkgnd     = 0x0014
	wmCancelMode     = 0x001f
	wmSetCursor      = 0x0020
	wmMouseActivate  = 0x0021
	wmNCDestroy      = 0x0082
	wmGetDlgCode     = 0x0087
	wmKeyDown        = 0x0100
	wmKeyUp          = 0x0101
	wmChar           = 0x0102
	wmSysKeyDown     = 0x0104
	wmSysKeyUp       = 0x0105
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonDown    = 0x0204
	wmRButtonUp      = 0x0205
	wmRButtonDblClk  = 0x0206
	wmMButtonDown    = 0x0207
	wmMButtonUp      = 0x0208
	wmMButtonDblClk  = 0x0209
	wmMouseWheel     = 0x020a
	wmXButtonDown    = 0x020b
	wmXButtonUp      = 0x020c
	wmXButtonDblClk  = 0x020d
	wmMouseHWheel    = 0x020e
	wmCaptureChanged = 0x0215
	wmMouseLeave     = 0x02a3
	wmPrintClient    = 0x0318
	wmApp            = 0x8000

	// wmClipboardRequest answers RequestClipboardText asynchronously.
	wmClipboardRequest = wmApp + 1
	// wmInitialExpose stands in for the first X11 Expose: a child asks for
	// its first frame although it stays hidden until it has one.
	wmInitialExpose = wmApp + 2
)

// MK_ flags in the wParam of mouse messages.
const (
	mkLButton  = 0x0001
	mkRButton  = 0x0002
	mkShift    = 0x0004
	mkControl  = 0x0008
	mkMButton  = 0x0010
	mkXButton1 = 0x0020
	mkXButton2 = 0x0040
	mkButtons  = mkLButton | mkRButton | mkMButton | mkXButton1 | mkXButton2
)

// Virtual keys.
const (
	vkLButton  = 0x01
	vkRButton  = 0x02
	vkMButton  = 0x04
	vkXButton1 = 0x05
	vkXButton2 = 0x06
	vkBack     = 0x08
	vkTab      = 0x09
	vkReturn   = 0x0d
	vkShift    = 0x10
	vkControl  = 0x11
	vkMenu     = 0x12
	vkCapital  = 0x14
	vkEscape   = 0x1b
	vkSpace    = 0x20
	vkPrior    = 0x21
	vkNext     = 0x22
	vkEnd      = 0x23
	vkHome     = 0x24
	vkLeft     = 0x25
	vkUp       = 0x26
	vkRight    = 0x27
	vkDown     = 0x28
	vkInsert   = 0x2d
	vkDelete   = 0x2e
	vkLWin     = 0x5b
	vkRWin     = 0x5c
	vkF1       = 0x70
	vkF12      = 0x7b
)

const (
	wheelDelta = 120
	htClient   = 1
	// DLGC_WANTALLKEYS keeps Tab, arrows and Enter away from the host's
	// dialog navigation.
	dlgcWantAllKeys = 0x0004
	maNoActivate    = 3
)

// win32KeyState reports GetKeyState for a virtual key: negative while the
// key is down, bit 0 set while it is toggled on.
type win32KeyState func(vk int) int16

// win32KeyModifiers reads the modifier state from GetKeyState.
func win32KeyModifiers(ks win32KeyState) Modifiers {
	var m Modifiers
	if ks(vkShift) < 0 {
		m |= ModShift
	}
	if ks(vkControl) < 0 {
		m |= ModControl
	}
	if ks(vkMenu) < 0 {
		m |= ModAlt
	}
	if ks(vkLWin) < 0 || ks(vkRWin) < 0 {
		m |= ModMeta
	}
	if ks(vkCapital)&1 != 0 {
		m |= ModCapsLock
	}
	return m
}

// win32MouseModifiers takes Shift and Control from the MK_ flags of a mouse
// message, which describe the moment of the event, and the modifiers the
// flags lack from GetKeyState.
func win32MouseModifiers(mk uint32, ks win32KeyState) Modifiers {
	m := win32KeyModifiers(ks) &^ (ModShift | ModControl)
	if mk&mkShift != 0 {
		m |= ModShift
	}
	if mk&mkControl != 0 {
		m |= ModControl
	}
	return m
}

// win32StateFlags builds the MK_ flags of the moment from GetKeyState.
func win32StateFlags(ks win32KeyState) uint32 {
	var mk uint32
	for _, p := range [...]struct {
		vk   int
		flag uint32
	}{
		{vkLButton, mkLButton}, {vkRButton, mkRButton}, {vkShift, mkShift}, {vkControl, mkControl},
		{vkMButton, mkMButton}, {vkXButton1, mkXButton1}, {vkXButton2, mkXButton2},
	} {
		if ks(p.vk) < 0 {
			mk |= p.flag
		}
	}
	return mk
}

// win32Buttons converts MK_ flags to held buttons.
func win32Buttons(mk uint32) ButtonMask {
	var m ButtonMask
	for _, p := range [...]struct {
		flag uint32
		b    Button
	}{
		{mkLButton, ButtonLeft}, {mkMButton, ButtonMiddle}, {mkRButton, ButtonRight},
		{mkXButton1, ButtonX1}, {mkXButton2, ButtonX2},
	} {
		if mk&p.flag != 0 {
			m |= 1 << p.b
		}
	}
	return m
}

// win32Point decodes GET_X_LPARAM and GET_Y_LPARAM: signed 16-bit client
// coordinates, negative left of or above the window while it has capture.
func win32Point(lp uintptr) (x, y int32) {
	return int32(int16(uint16(lp))), int32(int16(uint16(lp >> 16)))
}

// win32Pointer translates a mouse button or move message. Mods holds only
// Shift and Control; the backend adds the rest. RawButton is the message
// itself and RawState the MK_ flags.
func win32Pointer(msg uint32, wp, lp uintptr) (Event, bool) {
	mk := uint32(wp & 0xffff)
	x, y := win32Point(lp)
	e := Event{X: float64(x), Y: float64(y), Buttons: win32Buttons(mk), RawState: mk, RawButton: msg, Clicks: 1}
	if mk&mkShift != 0 {
		e.Mods |= ModShift
	}
	if mk&mkControl != 0 {
		e.Mods |= ModControl
	}
	switch msg {
	case wmMouseMove:
		e.Kind, e.Clicks, e.RawButton = EventPointerMove, 0, 0
		return e, true
	case wmLButtonDown, wmLButtonDblClk, wmLButtonUp:
		e.Button = ButtonLeft
	case wmRButtonDown, wmRButtonDblClk, wmRButtonUp:
		e.Button = ButtonRight
	case wmMButtonDown, wmMButtonDblClk, wmMButtonUp:
		e.Button = ButtonMiddle
	case wmXButtonDown, wmXButtonDblClk, wmXButtonUp:
		switch uint16(wp >> 16) {
		case 1:
			e.Button = ButtonX1
		case 2:
			e.Button = ButtonX2
		default:
			return Event{}, false
		}
	default:
		return Event{}, false
	}
	switch msg {
	case wmLButtonDown, wmRButtonDown, wmMButtonDown, wmXButtonDown:
		e.Kind = EventPointerDown
	case wmLButtonDblClk, wmRButtonDblClk, wmMButtonDblClk, wmXButtonDblClk:
		e.Kind, e.Clicks = EventPointerDown, 2
	default:
		e.Kind, e.Clicks = EventPointerUp, 0
	}
	return e, true
}

// win32Wheel converts the delta of WM_MOUSEWHEEL (positive away from the
// user) or WM_MOUSEHWHEEL (positive to the right) to notches.
func win32Wheel(msg uint32, wp uintptr) (dx, dy float64, precise bool) {
	delta := int16(uint16(wp >> 16))
	notches := float64(delta) / wheelDelta
	precise = delta%wheelDelta != 0
	if msg == wmMouseHWheel {
		return notches, 0, precise
	}
	return 0, notches, precise
}

// win32Key maps a virtual key. Windows has no back-tab key: Shift+Tab is
// KeyTab with ModShift.
func win32Key(vk uint32) Key {
	switch vk {
	case vkLeft:
		return KeyLeft
	case vkRight:
		return KeyRight
	case vkUp:
		return KeyUp
	case vkDown:
		return KeyDown
	case vkHome:
		return KeyHome
	case vkEnd:
		return KeyEnd
	case vkPrior:
		return KeyPageUp
	case vkNext:
		return KeyPageDown
	case vkTab:
		return KeyTab
	case vkReturn:
		return KeyEnter
	case vkEscape:
		return KeyEscape
	case vkBack:
		return KeyBackspace
	case vkDelete:
		return KeyDelete
	case vkInsert:
		return KeyInsert
	case vkSpace:
		return KeySpace
	}
	if vk >= vkF1 && vk <= vkF12 {
		return KeyF1 + Key(vk-vkF1)
	}
	return KeyNone
}

// win32KeyEvent translates WM_KEYDOWN, WM_SYSKEYDOWN, WM_KEYUP and
// WM_SYSKEYUP. The text a key produces arrives separately as WM_CHAR.
func win32KeyEvent(msg uint32, wp, lp uintptr, mods Modifiers) Event {
	e := Event{Kind: EventKeyDown, Key: win32Key(uint32(wp)), Mods: mods, RawKey: uint32(wp)}
	if msg == wmKeyUp || msg == wmSysKeyUp {
		e.Kind = EventKeyUp
	} else {
		e.Repeat = lp&(1<<30) != 0 // previous key state: already down
	}
	return e
}

// win32Chars combines the UTF-16 units of WM_CHAR into runes.
type win32Chars struct{ high uint16 }

// feed takes one unit and returns a complete rune. A high surrogate waits
// for its low half; an unpaired surrogate yields U+FFFD.
func (c *win32Chars) feed(u uint16) (rune, bool) {
	r := rune(u)
	switch {
	case utf16.IsSurrogate(r) && r < 0xdc00:
		pending := c.high != 0
		c.high = u
		if pending {
			return utf16.DecodeRune(0, 0), true // replacement for the lost high half
		}
		return 0, false
	case utf16.IsSurrogate(r):
		high := c.high
		c.high = 0
		return utf16.DecodeRune(rune(high), r), true
	}
	c.high = 0
	return r, true
}

// win32CharEvent turns WM_CHAR text into an event. Windows reports text
// apart from the key that produced it, so a character is its own
// EventKeyDown with Key KeyNone, Rune set and RawKey 0, after the key's
// EventKeyDown. Control characters (Enter, Tab, Backspace, Escape and
// Ctrl+letter) are dropped: their keys already arrived as Key values.
func win32CharEvent(r rune, lp uintptr, mods Modifiers) (Event, bool) {
	if r < 0x20 || r == 0x7f {
		return Event{}, false
	}
	return Event{Kind: EventKeyDown, Rune: r, Mods: mods, Repeat: lp&(1<<30) != 0}, true
}

// win32ClipboardText decodes CF_UNICODETEXT up to its terminator.
func win32ClipboardText(units []uint16) string {
	for i, u := range units {
		if u == 0 {
			units = units[:i]
			break
		}
	}
	return string(utf16.Decode(units))
}

// win32FilterString builds the lpstrFilter of OPENFILENAMEW:
// "Name\0Pattern\0...\0\0".
func win32FilterString(filters []FileFilter) []uint16 {
	if len(filters) == 0 {
		return nil
	}
	var out []uint16
	for _, f := range filters {
		out = append(out, utf16.Encode([]rune(f.Name))...)
		out = append(out, 0)
		out = append(out, utf16.Encode([]rune(f.Pattern))...)
		out = append(out, 0)
	}
	return append(out, 0)
}

// win32MenuCommands flattens menu items into command IDs 1 to n, in order, and
// returns the item ID of each command.
func win32MenuCommands(items []MenuItem) []int {
	ids := []int{0}
	var walk func([]MenuItem)
	walk = func(items []MenuItem) {
		for _, it := range items {
			switch {
			case it.Separator:
			case len(it.Items) > 0:
				walk(it.Items)
			default:
				ids = append(ids, it.ID)
			}
		}
	}
	walk(items)
	return ids
}

// bgraRect copies r of src, given in src's coordinates, into dst, a top-down
// BGRX frame of the same size as src.
func bgraRect(dst []byte, src *image.RGBA, r image.Rectangle) {
	width := src.Rect.Dx()
	r = r.Intersect(src.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		in := src.Pix[src.PixOffset(r.Min.X, y):]
		out := dst[4*(width*(y-src.Rect.Min.Y)+r.Min.X-src.Rect.Min.X):]
		for x := range r.Dx() {
			p, o := in[4*x:4*x+3], out[4*x:4*x+4]
			o[0], o[1], o[2], o[3] = p[2], p[1], p[0], 0
		}
	}
}
