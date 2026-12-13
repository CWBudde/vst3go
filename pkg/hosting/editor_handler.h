// Shared control-thread edit collection for native editor frames.
static Steinberg_tresult query_handler(void *self, const Steinberg_TUID iid, void **out) {
    *out = NULL;
    if (MATCH(iid,Steinberg_FUnknown_iid) || MATCH(iid,Steinberg_Vst_IComponentHandler_iid))
        *out = self;
    return *out ? Steinberg_kResultOk : Steinberg_kNoInterface;
}

static Steinberg_tresult gesture(void *self, Steinberg_Vst_ParamID id) { return 0; }
static Steinberg_tresult perform(void *self, Steinberg_Vst_ParamID id, double value) {
    Editor *e = OWNER(self,handler);
    if (!(value >= 0 && value <= 1)) return Steinberg_kInvalidArgument;
    for (size_t i = 0; i < e->count; ++i) {
        if (e->edits[i].id == id) { e->edits[i].value = value; return 0; }
    }
    if (e->count == e->capacity) {
        size_t n = 2*e->capacity + 8;
        Edit *edits = realloc(e->edits, n*sizeof(Edit));
        if (!edits) return Steinberg_kResultFalse;
        e->edits = edits;
        e->capacity = n;
    }
    e->edits[e->count++] = (Edit){id,value};
    return 0;
}
static Steinberg_tresult restart(void *self, Steinberg_int32 flags) {
    // The host reads current latency and controller values on demand.
    return flags & ~(Steinberg_Vst_RestartFlags_kLatencyChanged |
                     Steinberg_Vst_RestartFlags_kParamValuesChanged) ? Steinberg_kResultFalse : 0;
}

static int valid_rect(struct Steinberg_ViewRect *rect) {
    int64_t w = (int64_t)rect->right - rect->left, h = (int64_t)rect->bottom - rect->top;
    return w > 0 && w <= 32767 && h > 0 && h <= 32767;
}
static Steinberg_Vst_IComponentHandlerVtbl handler_vt = {query_handler,borrow,borrow,gesture,perform,gesture,restart};

