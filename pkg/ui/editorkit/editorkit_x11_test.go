//go:build linux

package editorkit

import (
	"errors"
	"image/color"
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"github.com/cwbudde/vst3go/pkg/plugin"
	"github.com/cwbudde/vst3go/pkg/ui/native"
)

// testContent paints a solid color that depends on its state and records
// events.
type testContent struct {
	shade    uint8
	events   []native.Event
	removeOn native.EventKind
	remove   func()
	ticks    int
	detached bool
	onDetach func()
}

func (c *testContent) LogicalSize() plugin.EditorSize {
	return plugin.EditorSize{Width: 100, Height: 50}
}

func (c *testContent) Paint(f *Frame) {
	for i := 0; i < len(f.RGBA.Pix); i += 4 {
		f.RGBA.Pix[i], f.RGBA.Pix[i+1], f.RGBA.Pix[i+2], f.RGBA.Pix[i+3] = c.shade, 0, 0, 255
	}
}

func (c *testContent) Event(k *Kit, e native.Event) bool {
	c.events = append(c.events, e)
	if e.Kind == native.EventPointerDown {
		c.shade = 200
		k.Invalidate()
	}
	if c.removeOn != native.EventNone && e.Kind == c.removeOn {
		c.remove()
	}
	return true
}

func (c *testContent) Tick(*Kit)     { c.ticks++ }
func (c *testContent) Attached(*Kit) {}
func (c *testContent) Detached(*Kit) {
	c.detached = true
	if c.onDetach != nil {
		c.onDetach()
	}
}

// fakeHost implements the context hooks: a manual timer and a frame that
// resizes the view synchronously, as hosts do.
type fakeHost struct {
	tick  func()
	view  plugin.EditorView
	sizes []plugin.EditorSize
}

func (h *fakeHost) context() plugin.EditorContext {
	return plugin.NewEditorContext(plugin.EditorHooks{
		StartTimer: func(_ time.Duration, tick func()) (func(), error) {
			h.tick = tick
			return func() { h.tick = nil }, nil
		},
		Resize: func(s plugin.EditorSize) error {
			h.sizes = append(h.sizes, s)
			return h.view.Resize(s)
		},
	})
}

func xParent(t *testing.T) (*xgb.Conn, xproto.Window, *xproto.ScreenInfo) {
	t.Helper()
	if os.Getenv("DISPLAY") == "" {
		t.Skip("DISPLAY not set; run under xvfb-run")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		t.Skipf("no X server: %v", err)
	}
	if err := xtest.Init(conn); err != nil {
		t.Skip("XTEST missing")
	}
	t.Cleanup(conn.Close)
	screen := xproto.Setup(conn).DefaultScreen(conn)
	parent, _ := xproto.NewWindowId(conn)
	// Keep clear of the native package's test windows (x < 410): Xvfb has
	// no backing store, so an overlapped child reads back black. Packages
	// that inject XTEST input still need go test -p 1.
	xproto.CreateWindow(conn, 0, parent, screen.Root, 450, 10, 400, 300, 0, xproto.WindowClassInputOutput, 0, 0, nil)
	xproto.MapWindow(conn, parent)
	_, _ = xproto.GetInputFocus(conn).Reply()
	return conn, parent, screen
}

// pixel reads one pixel, waiting up to a second for it to have red level
// want: the view's frame travels over its own X connection.
// pixel waits up to a second for the red channel at x, y to show want and
// returns the pixel. It decodes 24/32-bit BGRX and 16-bit RGB565 (Xvfb's
// little-endian layouts); at depth 16 red only has 5 bits, so it matches
// within one step and returns want when it does.
func pixel(t *testing.T, conn *xgb.Conn, win xproto.Window, x, y int16, want uint8) color.RGBA {
	t.Helper()
	var c color.RGBA
	for deadline := time.Now().Add(time.Second); ; time.Sleep(5 * time.Millisecond) {
		img, err := xproto.GetImage(conn, xproto.ImageFormatZPixmap, xproto.Drawable(win), x, y, 1, 1, ^uint32(0)).Reply()
		if err != nil || len(img.Data) < 2 {
			t.Fatalf("GetImage: %v", err)
		}
		tolerance := 0
		if img.Depth == 16 {
			v := int(img.Data[0]) | int(img.Data[1])<<8
			expand := func(bits, max int) uint8 { return uint8(bits * 255 / max) }
			c = color.RGBA{expand(v>>11, 31), expand(v>>5&63, 63), expand(v&31, 31), 255}
			tolerance = 255 / 31
		} else {
			c = color.RGBA{img.Data[2], img.Data[1], img.Data[0], 255}
		}
		if d := int(c.R) - int(want); d >= -tolerance && d <= tolerance {
			c.R = want
			return c
		}
		if time.Now().After(deadline) {
			return c
		}
	}
}

func TestKitLifecycleOnX11(t *testing.T) {
	conn, parent, screen := xParent(t)
	host := &fakeHost{}
	content := &testContent{shade: 40}
	view := New(host.context(), content, Options{Scalable: true})
	host.view = view
	if err := view.(plugin.ScalableEditor).SetScaleFactor(2); err != nil {
		t.Fatal(err)
	}
	if got := view.InitialSize(); got != (plugin.EditorSize{Width: 200, Height: 100}) {
		t.Fatalf("scaled initial size %v", got)
	}
	// Before attach the host adopts the size the view asks for.
	if err := view.Resize(view.InitialSize()); err != nil {
		t.Fatal(err)
	}
	if err := view.Attach(plugin.EditorX11EmbedWindowID, uintptr(parent)); err != nil {
		t.Fatal(err)
	}
	if host.tick == nil {
		t.Fatal("no timer started")
	}
	tree, _ := xproto.QueryTree(conn, parent).Reply()
	if len(tree.Children) != 1 {
		t.Fatalf("children %v", tree.Children)
	}
	child := tree.Children[0]
	geom, _ := xproto.GetGeometry(conn, xproto.Drawable(child)).Reply()
	if geom.Width != 200 || geom.Height != 100 {
		t.Fatalf("child %dx%d", geom.Width, geom.Height)
	}
	if c := pixel(t, conn, child, 150, 80, 40); c.R != 40 {
		t.Fatalf("first frame %v", c)
	}

	// A click arrives through the pump in logical coordinates and repaints.
	tr, _ := xproto.TranslateCoordinates(conn, child, screen.Root, 100, 50).Reply()
	xtest.FakeInput(conn, xproto.MotionNotify, 0, 0, screen.Root, tr.DstX, tr.DstY, 0)
	xtest.FakeInput(conn, xproto.ButtonPress, 1, 0, screen.Root, 0, 0, 0)
	xtest.FakeInput(conn, xproto.ButtonRelease, 1, 0, screen.Root, 0, 0, 0)
	_, _ = xproto.GetInputFocus(conn).Reply()
	deadline := time.Now().Add(time.Second)
	for content.shade != 200 && time.Now().Before(deadline) {
		host.tick()
		time.Sleep(2 * time.Millisecond)
	}
	var down native.Event
	for _, e := range content.events {
		if e.Kind == native.EventPointerDown {
			down = e
		}
	}
	if down.X != 50 || down.Y != 25 {
		t.Fatalf("logical press at %v,%v", down.X, down.Y)
	}
	if c := pixel(t, conn, child, 10, 10, 200); c.R != 200 {
		t.Fatalf("repaint %v", c)
	}

	// Scaling back requests a resize that the host applies synchronously.
	if err := view.(plugin.ScalableEditor).SetScaleFactor(1); err != nil {
		t.Fatal(err)
	}
	geom, _ = xproto.GetGeometry(conn, xproto.Drawable(child)).Reply()
	if geom.Width != 100 || geom.Height != 50 {
		t.Fatalf("after scale 1: %dx%d", geom.Width, geom.Height)
	}
	if ticks := content.ticks; ticks == 0 {
		t.Fatal("Ticker not called")
	}

	// Content removing the view from inside an event handler is safe.
	content.removeOn = native.EventPointerDown
	content.remove = view.Remove
	tr, _ = xproto.TranslateCoordinates(conn, child, screen.Root, 5, 5).Reply()
	xtest.FakeInput(conn, xproto.MotionNotify, 0, 0, screen.Root, tr.DstX, tr.DstY, 0)
	xtest.FakeInput(conn, xproto.ButtonPress, 1, 0, screen.Root, 0, 0, 0)
	xtest.FakeInput(conn, xproto.ButtonRelease, 1, 0, screen.Root, 0, 0, 0)
	_, _ = xproto.GetInputFocus(conn).Reply()
	deadline = time.Now().Add(time.Second)
	for host.tick != nil && time.Now().Before(deadline) {
		host.tick()
		time.Sleep(2 * time.Millisecond)
	}
	if host.tick != nil || !content.detached {
		t.Fatal("view not removed from its handler")
	}
	tree, _ = xproto.QueryTree(conn, parent).Reply()
	if len(tree.Children) != 0 {
		t.Fatalf("child left after remove: %v", tree.Children)
	}
	// Reattach works.
	if err := view.Attach(plugin.EditorX11EmbedWindowID, uintptr(parent)); err != nil {
		t.Fatal(err)
	}
	view.Remove()
	view.Remove()
}

func TestKitRetainsNewerScaleOnX11(t *testing.T) {
	for _, phase := range []string{"attach", "attached"} {
		t.Run(phase, func(t *testing.T) {
			_, parent, _ := xParent(t)
			var editor plugin.EditorView
			var scalable plugin.ScalableEditor
			rejected := errors.New("host rejected the superseded resize")
			host := plugin.NewEditorContext(plugin.EditorHooks{
				StartTimer: func(time.Duration, func()) (func(), error) {
					return func() {}, nil
				},
				Resize: func(size plugin.EditorSize) error {
					if size.Width == 200 {
						if err := scalable.SetScaleFactor(1.25); err != nil {
							t.Fatal(err)
						}
						return rejected
					}
					// Apply the accepted nested request after the outer callback returns.
					return nil
				},
			})
			editor = New(host, &testContent{}, Options{Scalable: true})
			scalable = editor.(plugin.ScalableEditor)
			if phase == "attach" {
				if err := scalable.SetScaleFactor(2); err != nil {
					t.Fatal(err)
				}
			}
			if err := editor.Attach(plugin.EditorX11EmbedWindowID, uintptr(parent)); err != nil {
				t.Fatal(err)
			}
			defer editor.Remove()
			if phase == "attached" {
				if err := scalable.SetScaleFactor(2); !errors.Is(err, rejected) {
					t.Fatalf("scale request error = %v, want %v", err, rejected)
				}
			}
			want := plugin.EditorSize{Width: 125, Height: 63}
			if got := editor.InitialSize(); got != want {
				t.Fatalf("size after nested request = %v, want %v", got, want)
			}
			if err := editor.Resize(want); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestKitClosesX11ChildBeforeDetachCallback(t *testing.T) {
	conn, parent, _ := xParent(t)
	host := &fakeHost{}
	content := &testContent{onDetach: func() {
		tree, err := xproto.QueryTree(conn, parent).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Children) != 0 {
			t.Errorf("host callback can still see child windows %v", tree.Children)
		}
	}}
	editor := New(host.context(), content, Options{})
	host.view = editor
	if err := editor.Attach(plugin.EditorX11EmbedWindowID, uintptr(parent)); err != nil {
		t.Fatal(err)
	}
	editor.Remove()
}
