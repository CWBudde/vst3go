//go:build cgo && (amd64 || arm64) && (linux || windows || darwin)

package hosting

import (
	"errors"

	"github.com/cwbudde/vst3go/pkg/framework/process"
	"github.com/cwbudde/vst3go/pkg/vst3"
)

var (
	errAutomationCapacity = errors.New("VST3 parameter changes exceed the prepared block capacity")
	errAutomationValue    = errors.New("invalid VST3 parameter ID, normalized value, or sample offset")
	errAutomationOrder    = errors.New("VST3 parameter changes for an ID must be in sample order")
)

type parameterRange struct {
	id         uint32
	reserved   int
	lastOffset int
	start      int
	length     int
}

type parameterInput struct {
	native   *vst3.HostedParameterChanges
	byID     map[uint32]*parameterRange
	active   []*parameterRange
	capacity int
}

func makeParameterInput(parameters []vst3.ParameterInfo, maxFrames int) (parameterInput, error) {
	if len(parameters) == 0 {
		return parameterInput{}, nil
	}
	// Accommodate a burst of edits in a short block, including setting every
	// mirrored parameter of a typical child when playback starts.
	capacity := min(max(maxFrames, len(parameters), 128), 16384)
	native := vst3.NewHostedParameterChanges(len(parameters), capacity)
	if native == nil {
		return parameterInput{}, errors.New("allocate VST3 parameter queues")
	}
	input := parameterInput{
		native: native, capacity: capacity,
		byID:   make(map[uint32]*parameterRange, len(parameters)),
		active: make([]*parameterRange, 0, len(parameters)),
	}
	for _, param := range parameters {
		input.byID[param.ID] = &parameterRange{id: param.ID}
	}
	return input, nil
}

func (input *parameterInput) load(changes []process.ParameterChange, frames int) error {
	for _, queue := range input.active {
		queue.reserved, queue.length = 0, 0
	}
	input.active = input.active[:0]
	if len(changes) > input.capacity {
		return errAutomationCapacity
	}

	// Reserve one consecutive range per parameter, then fill it in sample
	// order without sorting the caller's slice or allocating on the callback.
	for _, change := range changes {
		queue := input.byID[change.ParamID]
		if queue == nil || !validNormalized(change.Value) ||
			change.SampleOffset < 0 || change.SampleOffset >= frames {
			return errAutomationValue
		}
		if queue.reserved == 0 {
			input.active = append(input.active, queue)
		} else if change.SampleOffset < queue.lastOffset {
			return errAutomationOrder
		}
		queue.reserved++
		queue.lastOffset = change.SampleOffset
	}
	start := 0
	for _, queue := range input.active {
		queue.start = start
		start += queue.reserved
	}
	for _, change := range changes {
		queue := input.byID[change.ParamID]
		if queue.length == 0 || queue.lastOffset != change.SampleOffset {
			queue.length++
			queue.lastOffset = change.SampleOffset
		}
		input.native.PutPoint(queue.start+queue.length-1, int32(change.SampleOffset), change.Value)
	}
	for index, queue := range input.active {
		input.native.PutQueue(index, queue.id, queue.start, queue.length)
	}
	input.native.SetQueueCount(len(input.active))
	return nil
}
