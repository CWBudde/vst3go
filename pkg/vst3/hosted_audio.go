package vst3

/*
#include "../../include/vst3/vst3_c_api.h"
#include <stdlib.h>
#include <string.h>

typedef struct {
	Steinberg_int32 offset;
	Steinberg_Vst_ParamValue value;
} HostedPoint;

typedef struct {
	struct Steinberg_Vst_IParamValueQueue iface;
	Steinberg_Vst_ParamID id;
	Steinberg_int32 count;
	HostedPoint* points;
} HostedQueue;

typedef struct {
	struct Steinberg_Vst_IParameterChanges iface;
	Steinberg_int32 count;
	HostedQueue* queues;
	HostedPoint* points;
} HostedChanges;

static Steinberg_tresult hosted_query(
	void* self, const Steinberg_TUID iid, const Steinberg_TUID supported, void** object) {
	*object = NULL;
	if (memcmp(iid, supported, sizeof(Steinberg_TUID)) != 0 &&
	    memcmp(iid, Steinberg_FUnknown_iid, sizeof(Steinberg_TUID)) != 0) {
		return Steinberg_kNoInterface;
	}
	*object = self;
	return Steinberg_kResultOk;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE hosted_queue_query(void* self, const Steinberg_TUID iid, void** object) {
	return hosted_query(self, iid, Steinberg_Vst_IParamValueQueue_iid, object);
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE hosted_changes_query(void* self, const Steinberg_TUID iid, void** object) {
	return hosted_query(self, iid, Steinberg_Vst_IParameterChanges_iid, object);
}

static Steinberg_uint32 SMTG_STDMETHODCALLTYPE hosted_borrow(void* self) {
	(void)self;
	return 1;
}

static Steinberg_Vst_ParamID SMTG_STDMETHODCALLTYPE hosted_queue_id(void* self) {
	return ((HostedQueue*)self)->id;
}

static Steinberg_int32 SMTG_STDMETHODCALLTYPE hosted_point_count(void* self) {
	return ((HostedQueue*)self)->count;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE hosted_get_point(
	void* self, Steinberg_int32 index, Steinberg_int32* offset, Steinberg_Vst_ParamValue* value) {
	HostedQueue* queue = self;
	if (index < 0 || index >= queue->count || !offset || !value) return Steinberg_kInvalidArgument;
	*offset = queue->points[index].offset;
	*value = queue->points[index].value;
	return Steinberg_kResultOk;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE hosted_reject_point(
	void* self, Steinberg_int32 offset, Steinberg_Vst_ParamValue value, Steinberg_int32* index) {
	(void)self;
	(void)offset;
	(void)value;
	if (index) *index = -1;
	return Steinberg_kResultFalse;
}

static struct Steinberg_Vst_IParamValueQueueVtbl hosted_queue_vtable = {
	.queryInterface = hosted_queue_query,
	.addRef = hosted_borrow,
	.release = hosted_borrow,
	.getParameterId = hosted_queue_id,
	.getPointCount = hosted_point_count,
	.getPoint = hosted_get_point,
	.addPoint = hosted_reject_point,
};

static Steinberg_int32 SMTG_STDMETHODCALLTYPE hosted_queue_count(void* self) {
	return ((HostedChanges*)self)->count;
}

static struct Steinberg_Vst_IParamValueQueue* SMTG_STDMETHODCALLTYPE hosted_get_queue(void* self, Steinberg_int32 index) {
	HostedChanges* changes = self;
	if (index < 0 || index >= changes->count) return NULL;
	return &changes->queues[index].iface;
}

static struct Steinberg_Vst_IParamValueQueue* SMTG_STDMETHODCALLTYPE hosted_reject_queue(
	void* self, const Steinberg_Vst_ParamID* id, Steinberg_int32* index) {
	(void)self;
	(void)id;
	if (index) *index = -1;
	return NULL;
}

static struct Steinberg_Vst_IParameterChangesVtbl hosted_changes_vtable = {
	.queryInterface = hosted_changes_query,
	.addRef = hosted_borrow,
	.release = hosted_borrow,
	.getParameterCount = hosted_queue_count,
	.getParameterData = hosted_get_queue,
	.addParameterData = hosted_reject_queue,
};

static void free_hosted_changes(HostedChanges* changes) {
	free(changes->queues);
	free(changes->points);
	free(changes);
}

static HostedChanges* create_hosted_changes(size_t queues, size_t points) {
	HostedChanges* changes = calloc(1, sizeof(*changes));
	if (!changes) return NULL;
	changes->queues = calloc(queues, sizeof(*changes->queues));
	changes->points = calloc(points, sizeof(*changes->points));
	if (!changes->queues || !changes->points) {
		free_hosted_changes(changes);
		return NULL;
	}
	changes->iface.lpVtbl = &hosted_changes_vtable;
	for (size_t i = 0; i < queues; i++) {
		changes->queues[i].iface.lpVtbl = &hosted_queue_vtable;
	}
	return changes;
}

typedef struct {
	Steinberg_tresult status;
	Steinberg_uint64 silence;
} HostedAudioResult;

static HostedAudioResult process_hosted_audio(
	struct Steinberg_Vst_IAudioProcessor* processor, Steinberg_int32 frames, Steinberg_int32 channels,
	void* input_l, void* input_r, void* detector, Steinberg_int32 aux, void* output_l, void* output_r, HostedChanges* changes,
	Steinberg_int32 mode, Steinberg_int32 size) {
	float* input32[2] = {input_l, input_r};
	float* output32[2] = {output_l, output_r};
	double* input64[2] = {input_l, input_r};
	double* output64[2] = {output_l, output_r};
	float* key32[2] = {detector, detector};
	double* key64[2] = {detector, detector};
	struct Steinberg_Vst_AudioBusBuffers input[2] = {{.numChannels = channels},{.numChannels = aux}};
	struct Steinberg_Vst_AudioBusBuffers output = {.numChannels = channels};
	if (size == Steinberg_Vst_SymbolicSampleSizes_kSample64) {
		input[0].Steinberg_Vst_AudioBusBuffers_channelBuffers64 = input64;
		input[1].Steinberg_Vst_AudioBusBuffers_channelBuffers64 = key64;
		output.Steinberg_Vst_AudioBusBuffers_channelBuffers64 = output64;
	} else {
		input[0].Steinberg_Vst_AudioBusBuffers_channelBuffers32 = input32;
		input[1].Steinberg_Vst_AudioBusBuffers_channelBuffers32 = key32;
		output.Steinberg_Vst_AudioBusBuffers_channelBuffers32 = output32;
	}
	struct Steinberg_Vst_ProcessData process = {
		.processMode = mode,
		.symbolicSampleSize = size,
		.numSamples = frames,
		.numInputs = aux ? 2 : 1,
		.numOutputs = 1,
		.inputs = input,
		.outputs = &output,
		.inputParameterChanges = changes ? &changes->iface : NULL,
	};

	Steinberg_tresult result = processor->lpVtbl->process(processor, &process);
	return (HostedAudioResult){.status = result, .silence = output.silenceFlags};
}
*/
import "C"

import (
	"math"
	"unsafe"
)

// HostedParameterChanges owns reusable native input queues for one processor.
// Prepare them before processing and close them after the processor stops.
// The buffer must not be copied.
type HostedParameterChanges struct {
	native *C.HostedChanges
	queues []C.HostedQueue
	points []C.HostedPoint
}

// NewHostedParameterChanges reserves storage for the supplied queue and point
// capacities. It returns nil on allocation failure or invalid capacity.
func NewHostedParameterChanges(queues, points int) *HostedParameterChanges {
	if queues < 1 || points < 1 || queues > math.MaxInt32 || points > math.MaxInt32 {
		return nil
	}
	native := C.create_hosted_changes(C.size_t(queues), C.size_t(points))
	if native == nil {
		return nil
	}
	return &HostedParameterChanges{
		native: native,
		queues: unsafe.Slice(native.queues, queues),
		points: unsafe.Slice(native.points, points),
	}
}

// Close releases the native queues. Calling Close on a nil or closed buffer
// is safe.
func (p *HostedParameterChanges) Close() {
	if p == nil || p.native == nil {
		return
	}
	C.free_hosted_changes(p.native)
	*p = HostedParameterChanges{}
}

// PutPoint fills one slot in the native point array.
func (p *HostedParameterChanges) PutPoint(index int, offset int32, value float64) {
	p.points[index] = C.HostedPoint{offset: C.Steinberg_int32(offset), value: C.Steinberg_Vst_ParamValue(value)}
}

// PutQueue fills one queue with a nonempty contiguous range of points.
func (p *HostedParameterChanges) PutQueue(index int, id uint32, start, count int) {
	points := p.points[start : start+count]
	queue := &p.queues[index]
	queue.id = C.Steinberg_Vst_ParamID(id)
	queue.count = C.Steinberg_int32(len(points))
	queue.points = &points[0]
}

// SetQueueCount exposes the first count queues to the child.
func (p *HostedParameterChanges) SetQueueCount(count int) {
	p.native.count = C.Steinberg_int32(len(p.queues[:count]))
}

// ProcessHostedFloat32 runs the child with one matching mono or stereo bus.
// The caller supplies one or two correctly sized planar buffers in each
// direction. The final result is the raw VST3 tresult.
func ProcessHostedFloat32(processor unsafe.Pointer, frames int, input, output [][]float32, changes *HostedParameterChanges) (silence uint64, result int32) {
	return ProcessHostedAudio(processor, frames, input, output, changes, false)
}

// ProcessHostedAudio renders a mono or stereo block at the supplied sample
// precision. The processor, process mode, and buffer shape must correspond
// to the active setup. As with ProcessHostedFloat32, validate buffers first.
func ProcessHostedAudio[T float32 | float64](processor unsafe.Pointer, frames int, input, output [][]T, changes *HostedParameterChanges, offline bool) (silence uint64, result int32) {
	return ProcessHostedBuses(processor, frames, input, output, changes, offline, 0)
}

// ProcessHostedBuses accepts validated planar buffers. For auxiliary widths
// 1 or 2 the final input carries the common detector signal.
func ProcessHostedBuses[T float32 | float64](processor unsafe.Pointer, frames int, input, output [][]T, changes *HostedParameterChanges, offline bool, auxiliary int) (silence uint64, result int32) {
	var mode C.Steinberg_int32 = C.Steinberg_Vst_ProcessModes_kRealtime
	if offline {
		mode = C.Steinberg_Vst_ProcessModes_kOffline
	}
	var size C.Steinberg_int32 = C.Steinberg_Vst_SymbolicSampleSizes_kSample32
	if unsafe.Sizeof(T(0)) == 8 {
		size = C.Steinberg_Vst_SymbolicSampleSizes_kSample64
	}
	var native *C.HostedChanges
	if changes != nil {
		native = changes.native
	}
	var rightIn, rightOut, detector unsafe.Pointer
	if auxiliary != 0 {
		detector = unsafe.Pointer(&input[len(output)][0])
	}
	if len(output) == 2 {
		rightIn, rightOut = unsafe.Pointer(&input[1][0]), unsafe.Pointer(&output[1][0])
	}
	rendered := C.process_hosted_audio(
		(*C.struct_Steinberg_Vst_IAudioProcessor)(processor), C.Steinberg_int32(frames), C.Steinberg_int32(len(output)),
		unsafe.Pointer(&input[0][0]), rightIn, detector, C.Steinberg_int32(auxiliary), unsafe.Pointer(&output[0][0]), rightOut, native, mode, size,
	)
	return uint64(rendered.silence), int32(rendered.status)
}
