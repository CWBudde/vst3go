package native

import "testing"

// usKeymap is a two-group US-like mapping: keycode 38 'a', 23 Tab,
// 87 KP_End/KP_1, 66 Caps_Lock, 77 Num_Lock, 92 Mode_switch, 24 'q' with a
// second group 'ä'.
func usKeymap(lockIsCaps bool) *x11Keymap {
	k := &x11Keymap{minKeycode: 8, perCode: 4}
	k.syms = make([]uint32, (120-8)*4)
	set := func(code int, syms ...uint32) {
		copy(k.syms[(code-8)*4:], syms)
	}
	set(38, 'a', 'A')
	set(10, '1', '!')
	set(23, 0xff09, 0xfe20)
	set(87, 0xff9c, 0xffb1)
	set(66, keysymCapsLock)
	set(77, keysymNumLock)
	set(92, keysymModeSwitch)
	set(24, 'q', 'Q', 0xe4, 0xc4)
	set(30, 'u') // single lowercase keysym
	if !lockIsCaps {
		set(66, keysymShiftLock)
	}
	k.setModifiers(&[8][]byte{{50}, {66}, {37}, {64}, {77}, {92}, {133}, {}})
	return k
}

func TestKeysymLookup(t *testing.T) {
	k := usKeymap(true)
	const numLock = 1 << 4 // Mod2
	const mode = 1 << 5    // Mod3
	cases := []struct {
		code  int
		state uint16
		want  uint32
	}{
		{38, 0, 'a'},
		{38, xShiftMask, 'A'},
		{38, xLockMask, 'A'},
		{38, xShiftMask | xLockMask, 'A'},
		{10, xLockMask, '1'},
		{10, xShiftMask, '!'},
		{23, 0, 0xff09},
		{23, xShiftMask, 0xfe20},
		{87, 0, 0xff9c},
		{87, numLock, 0xffb1},
		{87, numLock | xShiftMask, 0xff9c},
		{24, mode, 0xe4},
		{24, mode | xShiftMask, 0xc4},
		{30, 0, 'u'},
		{30, xShiftMask, 'U'},
	}
	for _, c := range cases {
		if got := k.lookup(c.code, c.state); got != c.want {
			t.Errorf("lookup(%d, %#x) = %#x, want %#x", c.code, c.state, got, c.want)
		}
	}
	shiftLock := usKeymap(false)
	if got := shiftLock.lookup(10, xLockMask); got != '!' {
		t.Errorf("Shift_Lock 1 = %#x, want '!'", got)
	}
}

func TestKeysymTranslation(t *testing.T) {
	if keysymKey(0xfe20) != KeyBackTab || keysymKey(0xff51) != KeyLeft || keysymKey(0xffc9) != KeyF12 {
		t.Fatal("navigation keysyms")
	}
	if keysymRune('a') != 'a' || keysymRune(0xe4) != 'ä' || keysymRune(0xffb5) != '5' || keysymRune(0x010020ac) != '€' {
		t.Fatal("keysym runes")
	}
	if keysymRune(0xff51) != 0 {
		t.Fatal("Left has no text")
	}
	if m := x11Modifiers(xShiftMask | xControlMask | xMod1Mask); m != ModShift|ModControl|ModAlt {
		t.Fatalf("modifiers %v", m)
	}
	if b := x11Buttons(xButton1Mask | xButton1Mask<<2); !b.Has(ButtonLeft) || !b.Has(ButtonRight) || b.Has(ButtonMiddle) {
		t.Fatalf("buttons %v", b)
	}
	if _, dy, ok := x11Wheel(5); !ok || dy != -1 {
		t.Fatal("wheel down")
	}
}
