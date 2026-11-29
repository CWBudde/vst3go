package native

import (
	"image"
	"reflect"
	"testing"
	"unicode/utf16"
)

func makeLParam(x, y int16) uintptr { return uintptr(uint16(x)) | uintptr(uint16(y))<<16 }

func fakeKeys(down ...int) win32KeyState {
	return func(vk int) int16 {
		for _, d := range down {
			if d == vk {
				return -128
			}
			if d == -vk { // toggled, not held
				return 1
			}
		}
		return 0
	}
}

func TestWin32Point(t *testing.T) {
	for _, c := range []struct{ x, y int16 }{{0, 0}, {121, 138}, {-5, -300}, {32767, -32768}} {
		x, y := win32Point(makeLParam(c.x, c.y))
		if x != int32(c.x) || y != int32(c.y) {
			t.Fatalf("point %v = %d, %d", c, x, y)
		}
	}
	// High bits of a 64-bit lParam are ignored.
	if x, y := win32Point(uintptr(0xdead)<<32 | makeLParam(-1, 2)); x != -1 || y != 2 {
		t.Fatalf("64-bit lParam = %d, %d", x, y)
	}
}

func TestWin32Pointer(t *testing.T) {
	cases := []struct {
		msg    uint32
		wp     uintptr
		kind   EventKind
		button Button
		clicks int
		held   ButtonMask
		mods   Modifiers
	}{
		{wmLButtonDown, mkLButton | mkControl, EventPointerDown, ButtonLeft, 1, 1 << ButtonLeft, ModControl},
		{wmLButtonDblClk, mkLButton, EventPointerDown, ButtonLeft, 2, 1 << ButtonLeft, 0},
		{wmLButtonUp, mkShift, EventPointerUp, ButtonLeft, 0, 0, ModShift},
		{wmRButtonDown, mkRButton, EventPointerDown, ButtonRight, 1, 1 << ButtonRight, 0},
		{wmMButtonUp, mkLButton, EventPointerUp, ButtonMiddle, 0, 1 << ButtonLeft, 0},
		{wmXButtonDown, 1<<16 | mkXButton1, EventPointerDown, ButtonX1, 1, 1 << ButtonX1, 0},
		{wmXButtonDblClk, 2<<16 | mkXButton2, EventPointerDown, ButtonX2, 2, 1 << ButtonX2, 0},
		{wmMouseMove, mkLButton | mkRButton, EventPointerMove, ButtonNone, 0, 1<<ButtonLeft | 1<<ButtonRight, 0},
	}
	for _, c := range cases {
		e, ok := win32Pointer(c.msg, c.wp, makeLParam(-3, 40))
		if !ok || e.Kind != c.kind || e.Button != c.button || e.Clicks != c.clicks || e.Buttons != c.held ||
			e.Mods != c.mods || e.X != -3 || e.Y != 40 || e.RawState != uint32(c.wp&0xffff) {
			t.Fatalf("msg %#x wp %#x: %+v, %v", c.msg, c.wp, e, ok)
		}
	}
	if _, ok := win32Pointer(wmXButtonDown, 3<<16, 0); ok {
		t.Fatal("unknown X button accepted")
	}
	if _, ok := win32Pointer(wmKeyDown, 0, 0); ok {
		t.Fatal("key message accepted as pointer")
	}
}

func TestWin32Wheel(t *testing.T) {
	cases := []struct {
		msg     uint32
		delta   int16
		dx, dy  float64
		precise bool
	}{
		{wmMouseWheel, 120, 0, 1, false},
		{wmMouseWheel, -240, 0, -2, false},
		{wmMouseWheel, 30, 0, .25, true},
		{wmMouseHWheel, 120, 1, 0, false},
		{wmMouseHWheel, -60, -.5, 0, true},
	}
	for _, c := range cases {
		wp := uintptr(uint16(c.delta))<<16 | mkShift
		dx, dy, precise := win32Wheel(c.msg, wp)
		if dx != c.dx || dy != c.dy || precise != c.precise {
			t.Fatalf("%+v: %v %v %v", c, dx, dy, precise)
		}
	}
}

func TestWin32Modifiers(t *testing.T) {
	if m := win32KeyModifiers(fakeKeys(vkShift, vkMenu, vkRWin, -vkCapital)); m != ModShift|ModAlt|ModMeta|ModCapsLock {
		t.Fatalf("key modifiers = %b", m)
	}
	// Mouse messages take Shift and Control from MK_ flags, not the key state.
	if m := win32MouseModifiers(mkControl, fakeKeys(vkShift, vkMenu)); m != ModControl|ModAlt {
		t.Fatalf("mouse modifiers = %b", m)
	}
	if mk := win32StateFlags(fakeKeys(vkLButton, vkControl, vkXButton2)); mk != mkLButton|mkControl|mkXButton2 {
		t.Fatalf("state flags = %#x", mk)
	}
	if b := win32Buttons(mkMButton | mkXButton1); b != 1<<ButtonMiddle|1<<ButtonX1 {
		t.Fatalf("buttons = %b", b)
	}
}

func TestWin32Keys(t *testing.T) {
	for vk, k := range map[uint32]Key{
		vkLeft: KeyLeft, vkRight: KeyRight, vkUp: KeyUp, vkDown: KeyDown, vkHome: KeyHome, vkEnd: KeyEnd,
		vkPrior: KeyPageUp, vkNext: KeyPageDown, vkTab: KeyTab, vkReturn: KeyEnter, vkEscape: KeyEscape,
		vkBack: KeyBackspace, vkDelete: KeyDelete, vkInsert: KeyInsert, vkSpace: KeySpace, vkF1: KeyF1,
		vkF1 + 4: KeyF5, vkF12: KeyF12, 'A': KeyNone, vkF12 + 1: KeyNone,
	} {
		if got := win32Key(vk); got != k {
			t.Fatalf("vk %#x = %v, want %v", vk, got, k)
		}
	}
	e := win32KeyEvent(wmKeyDown, vkTab, 1<<30|1, ModShift)
	if e.Kind != EventKeyDown || e.Key != KeyTab || e.Mods != ModShift || !e.Repeat || e.RawKey != vkTab || e.Rune != 0 {
		t.Fatalf("shift-tab = %+v", e)
	}
	if e := win32KeyEvent(wmSysKeyUp, vkF1+3, 3<<30, ModAlt); e.Kind != EventKeyUp || e.Key != KeyF4 || e.Repeat {
		t.Fatalf("alt-f4 up = %+v", e)
	}
}

func TestWin32Chars(t *testing.T) {
	var c win32Chars
	var got []rune
	units := utf16.Encode([]rune("aÄ€😀"))
	for _, u := range units {
		if r, ok := c.feed(u); ok {
			got = append(got, r)
		}
	}
	if string(got) != "aÄ€😀" {
		t.Fatalf("decoded %q", string(got))
	}
	// A lone low surrogate and a high surrogate followed by another high.
	hi, lo := utf16.EncodeRune('😀')
	if r, ok := c.feed(uint16(lo)); !ok || r != '�' {
		t.Fatalf("lone low = %q %v", r, ok)
	}
	c.feed(uint16(hi))
	if r, ok := c.feed(uint16(hi)); !ok || r != '�' {
		t.Fatalf("double high = %q %v", r, ok)
	}
	if r, ok := c.feed(uint16(lo)); !ok || r != '😀' {
		t.Fatalf("pair after replacement = %q %v", r, ok)
	}

	if e, ok := win32CharEvent('x', 0, ModShift); !ok || e.Kind != EventKeyDown || e.Key != KeyNone || e.Rune != 'x' ||
		e.RawKey != 0 || e.Mods != ModShift {
		t.Fatalf("char event = %+v %v", e, ok)
	}
	for _, r := range []rune{'\r', '\t', '\b', 0x1b, 0x01, 0x7f} {
		if _, ok := win32CharEvent(r, 0, 0); ok {
			t.Fatalf("control char %#x delivered", r)
		}
	}
}

func TestWin32Helpers(t *testing.T) {
	if s := win32ClipboardText(append(utf16.Encode([]rune("Gain 3 dB ÄÖ")), 0, 'x')); s != "Gain 3 dB ÄÖ" {
		t.Fatalf("clipboard text %q", s)
	}
	f := win32FilterString([]FileFilter{{"Wave", "*.wav"}, {"All", "*.*"}})
	want := utf16.Encode([]rune("Wave\x00*.wav\x00All\x00*.*\x00\x00"))
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("filter %v", f)
	}
	if win32FilterString(nil) != nil {
		t.Fatal("empty filter not nil")
	}
	ids := win32MenuCommands([]MenuItem{
		{ID: 7, Label: "a"}, {Separator: true},
		{Label: "sub", Items: []MenuItem{{ID: 9, Label: "b"}, {ID: 3, Label: "c"}}},
		{ID: 11, Label: "d", Disabled: true},
	})
	if !reflect.DeepEqual(ids, []int{0, 7, 9, 3, 11}) {
		t.Fatalf("menu commands %v", ids)
	}
}

func TestBGRARect(t *testing.T) {
	src := image.NewRGBA(image.Rect(10, 20, 14, 23))
	for i := range src.Pix {
		src.Pix[i] = byte(i)
	}
	dst := make([]byte, 4*4*3)
	bgraRect(dst, src, image.Rect(11, 21, 13, 23))
	for y := range 3 {
		for x := range 4 {
			o := dst[4*(4*y+x):]
			inside := x >= 1 && x < 3 && y >= 1
			if !inside {
				if o[0]|o[1]|o[2]|o[3] != 0 {
					t.Fatalf("outside %d,%d written", x, y)
				}
				continue
			}
			p := src.Pix[src.PixOffset(10+x, 20+y):]
			if o[0] != p[2] || o[1] != p[1] || o[2] != p[0] || o[3] != 0 {
				t.Fatalf("pixel %d,%d = %v, src %v", x, y, o[:4], p[:4])
			}
		}
	}
}
