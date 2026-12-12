//go:build plugin

package vst2

import (
	"testing"

	binding "github.com/cwbudde/vst2"
	"github.com/cwbudde/vst3go/pkg/framework/bus"
	"github.com/cwbudde/vst3go/pkg/framework/param"
	fw "github.com/cwbudde/vst3go/pkg/framework/plugin"
	"github.com/cwbudde/vst3go/pkg/framework/process"
	_ "github.com/cwbudde/vst3go/pkg/plugin/cbridge"
)

type testProcessor struct {
	*fw.SimpleProcessor
	delay      int32
	terminated bool
}

func (p *testProcessor) GetLatencySamples() int32                       { return p.delay }
func (p *testProcessor) ControllerParameterChanged(_ uint32, n float64) { p.delay = int32(n * 128) }
func (*testProcessor) MIDIControllerAssignment(_ int32, _ int16, cc int16) (uint32, bool) {
	return 0, cc == 70
}
func (p *testProcessor) Terminate() error { p.terminated = true; return nil }

func TestSidechainAndMIDI(t *testing.T) {
	layout := bus.NewBuilder().WithStereoInput("Input").WithAuxInput("Key", 1).WithStereoOutput("Output").WithEventInput("In").WithEventOutput("Out").MustBuild()
	gain := param.New(0, "Gain").Build()
	delay := param.New(1, "Delay").RemoveFlags(param.CanAutomate).Build()
	proc := &testProcessor{SimpleProcessor: fw.NewSimpleProcessor(layout, func(ctx *process.Context) {
		key := ctx.Buses.GetInputBus(1)[0]
		for i, v := range key {
			ctx.Output[0][i] = v * float32(gain.GetNormalized())
		}
		for _, ev := range ctx.GetAllInputEvents() {
			ctx.AddOutputEvent(ev)
		}
	})}
	if err := proc.GetParameters().Add(gain, delay); err != nil {
		t.Fatal(err)
	}
	var got []binding.MIDIEvent
	var latency int32
	var changed int
	host := binding.Host{
		ProcessEvents: func(list *binding.EventsPtr) {
			for i := range list.NumEvents() {
				got = append(got, *list.Event(i).(*binding.MIDIEvent))
			}
		},
		SetInitialDelay: func(n int32) { latency = n },
		IOChanged:       func() bool { changed++; return true },
	}
	e := effect{proc: proc, host: host, inputs: channels(layout, bus.DirectionInput), outputs: channels(layout, bus.DirectionOutput), rate: 48000, size: 4}
	var d binding.Dispatcher
	e.setupMIDI(layout, &d)
	e.activate(true)
	e.parameter(delay).SetValue(0.5)
	if latency != 64 || changed != 1 {
		t.Fatalf("delay %d, %d updates", latency, changed)
	}
	in, out := binding.NewFloatBuffer(3, 10), binding.NewFloatBuffer(2, 10)
	defer in.Free()
	defer out.Free()
	for i := range in.Channel(2) {
		in.Channel(2)[i] = 1
	}
	events := binding.NewMIDIBuffer(2)
	defer events.Free()
	events.Append(5, [3]byte{0xb1, 70, 127})
	events.Append(9, [3]byte{0x92, 64, 100})
	events.Flush(d.ProcessEventsFunc)
	e.process(in, out)
	for i, v := range out.Channel(0) {
		if (i < 5 && v != 0) || (i >= 5 && v != 1) {
			t.Fatalf("sample %d: %g", i, v)
		}
	}
	e.process(in, out)
	if len(got) != 2 || got[0].DeltaFrames != 5 || got[1].DeltaFrames != 9 || got[1].Data != [3]byte{0x92, 64, 100} {
		t.Fatalf("events %+v", got)
	}
	e.close()
	if !proc.terminated {
		t.Fatal("processor not terminated")
	}
}
