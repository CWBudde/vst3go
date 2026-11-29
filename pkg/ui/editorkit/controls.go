package editorkit

import (
	"errors"
	"image"
	"image/draw"
	"math"

	"github.com/cwbudde/vst3go/pkg/plugin"
)

// Params is the subset of plugin.EditorParameters a gesture needs.
type Params interface {
	Normalized(id uint32) (float64, bool)
	BeginEdit(id uint32) error
	PerformEdit(id uint32, normalized float64) error
	EndEdit(id uint32) error
}

var _ Params = plugin.EditorParameters{}

// ParamDrag maps a pointer drag to one parameter gesture: BeginEdit on
// press, PerformEdit while moving and EndEdit on release.
type ParamDrag struct {
	Params Params
	// Range is the drag distance in logical units for the full range;
	// zero means 200. Fine divides the speed while Shift is held; zero
	// means 10.
	Range float64
	Fine  float64
	// Horizontal drags left to right instead of bottom to top.
	Horizontal bool

	id     uint32
	active bool
	value  float64
	last   float64
}

// Begin starts a gesture at a logical pointer position.
func (d *ParamDrag) Begin(id uint32, x, y float64) error {
	if d.active {
		d.End()
	}
	value, ok := d.Params.Normalized(id)
	if !ok {
		return errors.New("editorkit: unknown parameter")
	}
	// Mark the gesture open first: the host may remove the view from inside
	// BeginEdit, and the removal must then end this gesture.
	d.id, d.active, d.value = id, true, value
	d.last = d.axis(x, y)
	if err := d.Params.BeginEdit(id); err != nil {
		d.active = false
		return err
	}
	return nil
}

func (d *ParamDrag) axis(x, y float64) float64 {
	if d.Horizontal {
		return x
	}
	return -y
}

// Move follows the pointer and returns the new normalized value.
func (d *ParamDrag) Move(x, y float64, fine bool) float64 {
	if !d.active {
		return d.value
	}
	span := d.Range
	if span <= 0 {
		span = 200
	}
	if fine {
		f := d.Fine
		if f <= 0 {
			f = 10
		}
		span *= f
	}
	pos := d.axis(x, y)
	delta := (pos - d.last) / span
	d.last = pos
	d.Set(d.value + delta)
	return d.value
}

// Set performs an absolute edit within the gesture.
func (d *ParamDrag) Set(normalized float64) {
	if !d.active || math.IsNaN(normalized) {
		return
	}
	d.value = min(max(normalized, 0), 1)
	_ = d.Params.PerformEdit(d.id, d.value)
}

// End closes the gesture. It is safe to call when no gesture is active.
func (d *ParamDrag) End() {
	if !d.active {
		return
	}
	d.active = false
	_ = d.Params.EndEdit(d.id)
}

// Active reports an open gesture.
func (d *ParamDrag) Active() bool { return d.active }

// ID returns the parameter of the current or last gesture.
func (d *ParamDrag) ID() uint32 { return d.id }

// Filmstrip is a knob or switch drawn from a strip of equally sized frames.
type Filmstrip struct {
	Image    *image.RGBA
	Frames   int
	Vertical bool // frames stacked top to bottom
}

// Index returns the frame for a normalized value, rounding to nearest.
func (f Filmstrip) Index(normalized float64) int {
	if f.Frames <= 1 || math.IsNaN(normalized) {
		return 0
	}
	n := min(max(normalized, 0), 1)
	// floor(x + 0.5), as the C editors rounded; math.Round differs at the
	// last bit for x just below a half.
	const half = 0.5
	return int(math.Floor(n*float64(f.Frames-1) + half))
}

// FrameRect returns frame i's rectangle within Image.
func (f Filmstrip) FrameRect(i int) image.Rectangle {
	b := f.Image.Bounds()
	frames := max(f.Frames, 1)
	i = min(max(i, 0), frames-1)
	if f.Vertical {
		h := b.Dy() / frames
		return image.Rect(b.Min.X, b.Min.Y+i*h, b.Max.X, b.Min.Y+(i+1)*h)
	}
	w := b.Dx() / frames
	return image.Rect(b.Min.X+i*w, b.Min.Y, b.Min.X+(i+1)*w, b.Max.Y)
}

// Draw composites the frame for normalized at dst position at.
func (f Filmstrip) Draw(dst draw.Image, at image.Point, normalized float64) {
	r := f.FrameRect(f.Index(normalized))
	draw.Draw(dst, image.Rectangle{Min: at, Max: at.Add(r.Size())}, f.Image, r.Min, draw.Over)
}
