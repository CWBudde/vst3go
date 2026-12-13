//go:build cgo && (amd64 || arm64) && (linux || windows || darwin)

package hosting

import (
	"errors"
	"math"
	"unsafe"

	"github.com/cwbudde/vst3go/pkg/framework/process"
	"github.com/cwbudde/vst3go/pkg/vst3"
)

const (
	componentBusCount  = 7
	componentBusInfo   = 8
	componentEnableBus = 10
	componentSetActive = 11

	audioSetArrangements = 3
	audioCanProcessSize  = 5
	audioLatency         = 6
	audioSetup           = 7
	audioSetProcessing   = 8
	audioTail            = 10

	audioMedia    = 0
	audioInput    = 0
	audioOutput   = 1
	audioSample32 = 0
	audioSample64 = 1
	offlineMode   = 2
)

var audioProcessorID = platformID(ClassID{0x42, 0x04, 0x3f, 0x99, 0xb7, 0xda, 0x45, 0x3c, 0xa5, 0x69, 0xe7, 0x9d, 0x9a, 0xae, 0xc3, 0x3d})

type nativeProcessSetup struct {
	mode, sampleSize, maxFrames int32
	sampleRate                  float64
}

type childAudio struct {
	auxiliary  int
	processor  *vst3Object
	active     bool
	processing bool
	channels   int
	maxFrames  int
	parameters parameterInput
	precision  int
	offline    bool
}

var (
	errAudioInactive = errors.New("VST3 audio processing is stopped")
	errAudioBuffers  = errors.New("invalid VST3 audio buffer shape")
)

// ConfigureAudio negotiates one matching input and output bus with one or
// two channels. Configure and change activation with processing stopped.
func (c *VST3Child) ConfigureAudio(sampleRate float64, maxFrames, channels int) error {
	return c.configure(sampleRate, maxFrames, channels, 32, false, false)
}

// ConfigureOffline prepares offline mono/stereo processing at the requested
// precision in bits. It rejects unsupported arrangements and sample sizes
// without silently falling back to another configuration.
func (c *VST3Child) ConfigureOffline(sampleRate float64, maxFrames, channels, precision int) error {
	return c.configure(sampleRate, maxFrames, channels, precision, true, false)
}

// ConfigureOfflineSidechain requires a separate auxiliary audio input.
// Append one detector channel after the main channels when processing.
// The detector feeds both channels when the auxiliary bus is stereo.
func (c *VST3Child) ConfigureOfflineSidechain(sampleRate float64, maxFrames, channels, precision int) error {
	return c.configure(sampleRate, maxFrames, channels, precision, true, true)
}

func (c *VST3Child) configure(sampleRate float64, maxFrames, channels, precision int, offline, sidechain bool) error {
	if c.owner == nil {
		return errors.New("VST3 child is closed")
	}
	if !(sampleRate > 0) || math.IsInf(sampleRate, 0) || maxFrames <= 0 ||
		maxFrames > math.MaxInt32 || (channels != 1 && channels != 2) {
		return errors.New("invalid VST3 audio configuration")
	}
	audio := &c.audio
	if audio.active {
		return errors.New("stop VST3 audio before reconfiguring")
	}
	audio.maxFrames = 0
	parameters, err := c.Parameters()
	if err != nil {
		return err
	}
	if audio.processor == nil {
		audio.processor = query(c.component, &audioProcessorID)
		if audio.processor == nil {
			return errors.New("VST3 child has no audio processor")
		}
	}
	processor := audio.processor
	count := method[func(*vst3Object, int32, int32) int32](c.component, componentBusCount)
	inputs, outputs := count(c.component, audioMedia, audioInput), count(c.component, audioMedia, audioOutput)
	aux := 0
	if sidechain {
		if inputs != 2 || outputs != 1 || c.component.vtable[componentBusInfo] == 0 {
			return errors.New("VST3 auxiliary input unavailable: require main and auxiliary inputs and one output")
		}
		type busInfo struct {
			media, direction, channels int32
			name                       [128]uint16
			kind                       int32
			flags                      uint32
		}
		var info busInfo
		get := method[func(*vst3Object, int32, int32, int32, *busInfo) int32](c.component, componentBusInfo)
		if result := get(c.component, audioMedia, audioInput, 1, &info); result != 0 {
			return failedCall("IComponent.getBusInfo (auxiliary)", result)
		}
		if info.kind != 1 || info.media != audioMedia || info.direction != audioInput || (info.channels != 1 && info.channels != 2) {
			return errors.New("VST3 requires a mono or stereo auxiliary audio input at bus 1")
		}
		aux = int(info.channels)
	} else if inputs != 1 || outputs != 1 {
		return errors.New("VST3 child must have one audio bus in each direction")
	}
	canProcess := method[func(*vst3Object, int32) int32](processor, audioCanProcessSize)
	setup := nativeProcessSetup{maxFrames: int32(maxFrames), sampleRate: sampleRate}
	if offline {
		setup.mode = offlineMode
	}
	switch precision {
	case 32:
		setup.sampleSize = audioSample32
	case 64:
		setup.sampleSize = audioSample64
	default:
		return errors.New("VST3 sample precision must be 32 or 64 bits")
	}
	if result := canProcess(processor, setup.sampleSize); result != 0 {
		return failedCall("IAudioProcessor.canProcessSampleSize", result)
	}

	speakers := uint64(3) // kStereo: left and right.
	if channels == 1 {
		speakers = 1 << 19 // kMono: mono, distinct from center.
	}
	in, out := [2]uint64{speakers, 3}, speakers
	if aux == 1 {
		in[1] = 1 << 19
	}
	setBuses := method[func(*vst3Object, *uint64, int32, *uint64, int32) int32](processor, audioSetArrangements)
	if result := setBuses(processor, &in[0], inputs, &out, 1); result != 0 {
		return failedCall("IAudioProcessor.setBusArrangements", result)
	}
	enable := method[func(*vst3Object, int32, int32, int32, uint8) int32](c.component, componentEnableBus)
	if result := enable(c.component, audioMedia, audioInput, 0, 1); result != 0 {
		return failedCall("IComponent.activateBus (input)", result)
	}
	if sidechain {
		if result := enable(c.component, audioMedia, audioInput, 1, 1); result != 0 {
			return failedCall("IComponent.activateBus (auxiliary)", result)
		}
	}
	if result := enable(c.component, audioMedia, audioOutput, 0, 1); result != 0 {
		return failedCall("IComponent.activateBus (output)", result)
	}
	configure := method[func(*vst3Object, *nativeProcessSetup) int32](processor, audioSetup)
	if result := configure(processor, &setup); result != 0 {
		return failedCall("IAudioProcessor.setupProcessing", result)
	}

	queues, err := makeParameterInput(parameters, maxFrames)
	if err != nil {
		return err
	}
	audio.parameters.native.Close()
	audio.parameters = queues
	audio.precision, audio.offline = precision, offline
	audio.auxiliary = aux
	audio.channels, audio.maxFrames = channels, maxFrames
	return nil
}

func (c *VST3Child) StartAudio() error {
	audio := &c.audio
	if c.owner == nil || audio.maxFrames == 0 {
		return errors.New("configure the VST3 child before starting audio")
	}
	if audio.processing {
		return nil
	}
	if !audio.active {
		if err := setAudioFlag(c.component, componentSetActive, 1, "IComponent.setActive", false); err != nil {
			return err
		}
		audio.active = true
	}

	if err := setAudioFlag(audio.processor, audioSetProcessing, 1, "IAudioProcessor.setProcessing", true); err != nil {
		return errors.Join(err, c.StopAudio())
	}
	audio.processing = true
	return nil
}

func (c *VST3Child) StopAudio() error {
	audio := &c.audio
	if audio.processing {
		if err := setAudioFlag(audio.processor, audioSetProcessing, 0, "IAudioProcessor.setProcessing", true); err != nil {
			return err
		}
		audio.processing = false
	}
	if audio.active {
		if err := setAudioFlag(c.component, componentSetActive, 0, "IComponent.setActive", false); err != nil {
			return err
		}
		audio.active = false
	}
	return nil
}

func setAudioFlag(object *vst3Object, index int, enabled uint8, label string, optional bool) error {
	result := method[func(*vst3Object, uint8) int32](object, index)(object, enabled)
	if result != 0 && !(optional && notImplemented(result)) {
		return failedCall(label, result)
	}
	return nil
}

// ProcessAudio renders one block of planar float32 samples. The caller owns
// the buffers and serializes processing with configuration and shutdown.
// Each channel must have the same number of frames.
func (c *VST3Child) ProcessAudio(input, output [][]float32) error {
	return c.ProcessAudioWithParameters(input, output, nil)
}

// ProcessAudioWithParameters renders a block and delivers input automation to
// the audio processor. Offsets are relative to the block and must ascend
// within each parameter ID. At equal offsets the final point takes effect.
// The prepared point capacity is the greatest of the maximum block size,
// the parameter count and 128, capped at 16384.
func (c *VST3Child) ProcessAudioWithParameters(input, output [][]float32, changes []process.ParameterChange) error {
	return processBlock(&c.audio, input, output, changes)
}

// ProcessAudio64WithParameters renders a block after ConfigureOffline with
// 64-bit samples, using the same queue rules as ProcessAudioWithParameters.
func (c *VST3Child) ProcessAudio64WithParameters(input, output [][]float64, changes []process.ParameterChange) error {
	return processBlock(&c.audio, input, output, changes)
}

func processBlock[T float32 | float64](audio *childAudio, input, output [][]T, changes []process.ParameterChange) error {
	if !audio.processing {
		return errAudioInactive
	}
	inputs := audio.channels
	if audio.auxiliary > 0 {
		inputs++
	}
	if int(unsafe.Sizeof(T(0)))*8 != audio.precision || len(input) != inputs || len(output) != audio.channels {
		return errAudioBuffers
	}
	frames := len(input[0])
	if frames == 0 || frames > audio.maxFrames {
		return errAudioBuffers
	}
	for channel := range audio.channels {
		if len(input[channel]) != frames || len(output[channel]) != frames {
			return errAudioBuffers
		}
	}
	if audio.auxiliary > 0 && len(input[audio.channels]) != frames {
		return errAudioBuffers
	}
	var queues *vst3.HostedParameterChanges
	if len(changes) != 0 {
		if err := audio.parameters.load(changes, frames); err != nil {
			return err
		}
		queues = audio.parameters.native
	}
	silence, result := vst3.ProcessHostedBuses(unsafe.Pointer(audio.processor), frames, input, output, queues, audio.offline, audio.auxiliary)

	if result != 0 {
		return failedCall("IAudioProcessor.process", result)
	}
	for channel := range audio.channels {
		if silence&(1<<channel) != 0 {
			clear(output[channel])
		}
	}
	return nil
}

// LatencySamples is the reported processing delay in the child's sample rate.
func (c *VST3Child) LatencySamples() uint32 {
	if c.audio.processor == nil {
		return 0
	}
	processor := c.audio.processor
	return method[func(*vst3Object) uint32](processor, audioLatency)(processor)
}

// TailSamples is the reported decay length in the child's sample rate.
// The VST3 infinite-tail value is math.MaxUint32.
func (c *VST3Child) TailSamples() uint32 {
	if c.audio.processor == nil {
		return 0
	}
	processor := c.audio.processor
	return method[func(*vst3Object) uint32](processor, audioTail)(processor)
}
