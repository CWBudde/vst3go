//go:build smoke && windows

package smoke

import (
	"strings"
	"testing"
)

// TestNativeEditorWindows: the host creates its own parent HWND and frame
// without IRunLoop, so the editor's timer comes from uitimer.
func TestNativeEditorWindows(t *testing.T) {
	dir, driver := buildNativeHost(t)
	h := startNativeHost(t, dir, driver)
	h.do("attach")
	h.do("tick 10")
	if child := h.do("child"); len(child) != 1 || strings.HasSuffix(child[0], " 0000000000000000") {
		t.Fatalf("no child window: %q", child)
	}
	if size := h.do("size"); len(size) != 1 || size[0] != "size 160 100" {
		t.Fatalf("size %q", size)
	}
	want := map[string]string{"10 10": "pixel 255 0 0", "150 10": "pixel 0 255 0",
		"10 90": "pixel 0 0 255", "150 90": "pixel 128 128 128"}
	for at, color := range want {
		if got := h.do("pixel " + at); len(got) != 1 || got[0] != color {
			t.Fatalf("pixel %s = %q, want %s", at, got, color)
		}
	}
	// drag checks GetCapture right after the synchronous button press.
	out := h.do("drag 120 80 0 -40")
	if !contains(out, "begin 0") || !contains(out, "end 0") {
		t.Fatalf("gesture trace %q", out)
	}
	if p := h.do("param"); len(p) != 1 || p[0] != "param 0.9000" {
		t.Fatalf("param after drag: %q", p)
	}
	h.do("tick 4")
	if got := h.do("pixel 150 90"); len(got) != 1 || got[0] != "pixel 230 230 230" {
		t.Fatalf("repaint %q", got)
	}
	if out := h.do("scale 2"); !contains(out, "resize 320 200") {
		t.Fatalf("scale output %q", out)
	}
	h.do("tick 4")
	if size := h.do("size"); len(size) != 1 || size[0] != "size 320 200" {
		t.Fatalf("scaled size %q", size)
	}
	h.do("remove")
	h.do("attach")
	h.do("tick 4")
	h.do("remove")
	h.quit()
}
