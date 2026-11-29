package native

// X11 keysym handling in plain Go, used by the X11 backend and its tests.
// It implements the core protocol's keycode-to-keysym rules (X11 protocol,
// section 5), which is what XLookupString produces for ordinary layouts.

// X11 state mask bits.
const (
	xShiftMask   = 1 << 0
	xLockMask    = 1 << 1
	xControlMask = 1 << 2
	xMod1Mask    = 1 << 3
	xMod4Mask    = 1 << 6
	xButton1Mask = 1 << 8
)

const (
	keysymNoSymbol   = 0
	keysymNumLock    = 0xff7f
	keysymModeSwitch = 0xff7e
	keysymCapsLock   = 0xffe5
	keysymShiftLock  = 0xffe6
)

// x11Keymap holds the server's keyboard and modifier mappings.
type x11Keymap struct {
	minKeycode int
	perCode    int
	syms       []uint32
	// numLock and modeSwitch are the state bits of the modifiers holding
	// those keysyms; lockIsCaps tells Caps_Lock from Shift_Lock.
	numLock, modeSwitch uint16
	lockIsCaps          bool
	lockIsShift         bool
}

// setModifiers derives the modifier roles from the modifier mapping, given
// as eight rows of keycodes (Shift, Lock, Control, Mod1 to Mod5).
func (k *x11Keymap) setModifiers(rows *[8][]byte) {
	k.numLock, k.modeSwitch = 0, 0
	k.lockIsCaps, k.lockIsShift = false, false
	for mod, codes := range *rows {
		for _, code := range codes {
			if code == 0 {
				continue
			}
			for col := range k.perCode {
				sym := k.symbol(int(code), col)
				switch {
				case mod == 1 && sym == keysymCapsLock:
					k.lockIsCaps = true
				case mod == 1 && sym == keysymShiftLock:
					k.lockIsShift = true
				case mod >= 3 && sym == keysymNumLock:
					k.numLock = 1 << mod
				case mod >= 3 && sym == keysymModeSwitch:
					k.modeSwitch = 1 << mod
				}
			}
		}
	}
}

func (k *x11Keymap) symbol(code, col int) uint32 {
	i := (code-k.minKeycode)*k.perCode + col
	if code < k.minKeycode || col >= k.perCode || i < 0 || i >= len(k.syms) {
		return keysymNoSymbol
	}
	return k.syms[i]
}

// lookup returns the keysym for a key event's keycode and state.
func (k *x11Keymap) lookup(code int, state uint16) uint32 {
	col := 0
	if k.modeSwitch != 0 && state&k.modeSwitch != 0 && (k.symbol(code, 2) != 0 || k.symbol(code, 3) != 0) {
		col = 2
	}
	first, second := k.symbol(code, col), k.symbol(code, col+1)
	if second == keysymNoSymbol {
		lower, upper := convertCase(first)
		if lower != upper {
			first, second = lower, upper
		} else {
			second = first
		}
	}
	shift := state&xShiftMask != 0
	lock := state&xLockMask != 0
	switch {
	case k.numLock != 0 && state&k.numLock != 0 && isKeypad(second):
		if shift || (lock && k.lockIsShift) {
			return first
		}
		return second
	case !shift && !lock:
		return first
	case !shift && lock && k.lockIsCaps:
		_, upper := convertCase(first)
		return upper
	case shift && lock && k.lockIsCaps:
		_, upper := convertCase(second)
		return upper
	case shift || (lock && k.lockIsShift):
		return second
	}
	return first
}

func isKeypad(sym uint32) bool { return sym >= 0xff80 && sym <= 0xffbd }

// convertCase returns the lower and upper case of a Latin keysym.
func convertCase(sym uint32) (lower, upper uint32) {
	switch {
	case sym >= 'A' && sym <= 'Z':
		return sym + 32, sym
	case sym >= 'a' && sym <= 'z':
		return sym, sym - 32
	case sym >= 0xc0 && sym <= 0xde && sym != 0xd7:
		return sym + 32, sym
	case sym >= 0xe0 && sym <= 0xfe && sym != 0xf7:
		return sym, sym - 32
	case sym >= 0x01000000:
		r := rune(sym - 0x01000000)
		l, u := lowerRune(r), upperRune(r)
		return 0x01000000 + uint32(l), 0x01000000 + uint32(u)
	}
	return sym, sym
}

func lowerRune(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + 32
	}
	return r
}

func upperRune(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return r - 32
	}
	return r
}

// keysymRune returns the text a keysym produces, or 0.
func keysymRune(sym uint32) rune {
	switch {
	case sym >= 0x20 && sym <= 0x7e, sym >= 0xa0 && sym <= 0xff:
		return rune(sym)
	case sym >= 0x01000100 && sym <= 0x0110ffff:
		return rune(sym - 0x01000000)
	case sym >= 0xffb0 && sym <= 0xffb9:
		return rune('0' + sym - 0xffb0)
	}
	switch sym {
	case 0xffaa:
		return '*'
	case 0xffab:
		return '+'
	case 0xffac:
		return ','
	case 0xffad:
		return '-'
	case 0xffae:
		return '.'
	case 0xffaf:
		return '/'
	case 0xff80:
		return ' '
	case 0x20ac:
		return '€'
	}
	return 0
}

// keysymKey maps navigation and editing keysyms to a Key.
func keysymKey(sym uint32) Key {
	switch sym {
	case 0xff51, 0xff96:
		return KeyLeft
	case 0xff53, 0xff98:
		return KeyRight
	case 0xff52, 0xff97:
		return KeyUp
	case 0xff54, 0xff99:
		return KeyDown
	case 0xff50, 0xff95:
		return KeyHome
	case 0xff57, 0xff9c:
		return KeyEnd
	case 0xff55, 0xff9a:
		return KeyPageUp
	case 0xff56, 0xff9b:
		return KeyPageDown
	case 0xff09:
		return KeyTab
	case 0xfe20:
		return KeyBackTab
	case 0xff0d, 0xff8d:
		return KeyEnter
	case 0xff1b:
		return KeyEscape
	case 0xff08:
		return KeyBackspace
	case 0xffff, 0xff9f:
		return KeyDelete
	case 0xff63, 0xff9e:
		return KeyInsert
	case 0x20:
		return KeySpace
	}
	if sym >= 0xffbe && sym <= 0xffc9 {
		return KeyF1 + Key(sym-0xffbe)
	}
	return KeyNone
}

// x11Modifiers converts an X state mask.
func x11Modifiers(state uint16) Modifiers {
	var m Modifiers
	if state&xShiftMask != 0 {
		m |= ModShift
	}
	if state&xControlMask != 0 {
		m |= ModControl
	}
	if state&xMod1Mask != 0 {
		m |= ModAlt
	}
	if state&xMod4Mask != 0 {
		m |= ModMeta
	}
	if state&xLockMask != 0 {
		m |= ModCapsLock
	}
	return m
}

// x11Buttons converts the button bits of an X state mask.
func x11Buttons(state uint16) ButtonMask {
	var m ButtonMask
	for i, b := range []Button{ButtonLeft, ButtonMiddle, ButtonRight} {
		if state&(xButton1Mask<<i) != 0 {
			m |= 1 << b
		}
	}
	return m
}

// x11Button converts an X button number. Buttons 4 to 7 are the wheel.
func x11Button(button byte) Button {
	switch button {
	case 1:
		return ButtonLeft
	case 2:
		return ButtonMiddle
	case 3:
		return ButtonRight
	case 8:
		return ButtonX1
	case 9:
		return ButtonX2
	}
	return ButtonNone
}

// x11Wheel returns the notches for wheel buttons 4 to 7.
func x11Wheel(button byte) (dx, dy float64, ok bool) {
	switch button {
	case 4:
		return 0, 1, true
	case 5:
		return 0, -1, true
	case 6:
		return -1, 0, true
	case 7:
		return 1, 0, true
	}
	return 0, 0, false
}
