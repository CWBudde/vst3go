// Package editorkit turns a drawing and an input handler into a VST3 editor
// view on every platform pkg/ui/native supports.
//
// It owns the IPlugView lifecycle that each editor would otherwise repeat:
// opening and closing the native window, the UI timer, host resizing and
// content scaling, and the reentrancy a host can cause by removing the view
// from inside a callback. Content only paints frames and reacts to events.
package editorkit

import (
	"errors"
	"image"
	"math"
	"time"

	"github.com/cwbudde/vst3go/pkg/plugin"
	"github.com/cwbudde/vst3go/pkg/ui/native"
)

// Content is an editor's drawing and behavior.
type Content interface {
	// LogicalSize is the design size at content scale 1, in host units.
	LogicalSize() plugin.EditorSize
	// Paint renders a complete frame into f.RGBA.
	Paint(f *Frame)
	// Event handles input. X and Y are in logical units. Return true when
	// consumed. Call k.Invalidate to repaint.
	Event(k *Kit, e native.Event) bool
}

// Ticker is optional Content that does periodic work, for example meters.
type Ticker interface {
	Tick(k *Kit)
}

// Attacher is optional Content notified when its window opens and closes.
type Attacher interface {
	Attached(k *Kit)
	Detached(k *Kit)
}

// HostKeys is optional Content for keys the host delivers through
// IPlugView::onKeyDown. Windows hosts can also deliver the same key as a
// native event, and on X11 a native key the content does not use goes on to
// the host, which may pass it back through onKeyDown; handle a key in one
// place only.
type HostKeys interface {
	HostKey(k *Kit, key plugin.EditorKey, down bool) bool
}

// Options configures the view.
type Options struct {
	// Platforms restricts the supported parents; empty means the one
	// pkg/ui/native handles on this OS.
	Platforms []plugin.EditorPlatform
	Title     string
	Input     native.InputMask
	// Tick is the UI timer interval: it pumps X11 events and calls
	// Ticker. Zero means 16 ms.
	Tick time.Duration
	// Scalable accepts VST3 content scale factors between MinScale and
	// MaxScale (zero: 0.5 and 8).
	Scalable           bool
	MinScale, MaxScale float64
	// Constrain makes the view resizable by the host. It adjusts a
	// proposed size; nil keeps the size fixed at the scaled logical size.
	Constrain func(plugin.EditorSize) plugin.EditorSize
	// BackingResolution paints frames in the window's device pixels, which
	// differ from host units on Retina displays. By default frames have the
	// window's size in host units and macOS magnifies them nearest-neighbor,
	// as the original editors' AppKit views did.
	BackingResolution bool
}

// Frame is the target of one Paint.
type Frame struct {
	// RGBA has the window's size in host units, or in device pixels with
	// Options.BackingResolution. It is reused between frames; paint every
	// pixel.
	RGBA *image.RGBA
	// Logical is Content's design size; Scale maps logical units to RGBA
	// pixels horizontally and vertically.
	Logical        plugin.EditorSize
	ScaleX, ScaleY float64
}

// Kit is the view's toolbox, valid while the window is attached.
type Kit struct {
	v *view
}

// Context returns the editor context passed to New.
func (k *Kit) Context() plugin.EditorContext { return k.v.ctx }

// Parameters returns the instance's parameters.
func (k *Kit) Parameters() plugin.EditorParameters { return k.v.ctx.Parameters }

// Window returns the native window, or nil while detached.
func (k *Kit) Window() *native.Window { return k.v.win }

// Invalidate repaints after the current event or tick.
func (k *Kit) Invalidate() { k.v.dirty = true }

// Scale returns the VST3 content scale factor.
func (k *Kit) Scale() float64 { return k.v.scale }

// Capture routes the pointer to the window until ReleaseCapture.
func (k *Kit) Capture() bool { return k.v.win != nil && k.v.win.Capture() }

// ReleaseCapture ends a capture.
func (k *Kit) ReleaseCapture() {
	if k.v.win != nil {
		k.v.win.ReleaseCapture()
	}
}

// Track lets the kit end d's gesture when focus or capture is lost and when
// the view is removed.
func (k *Kit) Track(d *ParamDrag) {
	for _, t := range k.v.tracked {
		if t == d {
			return
		}
	}
	k.v.tracked = append(k.v.tracked, d)
}

// Nudge changes a parameter by delta in one complete gesture, for wheel and
// key steps.
func (k *Kit) Nudge(id uint32, delta float64) error {
	p := k.v.ctx.Parameters
	value, ok := p.Normalized(id)
	if !ok {
		return errors.New("editorkit: unknown parameter")
	}
	if err := p.BeginEdit(id); err != nil {
		return err
	}
	err := p.PerformEdit(id, min(max(value+delta, 0), 1))
	_ = p.EndEdit(id)
	k.Invalidate()
	return err
}

// Defaults for Options.
const (
	defaultTick     = 16 * time.Millisecond
	defaultMinScale = 0.5
	defaultMaxScale = 8
	// pumpBatch bounds the X11 events one tick dispatches.
	pumpBatch = 256
)

// New returns the editor view for a CreateEditor implementation.
func New(ctx plugin.EditorContext, c Content, o Options) plugin.EditorView {
	if o.Tick <= 0 {
		o.Tick = defaultTick
	}
	if o.MinScale <= 0 {
		o.MinScale = defaultMinScale
	}
	if o.MaxScale <= 0 {
		o.MaxScale = defaultMaxScale
	}
	v := &view{ctx: ctx, content: c, opts: o, scale: 1}
	v.kit = &Kit{v: v}
	v.target = c.LogicalSize()
	v.size = v.target
	if o.Constrain != nil {
		return &resizableView{v}
	}
	return v
}

type view struct {
	ctx     plugin.EditorContext
	content Content
	opts    Options
	kit     *Kit

	win     *native.Window
	stop    func()
	gen     uint64
	dirty   bool
	scale   float64
	size    plugin.EditorSize // current host size
	target  plugin.EditorSize // size asked of the host
	frame   Frame
	tracked []*ParamDrag
	pointer image.Point
}

type resizableView struct{ *view }

var (
	_ plugin.EditorInput     = (*view)(nil)
	_ plugin.ScalableEditor  = (*view)(nil)
	_ plugin.ResizableEditor = (*resizableView)(nil)
)

func (r *resizableView) ConstrainSize(s plugin.EditorSize) plugin.EditorSize {
	s = r.opts.Constrain(s)
	return plugin.EditorSize{Width: max(1, s.Width), Height: max(1, s.Height)}
}

func (v *view) SupportsPlatform(p plugin.EditorPlatform) bool {
	if !native.Supports(native.Platform(p)) {
		return false
	}
	if len(v.opts.Platforms) == 0 {
		return true
	}
	for _, q := range v.opts.Platforms {
		if q == p {
			return true
		}
	}
	return false
}

func (v *view) InitialSize() plugin.EditorSize { return v.target }

func (v *view) Attach(p plugin.EditorPlatform, parent uintptr) error {
	if !v.SupportsPlatform(p) || parent == 0 || v.win != nil {
		return errors.New("editorkit: invalid attachment")
	}
	v.gen++
	gen := v.gen
	win, err := native.Open(native.Platform(p), parent, native.Options{
		Size: native.Size{Width: v.size.Width, Height: v.size.Height}, Title: v.opts.Title,
		Input: v.opts.Input, Handler: v.handle,
	})
	if err != nil {
		return err
	}
	v.win = win
	if err := v.startTimer(p, gen); err != nil {
		return err
	}
	if target := v.target; target != v.size {
		if err := v.ctx.RequestResize(target); err != nil && v.gen == gen && v.target == target {
			v.target = v.size
		}
	}
	if v.gen != gen {
		return errors.New("editorkit: view removed during attachment")
	}
	if !win.Alive() {
		v.Remove()
		return errors.New("editorkit: parent destroyed during attachment")
	}
	if a, ok := v.content.(Attacher); ok {
		a.Attached(v.kit)
		if v.gen != gen {
			return errors.New("editorkit: view removed during attachment")
		}
	}
	v.dirty = true
	v.flush()
	return nil
}

// startTimer starts the UI timer for the attachment gen. Only X11 needs it
// to work: its events arrive through the pump.
func (v *view) startTimer(p plugin.EditorPlatform, gen uint64) error {
	stop, err := v.ctx.StartTimer(v.opts.Tick, v.tick)
	if v.gen != gen {
		if stop != nil {
			stop()
		}
		return errors.New("editorkit: view removed during timer registration")
	}
	if err != nil && p == plugin.EditorX11EmbedWindowID {
		v.Remove()
		return err
	}
	v.stop = stop
	return nil
}

func (v *view) Remove() {
	win, stop := v.win, v.stop
	if win == nil {
		return
	}
	v.gen++
	v.win, v.stop = nil, nil
	v.frame = Frame{}
	if stop != nil {
		stop()
	}
	win.Close()
	v.endTracked()
	if a, ok := v.content.(Attacher); ok {
		a.Detached(v.kit)
	}
}

func (v *view) Resize(s plugin.EditorSize) error {
	if s.Width <= 0 || s.Height <= 0 {
		return errors.New("editorkit: invalid size")
	}
	if v.opts.Constrain == nil && s != v.target {
		return errors.New("editorkit: the editor has a fixed size")
	}
	if v.win != nil {
		if err := v.win.Resize(native.Size{Width: s.Width, Height: s.Height}); err != nil {
			return err
		}
	}
	v.size = s
	if v.opts.Constrain != nil {
		v.target = s
	}
	v.dirty = true
	v.flush()
	return nil
}

func (v *view) SetScaleFactor(factor float32) error {
	f := float64(factor)
	if !v.opts.Scalable {
		if f == 1 {
			return nil
		}
		return errors.New("editorkit: content scaling not supported")
	}
	if !(f >= v.opts.MinScale && f <= v.opts.MaxScale) {
		return errors.New("editorkit: scale out of range")
	}
	logical := v.content.LogicalSize()
	gen, previous, previousScale := v.gen, v.target, v.scale
	target := plugin.EditorSize{Width: int32(math.Round(float64(logical.Width) * f)),
		Height: int32(math.Round(float64(logical.Height) * f))}
	v.target, v.scale = target, f
	if v.win != nil && target != v.size {
		if err := v.ctx.RequestResize(target); err != nil {
			if v.gen == gen && v.target == target && v.scale == f {
				v.target, v.scale = previous, previousScale
			}
			return err
		}
	}
	return nil
}

// OnFocus delivers the host's IPlugView::onFocus as a focus event.
func (v *view) OnFocus(focused bool) {
	if v.win == nil {
		return
	}
	kind := native.EventFocusOut
	if focused {
		kind = native.EventFocusIn
	}
	v.handle(v.win, native.Event{Kind: kind})
}

func (v *view) OnKey(key plugin.EditorKey, down bool) bool {
	h, ok := v.content.(HostKeys)
	if !ok || v.win == nil {
		return false
	}
	used := h.HostKey(v.kit, key, down)
	v.flush()
	return used
}

func (v *view) OnWheel(distance float32) bool {
	if v.win == nil {
		return false
	}
	return v.handle(v.win, native.Event{Kind: native.EventWheel, WheelY: float64(distance),
		X: float64(v.pointer.X), Y: float64(v.pointer.Y)})
}

// handle receives native events, converts them to logical units and paints
// afterwards if the content invalidated.
func (v *view) handle(w *native.Window, e native.Event) bool {
	if w != v.win {
		return false
	}
	if e.Kind >= native.EventPointerDown && e.Kind <= native.EventWheel {
		v.pointer = image.Pt(int(e.X), int(e.Y))
	}
	logical := v.content.LogicalSize()
	if v.size.Width > 0 && v.size.Height > 0 {
		// Multiply first: editors have always computed x*logical/size.
		e.X = e.X * float64(logical.Width) / float64(v.size.Width)
		e.Y = e.Y * float64(logical.Height) / float64(v.size.Height)
	}
	gen := v.gen
	switch e.Kind {
	case native.EventDestroyed:
		v.content.Event(v.kit, e)
		if v.gen == gen {
			v.Remove()
		}
		return true
	case native.EventFocusOut, native.EventCaptureLost:
		v.endTracked()
	case native.EventBackingChanged:
		v.dirty = true // repaint at the new backing size
	}
	used := v.content.Event(v.kit, e)
	if v.gen == gen {
		v.flush()
	}
	return used
}

func (v *view) tick() {
	win := v.win
	if win == nil {
		return
	}
	gen := v.gen
	win.Pump(pumpBatch)
	if v.gen != gen {
		return
	}
	if t, ok := v.content.(Ticker); ok {
		t.Tick(v.kit)
		if v.gen != gen {
			return
		}
	}
	v.flush()
}

// flush paints and presents when invalidated.
func (v *view) flush() {
	if !v.dirty || v.win == nil {
		return
	}
	v.dirty = false
	px := v.win.BackingSize()
	if !v.opts.BackingResolution {
		size := v.win.Size()
		px = image.Pt(int(size.Width), int(size.Height))
	}
	if px.X <= 0 || px.Y <= 0 {
		return
	}
	if v.frame.RGBA == nil || v.frame.RGBA.Rect.Dx() != px.X || v.frame.RGBA.Rect.Dy() != px.Y {
		v.frame.RGBA = image.NewRGBA(image.Rect(0, 0, px.X, px.Y))
	}
	logical := v.content.LogicalSize()
	v.frame.Logical = logical
	v.frame.ScaleX = float64(px.X) / float64(logical.Width)
	v.frame.ScaleY = float64(px.Y) / float64(logical.Height)
	gen := v.gen
	v.content.Paint(&v.frame)
	if v.gen == gen && v.win != nil {
		_ = v.win.Present(v.frame.RGBA)
	}
}

func (v *view) endTracked() {
	for _, d := range v.tracked {
		if d.Active() {
			d.End()
			v.kit.ReleaseCapture()
		}
	}
}
