/* A mono VST3 with separate processor and editor state. */
#include <vst3/vst3_c_api.h>
#include <stdbool.h>
#include <string.h>

static const Steinberg_TUID audio_cid = SMTG_INLINE_UID(0x43000381, 0xD3214965, 0xAA8A4081, 0x44AA1100);
static const Steinberg_TUID editor_cid = SMTG_INLINE_UID(0x43000382, 0xD3214965, 0xAA8A4081, 0x44AA1100);
static struct Steinberg_Vst_IAudioProcessor processor;
static struct Steinberg_Vst_IComponent component;
static struct Steinberg_Vst_IEditController controller;
static unsigned char component_state, controller_state;
static double bias;
static bool active;

static Steinberg_uint32 SMTG_STDMETHODCALLTYPE ref(void* self) {
    (void)self;
    return 1;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE query(void* self, const Steinberg_TUID iid, void** out) {
    if (self == &component && !memcmp(iid, Steinberg_Vst_IAudioProcessor_iid, sizeof(Steinberg_TUID))) {
        *out = &processor;
        return Steinberg_kResultOk;
    }
    *out = NULL;
    return Steinberg_kNoInterface;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE initialize(void* self, struct Steinberg_FUnknown* context) {
    (void)self;
    return context ? Steinberg_kResultOk : Steinberg_kInvalidArgument;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE terminate(void* self) {
    (void)self;
    return active ? Steinberg_kResultFalse : Steinberg_kResultOk;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE get_controller_id(void* self, Steinberg_TUID id) {
    (void)self;
    memcpy(id, editor_cid, sizeof(Steinberg_TUID));
    return Steinberg_kResultOk;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE save_state(void* self, struct Steinberg_IBStream* stream) {
    unsigned char value = self == &component ? component_state : controller_state;
    Steinberg_int32 count = 0;
    return stream->lpVtbl->write(stream, &value, 1, &count) == Steinberg_kResultOk && count == 1
        ? Steinberg_kResultOk : Steinberg_kResultFalse;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE load_state(void* self, struct Steinberg_IBStream* stream) {
    unsigned char* value = self == &component ? &component_state : &controller_state;
    Steinberg_int32 count = 0;
    return stream->lpVtbl->read(stream, value, 1, &count) == Steinberg_kResultOk && count == 1
        ? Steinberg_kResultOk : Steinberg_kResultFalse;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE ignore_component_state(void* self, struct Steinberg_IBStream* stream) {
    (void)self;
    (void)stream;
    return Steinberg_kResultFalse;
}

static Steinberg_int32 SMTG_STDMETHODCALLTYPE parameter_count(void* self) {
    (void)self;
    return 2;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE parameter_info(void* self, Steinberg_int32 index,
                                                               struct Steinberg_Vst_ParameterInfo* info) {
    (void)self;
    if (index < 0 || index > 1) return Steinberg_kInvalidArgument;
    info->id = 71 + index;
    info->title[0] = index == 0 ? 'G' : 'B';
    info->defaultNormalizedValue = index == 0 ? 0.5 : 0;
    return Steinberg_kResultOk;
}

static Steinberg_int32 SMTG_STDMETHODCALLTYPE count_buses(void* self, Steinberg_Vst_MediaType media,
                                                        Steinberg_Vst_BusDirection direction) {
    (void)self;
    (void)direction;
    return media == Steinberg_Vst_MediaTypes_kAudio;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE activate_bus(void* self, Steinberg_Vst_MediaType media,
    Steinberg_Vst_BusDirection direction, Steinberg_int32 index, Steinberg_TBool state) {
    (void)self;
    (void)direction;
    (void)state;
    return media == Steinberg_Vst_MediaTypes_kAudio && index == 0 ? Steinberg_kResultOk : Steinberg_kInvalidArgument;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE activate(void* self, Steinberg_TBool state) {
    (void)self;
    active = state != 0;
    return Steinberg_kResultOk;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE arrange(void* self, Steinberg_Vst_SpeakerArrangement* in,
    Steinberg_int32 input_count, Steinberg_Vst_SpeakerArrangement* out, Steinberg_int32 output_count) {
    (void)self;
    return input_count == 1 && output_count == 1 && *in == Steinberg_Vst_SpeakerArr_kMono &&
        *out == Steinberg_Vst_SpeakerArr_kMono ? Steinberg_kResultOk : Steinberg_kResultFalse;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE sample_size(void* self, Steinberg_int32 format) {
    (void)self;
    return format == Steinberg_Vst_SymbolicSampleSizes_kSample32 ? Steinberg_kResultOk : Steinberg_kResultFalse;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE setup(void* self, struct Steinberg_Vst_ProcessSetup* settings) {
    return sample_size(self, settings->symbolicSampleSize);
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE processing(void* self, Steinberg_TBool state) {
    (void)self;
    (void)state;
    return Steinberg_kNotImplemented;
}

typedef struct {
    struct Steinberg_Vst_IParamValueQueue* queue;
    Steinberg_int32 count, index, offset;
    Steinberg_Vst_ParamValue value;
} Automation;

static Steinberg_tresult read_point(Automation* automation) {
    if (automation->index >= automation->count) {
        automation->offset = -1;
        return Steinberg_kResultOk;
    }
    return automation->queue->lpVtbl->getPoint(automation->queue, automation->index++,
                                               &automation->offset, &automation->value);
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE render(void* self, struct Steinberg_Vst_ProcessData* data) {
    (void)self;
    if (!active || data->numInputs != 1 || data->numOutputs != 1 ||
        data->inputs->numChannels != 1 || data->outputs->numChannels != 1) {
        return Steinberg_kInvalidArgument;
    }
    const float* in = data->inputs->Steinberg_Vst_AudioBusBuffers_channelBuffers32[0];
    float* out = data->outputs->Steinberg_Vst_AudioBusBuffers_channelBuffers32[0];
    Automation automation[2] = {{.offset = -1}, {.offset = -1}};
    struct Steinberg_Vst_IParameterChanges* changes = data->inputParameterChanges;
    if (changes != NULL) {
        Steinberg_int32 count = changes->lpVtbl->getParameterCount(changes);
        for (Steinberg_int32 index = 0; index < count; ++index) {
            struct Steinberg_Vst_IParamValueQueue* queue = changes->lpVtbl->getParameterData(changes, index);
            if (queue == NULL) return Steinberg_kInvalidArgument;
            Steinberg_Vst_ParamID id = queue->lpVtbl->getParameterId(queue);
            if (id < 71 || id > 72) return Steinberg_kInvalidArgument;
            automation[id - 71].queue = queue;
            automation[id - 71].count = queue->lpVtbl->getPointCount(queue);
            if (read_point(&automation[id - 71]) != Steinberg_kResultOk) return Steinberg_kInvalidArgument;
        }
    }
    for (Steinberg_int32 frame = 0; frame < data->numSamples; ++frame) {
        if (automation[0].offset == frame) {
            component_state = (unsigned char)(automation[0].value * 8.0);
            if (read_point(&automation[0]) != Steinberg_kResultOk) return Steinberg_kInvalidArgument;
        }
        if (automation[1].offset == frame) {
            bias = automation[1].value;
            if (read_point(&automation[1]) != Steinberg_kResultOk) return Steinberg_kInvalidArgument;
        }
        out[frame] = ((float)component_state / 8.0f) * in[frame] + (float)bias;
    }
    return Steinberg_kResultOk;
}

static struct Steinberg_Vst_IComponentVtbl component_vtable = {
    .queryInterface = query, .addRef = ref, .release = ref,
    .initialize = initialize, .terminate = terminate, .getControllerClassId = get_controller_id,
    .getBusCount = count_buses, .activateBus = activate_bus, .setActive = activate,
    .getState = save_state, .setState = load_state,
};
static struct Steinberg_Vst_IEditControllerVtbl controller_vtable = {
    .queryInterface = query, .addRef = ref, .release = ref,
    .initialize = initialize, .terminate = terminate, .setComponentState = ignore_component_state,
    .getState = save_state, .setState = load_state,
    .getParameterCount = parameter_count, .getParameterInfo = parameter_info,
};
static struct Steinberg_Vst_IAudioProcessorVtbl processor_vtable = {
    .queryInterface = query, .addRef = ref, .release = ref,
    .setBusArrangements = arrange, .canProcessSampleSize = sample_size,
    .setupProcessing = setup, .setProcessing = processing, .process = render,
};
static struct Steinberg_Vst_IComponent component = { &component_vtable };
static struct Steinberg_Vst_IEditController controller = { &controller_vtable };
static struct Steinberg_Vst_IAudioProcessor processor = { &processor_vtable };

static Steinberg_int32 SMTG_STDMETHODCALLTYPE count_classes(void* self) {
    (void)self;
    return 2;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE get_class(void* self, Steinberg_int32 index, struct Steinberg_PClassInfo* info) {
    (void)self;
    if (index < 0 || index > 1) return Steinberg_kInvalidArgument;
    memcpy(info->cid, index == 0 ? audio_cid : editor_cid, sizeof(info->cid));
    strcpy(info->name, index == 0 ? "Mono state test" : "Mono state test controller");
    strcpy(info->category, index == 0 ? "Audio Module Class" : "Component Controller Class");
    return Steinberg_kResultOk;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE create(void* self, Steinberg_FIDString class_id,
    Steinberg_FIDString iid, void** out) {
    (void)self;
    if (!memcmp(class_id, audio_cid, 16) && !memcmp(iid, Steinberg_Vst_IComponent_iid, 16)) {
        component_state = 4;
        bias = 0;
        *out = &component;
        return Steinberg_kResultOk;
    }
    if (!memcmp(class_id, editor_cid, 16) && !memcmp(iid, Steinberg_Vst_IEditController_iid, 16)) {
        controller_state = 24;
        *out = &controller;
        return Steinberg_kResultOk;
    }
    *out = NULL;
    return Steinberg_kNoInterface;
}

static struct Steinberg_IPluginFactoryVtbl factory_vtable = {
    .queryInterface = query, .addRef = ref, .release = ref,
    .countClasses = count_classes, .getClassInfo = get_class, .createInstance = create,
};
static struct Steinberg_IPluginFactory factory = { &factory_vtable };

#if defined(_WIN32)
#define TEST_EXPORT __declspec(dllexport)
#elif defined(__APPLE__)
bool bundleEntry(void* bundle) { return bundle != NULL; }
bool bundleExit(void) { return true; }
#else
bool ModuleEntry(void* image) { return image != NULL; }
bool ModuleExit(void) { return true; }
#endif

#ifndef TEST_EXPORT
#define TEST_EXPORT
#endif
TEST_EXPORT struct Steinberg_IPluginFactory* GetPluginFactory(void) { return &factory; }
