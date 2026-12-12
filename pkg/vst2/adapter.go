//go:build plugin

// Package vst2 exposes one stereo effect with fixed latency through the VST2 plugin ABI.
// It supports host controls, normalized parameters and state chunks. The host
// must suspend processing before changing the sample rate or block size.
package vst2

import (
	"bytes"
	"math"

	binding "github.com/cwbudde/vst2"
	"github.com/cwbudde/vst3go/pkg/framework/bus"
	"github.com/cwbudde/vst3go/pkg/framework/param"
	"github.com/cwbudde/vst3go/pkg/framework/process"
	"github.com/cwbudde/vst3go/pkg/framework/state"
	"github.com/cwbudde/vst3go/pkg/plugin"
)

// Register installs the single class exported by VSTPluginMain. Call once
// from init. The four-byte identifier and parameter order must remain stable.
func Register(class plugin.Plugin, id [4]byte, version int32) {
	if binding.PluginAllocator != nil {
		panic("vst2: only one class per library")
	}
	info := class.GetInfo()
	binding.PluginAllocator = func(binding.Host) (binding.Plugin, binding.Dispatcher) {
		proc := class.CreateProcessor()
		layout := proc.GetBuses()
		if layout.GetBusCount(bus.MediaTypeAudio, bus.DirectionInput) != 1 ||
			layout.GetBusCount(bus.MediaTypeAudio, bus.DirectionOutput) != 1 ||
			layout.GetActiveInputChannelCount() != 2 || layout.GetActiveOutputChannelCount() != 2 ||
			layout.GetBusCount(bus.MediaTypeEvent, bus.DirectionInput) != 0 ||
			layout.GetBusCount(bus.MediaTypeEvent, bus.DirectionOutput) != 0 {
			panic("vst2: expected a stereo audio effect")
		}
		e := &effect{proc: proc, rate: 48000, size: 1024}
		params := proc.GetParameters()
		manager := state.NewManager(params)
		if custom, ok := proc.(plugin.StatefulProcessor); ok {
			manager.SetCustomSaveFunc(custom.SaveCustomState)
			manager.SetCustomLoadFunc(custom.LoadCustomState)
		}
		p := binding.Plugin{UniqueID: id, Version: version, Name: info.Name, Vendor: info.Vendor,
			Category: binding.PluginCategoryEffect, InputChannels: 2, OutputChannels: 2,
			LatencySamples: proc.GetLatencySamples(), TailSamples: proc.GetTailSamples(),
			ProcessFloatFunc: e.process}
		for _, v := range params.All() {
			if v.Flags&param.IsHidden == 0 {
				p.Parameters = append(p.Parameters, parameter(v, proc))
			}
		}
		return p, binding.Dispatcher{
			SetSampleRateFunc: func(rate float64) { e.rate = rate },
			SetBufferSizeFunc: func(n int) { e.size = n },
			SetActiveFunc:     e.activate,
			CloseFunc:         func() { e.activate(false) },
			GetChunkFunc: func(bool) []byte {
				var b bytes.Buffer
				if manager.Save(&b) != nil {
					return nil
				}
				return b.Bytes()
			},
			SetChunkFunc: func(data []byte, _ bool) { _ = manager.Load(bytes.NewReader(data)) },
		}
	}
}

func parameter(v *param.Parameter, proc plugin.Processor) *binding.Parameter {
	return &binding.Parameter{
		Name: v.Name, Unit: v.Unit, NotAutomated: v.Flags&param.CanAutomate == 0,
		ReadNormalized: func() float32 { return float32(v.GetNormalized()) },
		WriteNormalized: func(value float32) {
			n := float64(value)
			if v.Flags&param.IsReadOnly != 0 || math.IsNaN(n) || math.IsInf(n, 0) {
				return
			}
			v.SetNormalized(n)
			if a, ok := proc.(plugin.AutomationParameterProcessor); ok {
				a.AutomationParameterChanged(v.ID, v.GetNormalized())
			}
		},
		GetValueLabelFunc: func(n float32) string { return v.FormatValue(float64(n)) },
	}
}

type effect struct {
	proc  plugin.Processor
	rate  float64
	size  int
	block int
	ctx   *process.Context
}

func (e *effect) activate(active bool) {
	if e.ctx != nil {
		e.ctx = nil
		_ = e.proc.SetActive(false)
	}
	if !active || !(e.rate > 0 && e.rate <= math.MaxFloat32) || e.size <= 0 || e.size > 1<<20 {
		return
	}
	if e.proc.Initialize(e.rate, int32(e.size)) != nil || e.proc.SetActive(true) != nil {
		return
	}
	ctx := process.NewContext(e.size, e.proc.GetParameters())
	ctx.SampleRate = e.rate
	ctx.Input, ctx.Output = make([][]float32, 2), make([][]float32, 2)
	e.block = e.size
	e.ctx = ctx
}

func (e *effect) process(in, out binding.FloatBuffer) {
	ctx := e.ctx
	if ctx == nil || in.Frames != out.Frames {
		for ch := range 2 {
			clear(out.Channel(ch))
		}
		return
	}
	for start := 0; start < in.Frames; {
		end := min(start+e.block, in.Frames)
		for ch := range 2 {
			ctx.Input[ch] = in.Channel(ch)[start:end:end]
			ctx.Output[ch] = out.Channel(ch)[start:end:end]
		}
		ctx.SetNumSamples(end - start)
		e.proc.ProcessAudio(ctx)
		start = end
	}
	clear(ctx.Input)
	clear(ctx.Output)
}
