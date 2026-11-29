// Command nativefixture is a VST3 module whose editor is built on
// pkg/ui/editorkit and pkg/ui/native, for the native editor smoke test.
//
// The editor is 160x100 logical units: red, green and blue quadrants, and a
// grey bottom-right quadrant whose level shows parameter 0. Dragging with the
// left button edits parameter 0.
package main

import (
	"github.com/cwbudde/vst3go/pkg/framework/bus"
	"github.com/cwbudde/vst3go/pkg/framework/param"
	fwplugin "github.com/cwbudde/vst3go/pkg/framework/plugin"
	"github.com/cwbudde/vst3go/pkg/framework/process"
	"github.com/cwbudde/vst3go/pkg/plugin"
	_ "github.com/cwbudde/vst3go/pkg/plugin/cbridge"
	"github.com/cwbudde/vst3go/pkg/ui/editorkit"
	"github.com/cwbudde/vst3go/pkg/ui/native"
)

type processor struct {
	parameters *param.Registry
	buses      *bus.Configuration
}

func (p *processor) Initialize(float64, int32) error   { return nil }
func (p *processor) ProcessAudio(ctx *process.Context) { ctx.PassThrough() }
func (p *processor) GetParameters() *param.Registry    { return p.parameters }
func (p *processor) GetBuses() *bus.Configuration      { return p.buses }
func (p *processor) SetActive(bool) error              { return nil }
func (p *processor) GetLatencySamples() int32          { return 0 }
func (p *processor) GetTailSamples() int32             { return 0 }

func (p *processor) CreateEditor(ctx plugin.EditorContext) plugin.EditorView {
	c := &content{params: ctx.Parameters}
	c.drag.Params = ctx.Parameters
	c.drag.Range = 100
	return editorkit.New(ctx, c, editorkit.Options{Title: "Native Kit", Scalable: true})
}

type content struct {
	params plugin.EditorParameters
	drag   editorkit.ParamDrag
}

func (*content) LogicalSize() plugin.EditorSize { return plugin.EditorSize{Width: 160, Height: 100} }

func (c *content) Paint(f *editorkit.Frame) {
	value, _ := c.params.Normalized(0)
	level := uint8(value*255 + 0.5)
	w, h := f.RGBA.Rect.Dx(), f.RGBA.Rect.Dy()
	for y := range h {
		for x := range w {
			r, g, b := level, level, level
			switch left, top := x < w/2, y < h/2; {
			case left && top:
				r, g, b = 255, 0, 0
			case !left && top:
				r, g, b = 0, 255, 0
			case left && !top:
				r, g, b = 0, 0, 255
			}
			i := f.RGBA.PixOffset(x, y)
			f.RGBA.Pix[i], f.RGBA.Pix[i+1], f.RGBA.Pix[i+2], f.RGBA.Pix[i+3] = r, g, b, 255
		}
	}
}

func (c *content) Event(k *editorkit.Kit, e native.Event) bool {
	switch e.Kind {
	case native.EventPointerDown:
		if e.Button != native.ButtonLeft {
			return false
		}
		k.Track(&c.drag)
		if c.drag.Begin(0, e.X, e.Y) == nil {
			k.Capture()
		}
	case native.EventPointerMove:
		if c.drag.Active() {
			c.drag.Move(e.X, e.Y, e.Mods&native.ModShift != 0)
			k.Invalidate()
		}
	case native.EventPointerUp:
		if c.drag.Active() {
			c.drag.End()
			k.ReleaseCapture()
		}
	case native.EventExpose:
		k.Invalidate()
	default:
		return false
	}
	return true
}

type fixture struct{}

func (fixture) GetInfo() fwplugin.Info {
	return fwplugin.Info{ID: "com.vst3go.nativefixture", Name: "Native Kit", Version: "1.0.0", Vendor: "vst3go", Category: "Fx"}
}

func (fixture) CreateProcessor() plugin.Processor {
	parameters := param.NewRegistry()
	if err := parameters.Add(param.New(0, "Gain").Range(0, 1).Default(0.5).Build()); err != nil {
		panic(err)
	}
	return &processor{parameters: parameters, buses: bus.Stereo()}
}

func init() {
	if err := plugin.RegisterClasses(fixture{}); err != nil {
		panic(err)
	}
}

func main() {}
