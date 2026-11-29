//go:build smoke && darwin

package smoke

import (
	"fmt"
	"strings"
	"testing"
)

// TestNativeEditorDarwin: the host attaches to an NSWindow's content view and
// its frame has no IRunLoop, so the editor's timer comes from uitimer
// (a CFRunLoopTimer that the host's run loop drives).
func TestNativeEditorDarwin(t *testing.T) {
	dir, driver := buildNativeHost(t)
	h := startNativeHost(t, dir, driver)
	h.do("attach")
	h.do("tick 10")
	if child := h.do("child"); len(child) != 1 || child[0] == "child 0x0" {
		t.Fatalf("no child view: %q", child)
	}
	if size := h.do("size"); len(size) != 1 || size[0] != "size 160 100" {
		t.Fatalf("size %q", size)
	}
	want := map[string][3]int{"10 10": {255, 0, 0}, "150 10": {0, 255, 0},
		"10 90": {0, 0, 255}, "150 90": {128, 128, 128}}
	for at, color := range want {
		checkPixel(t, h, at, color)
	}
	out := h.do("drag 120 80 0 -40")
	if !contains(out, "begin 0") || !contains(out, "end 0") {
		t.Fatalf("gesture trace %q", out)
	}
	if p := h.do("param"); len(p) != 1 || p[0] != "param 0.9000" {
		t.Fatalf("param after drag: %q", p)
	}
	h.do("tick 4")
	checkPixel(t, h, "150 90", [3]int{230, 230, 230})
	if out := h.do("scale 2"); !contains(out, "resize 320 200") {
		t.Fatalf("scale output %q", out)
	}
	h.do("tick 4")
	if size := h.do("size"); len(size) != 1 || size[0] != "size 320 200" {
		t.Fatalf("scaled size %q", size)
	}
	h.do("remove")
	if child := h.do("child"); len(child) != 1 || child[0] != "child 0x0" {
		t.Fatalf("child left after remove: %q", child)
	}
	h.do("attach")
	h.do("tick 4")
	checkPixel(t, h, "10 10", [3]int{255, 0, 0})
	h.do("remove")
	h.quit()
}

// checkPixel reads one pixel; the host captures in sRGB, the presented space.
func checkPixel(t *testing.T, h *nativeHost, at string, want [3]int) {
	t.Helper()
	got := h.do("pixel " + at)
	var c [3]int
	if len(got) != 1 {
		t.Fatalf("pixel %s = %q", at, got)
	}
	if _, err := fmt.Sscanf(strings.TrimPrefix(got[0], "pixel "), "%d %d %d", &c[0], &c[1], &c[2]); err != nil {
		t.Fatalf("pixel %s = %q: %v", at, got, err)
	}
	for i := range c {
		if c[i] != want[i] {
			t.Fatalf("pixel %s = %v, want %v", at, c, want)
		}
	}
}
