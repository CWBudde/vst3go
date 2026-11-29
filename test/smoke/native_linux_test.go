//go:build smoke && linux

package smoke

import (
	"fmt"
	"os"
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

func xsync(c *xgb.Conn) { _, _ = xproto.GetInputFocus(c).Reply() }

func xpixel(t *testing.T, c *xgb.Conn, w xproto.Window, x, y int16) [3]byte {
	t.Helper()
	img, err := xproto.GetImage(c, xproto.ImageFormatZPixmap, xproto.Drawable(w), x, y, 1, 1, ^uint32(0)).Reply()
	if err != nil {
		t.Fatalf("GetImage: %v", err)
	}
	return [3]byte{img.Data[2], img.Data[1], img.Data[0]}
}

func TestNativeEditorX11(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("DISPLAY not set; run under xvfb-run")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		t.Skipf("no X server: %v", err)
	}
	defer conn.Close()
	if err := xtest.Init(conn); err != nil {
		t.Skip("XTEST missing")
	}
	screen := xproto.Setup(conn).DefaultScreen(conn)
	if screen.RootDepth != 24 {
		t.Skipf("pixel checks expect depth 24, have %d", screen.RootDepth)
	}
	parent, _ := xproto.NewWindowId(conn)
	xproto.CreateWindow(conn, 0, parent, screen.Root, 0, 0, 640, 480, 0, xproto.WindowClassInputOutput, 0, 0, nil)
	xproto.MapWindow(conn, parent)
	xsync(conn)

	dir, driver := buildNativeHost(t)
	h := startNativeHost(t, dir, driver)
	h.do(fmt.Sprintf("attach %d", parent))
	h.do("tick 4")
	tree, err := xproto.QueryTree(conn, parent).Reply()
	if err != nil || len(tree.Children) != 1 {
		t.Fatalf("children after attach: %v %v", tree, err)
	}
	child := tree.Children[0]
	geom, _ := xproto.GetGeometry(conn, xproto.Drawable(child)).Reply()
	if geom.Width != 160 || geom.Height != 100 {
		t.Fatalf("child %dx%d, want 160x100", geom.Width, geom.Height)
	}
	want := map[[2]int16][3]byte{{10, 10}: {255, 0, 0}, {150, 10}: {0, 255, 0}, {10, 90}: {0, 0, 255}, {150, 90}: {128, 128, 128}}
	for p, c := range want {
		if got := xpixel(t, conn, child, p[0], p[1]); got != c {
			t.Fatalf("pixel %v = %v, want %v", p, got, c)
		}
	}

	// Drag upwards by 40 logical units on a 100-unit range: +0.4.
	tr, _ := xproto.TranslateCoordinates(conn, child, screen.Root, 120, 80).Reply()
	xtest.FakeInput(conn, xproto.MotionNotify, 0, 0, screen.Root, tr.DstX, tr.DstY, 0)
	xtest.FakeInput(conn, xproto.ButtonPress, 1, 0, screen.Root, 0, 0, 0)
	xtest.FakeInput(conn, xproto.MotionNotify, 0, 0, screen.Root, tr.DstX, tr.DstY-40, 0)
	xtest.FakeInput(conn, xproto.ButtonRelease, 1, 0, screen.Root, 0, 0, 0)
	xsync(conn)
	out := h.do("tick 10")
	if !contains(out, "begin 0") || !contains(out, "end 0") {
		t.Fatalf("gesture trace %q", out)
	}
	if p := h.do("param"); len(p) != 1 || p[0] != "param 0.9000" {
		t.Fatalf("param after drag: %q", p)
	}
	if got := xpixel(t, conn, child, 150, 90); got != [3]byte{230, 230, 230} {
		t.Fatalf("repainted level %v", got)
	}

	// Content scale 2 resizes through the frame.
	out = h.do("scale 2")
	if !contains(out, "resize 320 200") {
		t.Fatalf("scale output %q", out)
	}
	h.do("tick 2")
	geom, _ = xproto.GetGeometry(conn, xproto.Drawable(child)).Reply()
	if geom.Width != 320 || geom.Height != 200 {
		t.Fatalf("scaled child %dx%d", geom.Width, geom.Height)
	}
	if got := xpixel(t, conn, child, 300, 190); got != [3]byte{230, 230, 230} {
		t.Fatalf("scaled pixel %v", got)
	}

	h.do("remove")
	xsync(conn)
	tree, _ = xproto.QueryTree(conn, parent).Reply()
	if len(tree.Children) != 0 {
		t.Fatalf("child left after remove: %v", tree.Children)
	}
	h.do(fmt.Sprintf("attach %d", parent))
	h.do("tick 2")
	tree, _ = xproto.QueryTree(conn, parent).Reply()
	if len(tree.Children) != 1 {
		t.Fatalf("children after reattach: %v", tree.Children)
	}

	// The host destroys the parent without removing the view first.
	xproto.DestroyWindow(conn, parent)
	xsync(conn)
	h.do("tick 4")
	h.do("remove")
	h.quit()
}
