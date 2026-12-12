//go:build plugin

// Package vst2 exposes one processor class through the VST2 plugin ABI.
// It supports host controls, normalized parameters and state chunks. The host
// must suspend processing before changing the sample rate or block size.
package vst2

import (
	"bytes"
	"log"
	"math"
	"strings"

	binding "github.com/cwbudde/vst2"
	"github.com/cwbudde/vst3go/pkg/framework/bus"
	"github.com/cwbudde/vst3go/pkg/framework/param"
	"github.com/cwbudde/vst3go/pkg/framework/process"
	"github.com/cwbudde/vst3go/pkg/framework/state"
	"github.com/cwbudde/vst3go/pkg/midi"
	"github.com/cwbudde/vst3go/pkg/plugin"
)

// Register installs the single class exported by VSTPluginMain. Call once
// from init. The four-byte identifier and parameter order must remain stable.
func Register(class plugin.Plugin, id [4]byte, version int32) {
	if binding.PluginAllocator != nil {
		panic("vst2: only one class per library")
	}
	info := class.GetInfo()
	binding.PluginAllocator = func(host binding.Host) (binding.Plugin, binding.Dispatcher) {
		proc := class.CreateProcessor()
		if proc == nil {
			return binding.Plugin{}, binding.Dispatcher{}
		}
		layout := proc.GetBuses()
		inputs, outputs := channels(layout, bus.DirectionInput), channels(layout, bus.DirectionOutput)
		e := &effect{
			proc: proc, host: host, rate: 48000, size: 1024,
			latency: proc.GetLatencySamples(), inputs: inputs, outputs: outputs,
		}
		if l, ok := proc.(plugin.LatencyChangeProcessor); ok {
			l.SetLatencyChangeNotifier(e.updateDelay)
		}
		params := proc.GetParameters()
		manager := state.NewManager(params)
		if custom, ok := proc.(plugin.StatefulProcessor); ok {
			manager.SetCustomSaveFunc(custom.SaveCustomState)
			manager.SetCustomLoadFunc(custom.LoadCustomState)
		}
		p := binding.Plugin{UniqueID: id, Version: version, Name: info.Name, Vendor: info.Vendor,
			Category: binding.PluginCategoryEffect, InputChannels: inputs, OutputChannels: outputs,
			LatencySamples: e.latency, TailSamples: proc.GetTailSamples(),
			ProcessFloatFunc: e.process}
		if strings.HasPrefix(info.Category, "Instrument") {
			p.Category = binding.PluginCategorySynth
			p.Flags |= binding.PluginIsSynth
		}
		for _, v := range params.All() {
			if v.Flags&param.IsHidden == 0 {
				p.Parameters = append(p.Parameters, e.parameter(v))
			}
		}
		d := binding.Dispatcher{
			SetSampleRateFunc: func(rate float64) { e.rate = rate },
			SetBufferSizeFunc: func(n int) { e.size = n },
			SetActiveFunc:     e.activate,
			GetTailSizeFunc:   proc.GetTailSamples,
			CloseFunc:         e.close,
			GetChunkFunc: func(bool) []byte {
				var b bytes.Buffer
				if manager.Save(&b) != nil {
					return nil
				}
				return b.Bytes()
			},
			SetChunkFunc: func(data []byte, _ bool) {
				if manager.Load(bytes.NewReader(data)) == nil {
					e.updateDelay()
				}
			},
		}
		if provider, ok := proc.(plugin.FactoryProgramProvider); ok {
			list := provider.FactoryPrograms()
			options := make([]param.ChoiceOption, len(list.Names))
			for i, name := range list.Names {
				options[i] = param.ChoiceOption{Value: float64(i), Name: name}
			}
			selector := param.Choice(list.ParameterID, "Program", options).Default(float64(list.DefaultIndex)).AddFlags(param.IsProgramChange).Build()
			if err := params.Add(selector); err != nil {
				e.close()
				return binding.Plugin{}, binding.Dispatcher{}
			}
			p.Programs = list.Names
			d.GetProgramFunc = func() int32 { return int32(selector.GetPlain()) }
			d.SetProgramFunc = func(index int32) {
				provider.ApplyFactoryProgram(index)
				selector.SetPlain(float64(index))
				e.updateDelay()
			}
		}
		e.setupMIDI(layout, &d)
		return p, d
	}
}

func (e *effect) parameter(v *param.Parameter) *binding.Parameter {
	name := v.Name
	if len(name) > 7 && v.ShortName != "" && len(v.ShortName) <= 7 {
		name = v.ShortName
	}
	automated := v.Flags&param.CanAutomate != 0 && v.Flags&param.IsReadOnly == 0
	return &binding.Parameter{
		Name: name, Unit: v.Unit, NotAutomated: !automated,
		ReadNormalized: func() float32 { return float32(v.GetNormalized()) },
		WriteNormalized: func(value float32) {
			n := float64(value)
			if v.Flags&param.IsReadOnly != 0 || math.IsNaN(n) || math.IsInf(n, 0) {
				return
			}
			v.SetNormalized(n)
			// Non-automatable controls may rebuild an engine and notify the
			// host. Keep those callbacks off the automation path.
			if !automated {
				if c, ok := e.proc.(plugin.ControllerParameterProcessor); ok {
					c.ControllerParameterChanged(v.ID, v.GetNormalized())
				}
				e.updateDelay()
			} else if a, ok := e.proc.(plugin.AutomationParameterProcessor); ok {
				a.AutomationParameterChanged(v.ID, v.GetNormalized())
			}
		},
		GetValueLabelFunc: func(n float32) string { return v.FormatValue(float64(n)) },
	}
}

type effect struct {
	proc                         plugin.Processor
	host                         binding.Host
	rate                         float64
	size, block, inputs, outputs int
	latency                      int32
	ctx                          *process.Context
	pending, events              []midi.Event
	output                       *binding.MIDIBuffer
	mapper                       plugin.MIDIControllerMapper
}

// Flatten all buses in declaration order. VST2 has no bus activation
// negotiation, so auxiliary inputs follow the main input on additional pins.
func channels(layout *bus.Configuration, dir bus.Direction) int {
	n := 0
	for i := range layout.GetBusCount(bus.MediaTypeAudio, dir) {
		_ = layout.SetBusActive(bus.MediaTypeAudio, dir, i, true)
		n += int(layout.GetBusInfo(bus.MediaTypeAudio, dir, i).ChannelCount)
	}
	return n
}

func buses(layout *bus.Configuration, dir bus.Direction, channels [][]float32) []process.BusBuffers {
	result := make([]process.BusBuffers, layout.GetBusCount(bus.MediaTypeAudio, dir))
	for i := range result {
		info := layout.GetBusInfo(bus.MediaTypeAudio, dir, int32(i))
		n := info.ChannelCount
		result[i] = process.BusBuffers{BusInfo: info, Channels: channels[:n:n]}
		channels = channels[n:]
	}
	return result
}

func (e *effect) updateDelay() {
	delay := e.proc.GetLatencySamples()
	if delay != e.latency && e.host.SetInitialDelay != nil {
		e.latency = delay
		e.host.SetInitialDelay(delay)
		if e.host.IOChanged != nil {
			e.host.IOChanged()
		}
	}
}

func (e *effect) close() {
	e.activate(false)
	if p, ok := e.proc.(plugin.TerminatingProcessor); ok {
		_ = p.Terminate()
	}
	if e.output != nil {
		e.output.Free()
	}
}

func (e *effect) activate(active bool) {
	e.pending = e.pending[:0]
	state, _ := e.proc.(plugin.ProcessingStateProcessor)
	if e.ctx != nil {
		e.ctx = nil
		if state != nil {
			_ = state.SetProcessing(false)
		}
		_ = e.proc.SetActive(false)
	}
	if !active || !(e.rate > 0 && e.rate <= math.MaxFloat32) || e.size <= 0 || e.size > 1<<20 {
		return
	}
	if err := e.proc.Initialize(e.rate, int32(e.size)); err != nil {
		log.Printf("vst2: initialize %T: %v", e.proc, err)
		return
	}
	if err := e.proc.SetActive(true); err != nil {
		log.Printf("vst2: activate %T: %v", e.proc, err)
		return
	}
	if state != nil {
		if err := state.SetProcessing(true); err != nil {
			log.Printf("vst2: start %T: %v", e.proc, err)
			_ = e.proc.SetActive(false)
			return
		}
	}
	ctx := process.NewContext(e.size, e.proc.GetParameters())
	ctx.SampleRate = e.rate
	ctx.Input, ctx.Output = make([][]float32, e.inputs), make([][]float32, e.outputs)
	layout := e.proc.GetBuses()
	ctx.Buses = process.NewMultiBusContext(ctx, layout)
	ctx.Buses.InputBuses = buses(layout, bus.DirectionInput, ctx.Input)
	ctx.Buses.OutputBuses = buses(layout, bus.DirectionOutput, ctx.Output)
	if p, ok := e.proc.(plugin.OutputEventCapacityProvider); ok {
		n := p.OutputEventCapacity(int32(e.size))
		if n > 0 {
			ctx.ReserveOutputEvents(n)
			e.events = make([]midi.Event, 0, n)
		}
	}
	e.block, e.ctx = e.size, ctx
	e.updateDelay()
}

func (e *effect) process(in, out binding.FloatBuffer) {
	ctx := e.ctx
	if ctx == nil || in.Frames != out.Frames {
		for ch := range e.outputs {
			clear(out.Channel(ch))
		}
		e.pending = e.pending[:0]
		return
	}
	for start := 0; start < in.Frames; {
		end := min(start+e.block, in.Frames)
		end = e.inputEvents(start, end)
		for ch := range e.inputs {
			ctx.Input[ch] = in.Channel(ch)[start:end:end]
		}
		for ch := range e.outputs {
			ctx.Output[ch] = out.Channel(ch)[start:end:end]
		}
		ctx.SetNumSamples(end - start)
		e.proc.ProcessAudio(ctx)
		if e.output != nil {
			e.sendEvents(start)
		}
		if e.pending != nil || e.output != nil {
			ctx.ClearAllEvents()
		}
		start = end
	}
	e.pending = e.pending[:0]
	clear(ctx.Input)
	clear(ctx.Output)
}
