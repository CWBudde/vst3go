//go:build plugin

package vst2

import (
	binding "github.com/cwbudde/vst2"
	"github.com/cwbudde/vst3go/pkg/framework/bus"
	"github.com/cwbudde/vst3go/pkg/midi"
	"github.com/cwbudde/vst3go/pkg/plugin"
)

func (e *effect) setupMIDI(layout *bus.Configuration, d *binding.Dispatcher) {
	in := layout.GetBusCount(bus.MediaTypeEvent, bus.DirectionInput) > 0
	out := layout.GetBusCount(bus.MediaTypeEvent, bus.DirectionOutput) > 0
	if in {
		e.pending = make([]midi.Event, 0, 256)
		e.mapper, _ = e.proc.(plugin.MIDIControllerMapper)
		d.ProcessEventsFunc = e.receive
	}
	if out && e.host.ProcessEvents != nil {
		e.output = binding.NewMIDIBuffer(256)
		e.events = make([]midi.Event, 0, 256)
	}
	d.CanDoFunc = func(s binding.PluginCanDoString) binding.CanDoResponse {
		switch s {
		case binding.PluginCanReceiveEvents, binding.PluginCanReceiveMIDIEvent:
			if in {
				return binding.YesCanDo
			}
		case binding.PluginCanSendEvents, binding.PluginCanSendMIDIEvent:
			if out {
				return binding.YesCanDo
			}
		}
		return binding.MaybeCanDo
	}
}

func (e *effect) receive(list *binding.EventsPtr) {
	if list == nil {
		return
	}
	for i := range list.NumEvents() {
		msg, ok := list.Event(i).(*binding.MIDIEvent)
		if !ok {
			continue
		}
		status := msg.Data[0]
		if status < 0x80 || status >= 0xf0 {
			continue
		}
		ev := midi.Event{Type: midi.EventType(status>>4 - 8), Channel: status & 15, Data1: msg.Data[1] & 127, Data2: msg.Data[2] & 127, Offset: max(0, msg.DeltaFrames)}
		if ev.Type == midi.EventTypeNoteOn && ev.Data2 == 0 {
			ev.Type = midi.EventTypeNoteOff
		}
		if ev.Type == midi.EventTypePitchBend {
			ev.Bend = int16(ev.Data1) + int16(ev.Data2)*128 - 8192
		}
		e.pending = append(e.pending, ev)
	}
}

// VST3 controller assignments become parameter writes at the event offset.
// Split before the next controller so earlier audio sees the old value.
func (e *effect) inputEvents(start, end int) int {
	if e.mapper != nil {
		for _, ev := range e.pending {
			if ev.Type != midi.EventTypeControlChange || int(ev.Offset) < start || int(ev.Offset) >= end {
				continue
			}
			id, ok := e.mapper.MIDIControllerAssignment(0, int16(ev.Channel), int16(ev.Data1))
			if !ok {
				continue
			}
			if int(ev.Offset) > start {
				end = int(ev.Offset)
				continue
			}
			if p := e.proc.GetParameters().Get(id); p != nil {
				p.SetNormalized(float64(ev.Data2) / 127)
				if a, ok := e.proc.(plugin.AutomationParameterProcessor); ok {
					a.AutomationParameterChanged(id, p.GetNormalized())
				}
			}
		}
	}
	for _, ev := range e.pending {
		if int(ev.Offset) >= start && int(ev.Offset) < end {
			e.ctx.AddInputEvent(ev.ShiftOffset(-int32(start)))
		}
	}
	return end
}

func (e *effect) sendEvents(start int) {
	e.events = e.ctx.AppendOutputEvents(e.events[:0])
	for _, ev := range e.events {
		if ev.Type > midi.EventTypePitchBend {
			continue
		}
		data := [3]byte{0x80 + byte(ev.Type)<<4 | ev.Channel, ev.Data1, ev.Data2}
		if ev.Type == midi.EventTypePitchBend {
			bend := int(ev.Bend) + 8192
			data[1], data[2] = byte(bend&127), byte(bend>>7)
		}
		offset := int32(start) + ev.Offset
		if !e.output.Append(offset, data) {
			e.output.Flush(e.host.ProcessEvents)
			e.output.Append(offset, data)
		}
	}
	e.output.Flush(e.host.ProcessEvents)
}
