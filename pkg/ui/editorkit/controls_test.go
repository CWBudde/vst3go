package editorkit

import (
	"image"
	"image/color"
	"testing"
)

type fakeParams struct {
	values map[uint32]float64
	trace  []string
}

func (p *fakeParams) Normalized(id uint32) (float64, bool) {
	v, ok := p.values[id]
	return v, ok
}

func (p *fakeParams) BeginEdit(id uint32) error {
	p.trace = append(p.trace, "begin")
	return nil
}

func (p *fakeParams) PerformEdit(id uint32, v float64) error {
	p.values[id] = v
	p.trace = append(p.trace, "perform")
	return nil
}

func (p *fakeParams) EndEdit(id uint32) error {
	p.trace = append(p.trace, "end")
	return nil
}

func TestParamDragGesture(t *testing.T) {
	p := &fakeParams{values: map[uint32]float64{7: 0.5}}
	d := ParamDrag{Params: p}
	if err := d.Begin(7, 10, 100); err != nil {
		t.Fatal(err)
	}
	if got := d.Move(10, 50, false); got != 0.75 {
		t.Fatalf("up 50 = %v, want 0.75", got)
	}
	if got := d.Move(10, 40, true); got != 0.755 {
		t.Fatalf("fine up 10 = %v, want 0.755", got)
	}
	if got := d.Move(10, -1000, false); got != 1 {
		t.Fatalf("clamp = %v", got)
	}
	d.End()
	d.End()
	want := []string{"begin", "perform", "perform", "perform", "end"}
	if len(p.trace) != len(want) {
		t.Fatalf("trace %v", p.trace)
	}
	for i := range want {
		if p.trace[i] != want[i] {
			t.Fatalf("trace %v", p.trace)
		}
	}
	if err := d.Begin(99, 0, 0); err == nil || d.Active() {
		t.Fatal("unknown parameter started a gesture")
	}
}

func TestFilmstrip(t *testing.T) {
	strip := image.NewRGBA(image.Rect(0, 0, 4, 20))
	for i := range 5 {
		for y := 4 * i; y < 4*i+4; y++ {
			for x := range 4 {
				strip.SetRGBA(x, y, color.RGBA{uint8(i * 50), 0, 0, 255})
			}
		}
	}
	f := Filmstrip{Image: strip, Frames: 5, Vertical: true}
	cases := map[float64]int{0: 0, 0.12: 0, 0.13: 1, 0.5: 2, 0.99: 4, 1: 4, 2: 4, -1: 0}
	for v, want := range cases {
		if got := f.Index(v); got != want {
			t.Errorf("Index(%v) = %d, want %d", v, got, want)
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, 10, 10))
	f.Draw(dst, image.Pt(3, 3), 0.75)
	if c := dst.RGBAAt(4, 4); c.R != 150 {
		t.Fatalf("drawn frame colour %v", c)
	}
	if c := dst.RGBAAt(8, 8); c.A != 0 {
		t.Fatal("drew outside the frame")
	}
}
