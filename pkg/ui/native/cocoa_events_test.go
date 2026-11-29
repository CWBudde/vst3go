package native

import (
	"slices"
	"testing"
)

func TestCocoaModifiers(t *testing.T) {
	cases := []struct {
		flags uint64
		want  Modifiers
	}{
		{0, 0},
		{cocoaFlagShift, ModShift},
		{cocoaFlagControl | cocoaFlagOption, ModControl | ModAlt},
		{cocoaFlagCommand | cocoaFlagCapsLock, ModMeta | ModCapsLock},
		{0xffff, 0}, // device-dependent bits only
		{cocoaFlagShift | cocoaFlagControl | cocoaFlagOption | cocoaFlagCommand | cocoaFlagCapsLock | 0x100,
			ModShift | ModControl | ModAlt | ModMeta | ModCapsLock},
	}
	for _, c := range cases {
		if got := cocoaModifiers(c.flags); got != c.want {
			t.Errorf("cocoaModifiers(%#x) = %v, want %v", c.flags, got, c.want)
		}
	}
}

func TestCocoaButton(t *testing.T) {
	want := []Button{ButtonLeft, ButtonRight, ButtonMiddle, ButtonX1, ButtonX2, ButtonNone}
	for n, b := range want {
		if got := cocoaButton(int64(n)); got != b {
			t.Errorf("cocoaButton(%d) = %v, want %v", n, got, b)
		}
	}
	if cocoaButton(-1) != ButtonNone {
		t.Error("negative button number")
	}
}

func TestCocoaEventKind(t *testing.T) {
	cases := map[uint64]EventKind{
		cocoaLeftMouseDown: EventPointerDown, cocoaRightMouseDown: EventPointerDown, cocoaOtherMouseDown: EventPointerDown,
		cocoaLeftMouseUp: EventPointerUp, cocoaRightMouseUp: EventPointerUp, cocoaOtherMouseUp: EventPointerUp,
		cocoaMouseMoved: EventPointerMove, cocoaLeftMouseDragged: EventPointerMove,
		cocoaRightMouseDragged: EventPointerMove, cocoaOtherMouseDragged: EventPointerMove,
		cocoaMouseEntered: EventPointerEnter, cocoaMouseExited: EventPointerLeave, cocoaScrollWheel: EventWheel,
		cocoaKeyDown: EventKeyDown, cocoaKeyUp: EventKeyUp, 12: EventNone, 0: EventNone,
	}
	for typ, want := range cases {
		if got := cocoaEventKind(typ); got != want {
			t.Errorf("cocoaEventKind(%d) = %v, want %v", typ, got, want)
		}
	}
}

func TestCocoaKey(t *testing.T) {
	cases := []struct {
		code  uint16
		first rune
		want  Key
	}{
		{0x7b, 0xf702, KeyLeft}, {0x7c, 0xf703, KeyRight}, {0x7d, 0, KeyDown}, {0x7e, 0, KeyUp},
		{0x73, 0, KeyHome}, {0x77, 0, KeyEnd}, {0x74, 0, KeyPageUp}, {0x79, 0, KeyPageDown},
		{0x30, '\t', KeyTab}, {0x30, 0x19, KeyBackTab}, {0x24, '\r', KeyEnter}, {0x4c, 3, KeyEnter},
		{0x35, 0x1b, KeyEscape}, {0x33, 0x7f, KeyBackspace}, {0x75, 0xf728, KeyDelete},
		{0x72, 0, KeyInsert}, {0x31, ' ', KeySpace},
		{0x7a, 0, KeyF1}, {0x78, 0, KeyF2}, {0x63, 0, KeyF3}, {0x76, 0, KeyF4}, {0x60, 0, KeyF5},
		{0x61, 0, KeyF6}, {0x62, 0, KeyF7}, {0x64, 0, KeyF8}, {0x65, 0, KeyF9}, {0x6d, 0, KeyF10},
		{0x67, 0, KeyF11}, {0x6f, 0, KeyF12},
		{0x00, 'a', KeyNone}, {0x12, '1', KeyNone},
	}
	for _, c := range cases {
		if got := cocoaKey(c.code, c.first); got != c.want {
			t.Errorf("cocoaKey(%#x, %U) = %v, want %v", c.code, c.first, got, c.want)
		}
	}
}

func TestCocoaKeyRune(t *testing.T) {
	cases := []struct {
		chars string
		flags uint64
		want  rune
	}{
		{"a", 0, 'a'}, {"A", cocoaFlagShift, 'A'}, {"ä", cocoaFlagOption, 'ä'}, {" ", 0, ' '},
		{"€x", 0, '€'}, {"", 0, 0}, {"\r", 0, 0}, {"\t", 0, 0}, {"\x7f", 0, 0}, {"\x1b", 0, 0},
		{"", 0, 0}, {"", 0, 0}, {"", 0, 0}, {"豈", 0, '豈'},
		{"c", cocoaFlagCommand, 0}, {"\x03", cocoaFlagControl, 0}, {"\xff", 0, 0},
	}
	for _, c := range cases {
		if got := cocoaKeyRune(c.chars, c.flags); got != c.want {
			t.Errorf("cocoaKeyRune(%q, %#x) = %U, want %U", c.chars, c.flags, got, c.want)
		}
	}
}

func TestCocoaWheel(t *testing.T) {
	if x, y, p := cocoaWheel(0, 1); x != 0 || y != 1 || p {
		t.Errorf("line up: %v %v %v", x, y, p)
	}
	if x, y, p := cocoaWheel(2, -3); x != -2 || y != -3 || p {
		t.Errorf("left/down: %v %v %v", x, y, p)
	}
	if x, y, p := cocoaWheel(-1, 0.25); x != 1 || y != 0.25 || !p {
		t.Errorf("fractional: %v %v %v", x, y, p)
	}
}

func TestCocoaChildFrame(t *testing.T) {
	parent := cgRect{X: 0, Y: 0, W: 400, H: 300}
	if got := cocoaChildFrame(parent, false, 200, 100); got != (cgRect{X: 0, Y: 200, W: 200, H: 100}) {
		t.Errorf("unflipped: %+v", got)
	}
	if got := cocoaChildFrame(parent, true, 200, 100); got != (cgRect{X: 0, Y: 0, W: 200, H: 100}) {
		t.Errorf("flipped: %+v", got)
	}
	shifted := cgRect{X: 10, Y: 20, W: 400, H: 300}
	if got := cocoaChildFrame(shifted, false, 200, 100); got != (cgRect{X: 10, Y: 220, W: 200, H: 100}) {
		t.Errorf("unflipped with origin: %+v", got)
	}
	if got := cocoaChildFrame(shifted, true, 200, 100); got != (cgRect{X: 10, Y: 20, W: 200, H: 100}) {
		t.Errorf("flipped with origin: %+v", got)
	}
	// The editor-cocoa-host harness: a 242×128 child in a 282×168 content view.
	if got := cocoaChildFrame(cgRect{W: 282, H: 168}, false, 242, 128); got != (cgRect{X: 0, Y: 40, W: 242, H: 128}) {
		t.Errorf("harness frame: %+v", got)
	}
}

func TestCocoaPopupFrame(t *testing.T) {
	screen := cgRect{X: 0, Y: 25, W: 1000, H: 700} // menu bar and dock removed
	if got := cocoaPopupFrame(cgPoint{X: 100, Y: 500}, 50, 40, screen); got != (cgRect{X: 100, Y: 460, W: 50, H: 40}) {
		t.Errorf("inside: %+v", got)
	}
	if got := cocoaPopupFrame(cgPoint{X: 990, Y: 50}, 50, 40, screen); got != (cgRect{X: 950, Y: 25, W: 50, H: 40}) {
		t.Errorf("bottom right: %+v", got)
	}
	if got := cocoaPopupFrame(cgPoint{X: -5, Y: 900}, 50, 40, screen); got != (cgRect{X: 0, Y: 685, W: 50, H: 40}) {
		t.Errorf("top left: %+v", got)
	}
	if got := cocoaPopupFrame(cgPoint{X: -5, Y: 900}, 50, 40, cgRect{}); got != (cgRect{X: -5, Y: 860, W: 50, H: 40}) {
		t.Errorf("no screen: %+v", got)
	}
}

func TestCocoaFileTypes(t *testing.T) {
	got := cocoaFileTypes([]FileFilter{{"Wave", "*.wav"}, {"Audio", "*.aif;*.aiff, *.wav"}, {"Raw", "pcm"}})
	if want := []string{"wav", "aif", "aiff", "pcm"}; !slices.Equal(got, want) {
		t.Errorf("types = %q, want %q", got, want)
	}
	for _, all := range []string{"*", "*.*", "*.wav;*.*"} {
		if got := cocoaFileTypes([]FileFilter{{"All", all}}); got != nil {
			t.Errorf("%q: %q, want nil", all, got)
		}
	}
	if got := cocoaFileTypes(nil); got != nil {
		t.Errorf("no filters: %q", got)
	}
}

func TestCocoaMenuLabel(t *testing.T) {
	for _, c := range []struct{ in, title, key string }{
		{"Seven", "Seven", ""}, {"&Open", "Open", "o"}, {"Save &As", "Save As", "a"},
		{"Fish && &Chips", "Fish & Chips", "c"}, {"&A &B", "A B", "a"}, {"End&", "End", ""},
	} {
		if title, key := cocoaMenuLabel(c.in); title != c.title || key != c.key {
			t.Errorf("cocoaMenuLabel(%q) = %q, %q; want %q, %q", c.in, title, key, c.title, c.key)
		}
	}
}

func TestCocoaMenuCommands(t *testing.T) {
	items := []MenuItem{
		{ID: 10, Label: "A"},
		{Separator: true},
		{Label: "Sub", Items: []MenuItem{{ID: 20, Label: "B"}, {Separator: true}, {ID: 21, Label: "C", Disabled: true}}},
		{ID: 30, Label: "D", Checked: true},
	}
	if got, want := cocoaMenuCommands(items, nil), []int{10, 20, 21, 30}; !slices.Equal(got, want) {
		t.Errorf("commands = %v, want %v", got, want)
	}
}
