#include "../../include/vst3/vst3_c_api.h"
#include <stddef.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    Steinberg_Vst_ParamID id;
    double value;
} Edit;

typedef struct {
    Steinberg_IPlugFrame frame;
    Steinberg_Vst_IComponentHandler handler;
    Steinberg_IPlugView *view;
    Steinberg_Vst_IEditController *controller;
    int attached, handler_set, frame_set, width, height;
    Edit *edits;
    size_t count, capacity;
} Editor;

#define OWNER(ptr,member) ((Editor *)((char *)(ptr) - offsetof(Editor,member)))
#define MATCH(iid,expected) (memcmp(iid,expected,sizeof(Steinberg_TUID)) == 0)

static Steinberg_uint32 borrow(void *self) { return 1; }
#include "editor_handler.h"
static Steinberg_tresult query_frame(void *self, const Steinberg_TUID iid, void **out) {
    *out = NULL;
    if (MATCH(iid,Steinberg_FUnknown_iid) || MATCH(iid,Steinberg_IPlugFrame_iid))
        *out = self;
    return *out ? Steinberg_kResultOk : Steinberg_kNoInterface;
}
static Steinberg_tresult resize_view(void *self, Steinberg_IPlugView *view, struct Steinberg_ViewRect *rect) {
    Editor *e = OWNER(self,frame);
    if (!view || view != e->view || !rect || !valid_rect(rect)) return Steinberg_kInvalidArgument;
    e->width = rect->right - rect->left;
    e->height = rect->bottom - rect->top;
    return view->lpVtbl->onSize(view,rect);
}

static Steinberg_IPlugFrameVtbl frame_vt = {query_frame,borrow,borrow,resize_view};

static const char *attach_nsview(Editor *e, void *controller, void *parent) {
    Steinberg_Vst_IEditController *c = controller;
    e->controller = c;
    e->frame.lpVtbl = &frame_vt;
    e->handler.lpVtbl = &handler_vt;
    if (!c->lpVtbl->createView) return "no editor";
    if (c->lpVtbl->setComponentHandler && !c->lpVtbl->setComponentHandler(c,&e->handler)) e->handler_set = 1;
    Steinberg_IPlugView *v = e->view = c->lpVtbl->createView(c, Steinberg_Vst_ViewType_kEditor);
    if (!v) return "no editor";
    const char *platform = Steinberg_kPlatformTypeNSView;
    if (v->lpVtbl->isPlatformTypeSupported(v,platform)) return "editor does not support NSView";
    struct Steinberg_ViewRect rect;
    if (v->lpVtbl->getSize(v,&rect) || !valid_rect(&rect)) return "invalid initial size";
    e->width = rect.right-rect.left;
    e->height = rect.bottom-rect.top;
    if (v->lpVtbl->setFrame(v,&e->frame)) return "setFrame failed";
    e->frame_set = 1;
    if (v->lpVtbl->attached(v,parent,platform)) return "attachment failed";
    e->attached = 1;
    return NULL;
}

static int detach_nsview(Editor *e) {
    Steinberg_IPlugView *v = e->view;
    int result = e->attached ? v->lpVtbl->removed(v) : 0;
    if (e->frame_set) v->lpVtbl->setFrame(v,NULL);
    if (v) v->lpVtbl->release(v);
    if (e->handler_set) e->controller->lpVtbl->setComponentHandler(e->controller,NULL);
    free(e->edits);
    free(e);
    return result;
}
