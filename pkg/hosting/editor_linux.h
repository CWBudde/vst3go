// Editor state belongs to the control thread, including all callbacks.
#include "../../include/vst3/vst3_c_api.h"
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <poll.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

typedef struct {
    Steinberg_Linux_ITimerHandler *handler;
    uint64_t interval, deadline;
} TimerSlot;

typedef struct {
    Steinberg_Linux_IEventHandler *handler;
    int fd;
} FDSlot;

typedef struct {
    Steinberg_Vst_ParamID id;
    double value;
} Edit;

typedef struct {
    Steinberg_IPlugFrame frame;
    Steinberg_Linux_IRunLoop loop;
    Steinberg_Vst_IComponentHandler handler;
    Steinberg_IPlugView *view;
    Steinberg_Vst_IEditController *controller;
    Display *display;
    Window window;
    Atom protocols, wm_delete;
    int attached, handler_set, frame_set, width, height, resizable;
    TimerSlot timers[64];
    FDSlot fds[64];
    Edit *edits;
    size_t count, capacity;
} Editor;

#define OWNER(ptr,member) ((Editor *)((char *)(ptr) - offsetof(Editor,member)))
#define MATCH(iid,expected) (memcmp(iid,expected,sizeof(Steinberg_TUID)) == 0)
#define LENGTH(a) (sizeof(a)/sizeof((a)[0]))

// Host borrows the callbacks to the view until removed and setFrame(NULL).
static Steinberg_uint32 borrow(void *self) { return 1; }

static Steinberg_tresult query_frame(void *self, const Steinberg_TUID iid, void **out) {
    Editor *e = OWNER(self,frame);
    *out = NULL;
    if (MATCH(iid,Steinberg_FUnknown_iid) || MATCH(iid,Steinberg_IPlugFrame_iid))
        *out = &e->frame;
    if (MATCH(iid,Steinberg_Linux_IRunLoop_iid)) *out = &e->loop;
    return *out ? Steinberg_kResultOk : Steinberg_kNoInterface;
}
static Steinberg_tresult query_loop(void *self, const Steinberg_TUID iid, void **out) {
    return query_frame(&OWNER(self,loop)->frame,iid,out);
}
static Steinberg_tresult query_handler(void *self, const Steinberg_TUID iid, void **out) {
    *out = NULL;
    if (MATCH(iid,Steinberg_FUnknown_iid) || MATCH(iid,Steinberg_Vst_IComponentHandler_iid))
        *out = self;
    return *out ? Steinberg_kResultOk : Steinberg_kNoInterface;
}

static uint64_t now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000 + t.tv_nsec / 1000000;
}
static Steinberg_tresult register_timer(void *self, Steinberg_Linux_ITimerHandler *h, Steinberg_Linux_TimerInterval ms) {
    Editor *e = OWNER(self,loop);
    for (size_t i = 0; i < LENGTH(e->timers); ++i) {
        if (e->timers[i].handler) continue;
        h->lpVtbl->addRef(h);
        e->timers[i] = (TimerSlot){h,ms,now_ms()+ms};
        return 0;
    }
    return Steinberg_kResultFalse;
}
static Steinberg_tresult unregister_timer(void *self, Steinberg_Linux_ITimerHandler *h) {
    Editor *e = OWNER(self,loop);
    for (size_t i = 0; i < LENGTH(e->timers); ++i) {
        if (e->timers[i].handler != h) continue;
        e->timers[i].handler = NULL;
        h->lpVtbl->release(h);
    }
    return 0;
}
static Steinberg_tresult register_fd(void *self, Steinberg_Linux_IEventHandler *h, Steinberg_Linux_FileDescriptor fd) {
    Editor *e = OWNER(self,loop);
    for (size_t i = 0; i < LENGTH(e->fds); ++i) {
        if (e->fds[i].handler) continue;
        h->lpVtbl->addRef(h);
        e->fds[i] = (FDSlot){h,fd};
        return 0;
    }
    return Steinberg_kResultFalse;
}
static Steinberg_tresult unregister_fd(void *self, Steinberg_Linux_IEventHandler *h) {
    Editor *e = OWNER(self,loop);
    for (size_t i = 0; i < LENGTH(e->fds); ++i) {
        if (e->fds[i].handler != h) continue;
        e->fds[i].handler = NULL;
        h->lpVtbl->release(h);
    }
    return 0;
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
static void set_window_size(Editor *e, int w, int h) {
    e->width = w;
    e->height = h;
    if (!e->resizable) {
        XSizeHints hints = {.flags=PMinSize|PMaxSize, .min_width=w, .max_width=w, .min_height=h, .max_height=h};
        XSetWMNormalHints(e->display, e->window, &hints);
    }
    XResizeWindow(e->display,e->window,w,h);
    XFlush(e->display);
}
static Steinberg_tresult resize_view(void *self, Steinberg_IPlugView *view, struct Steinberg_ViewRect *rect) {
    Editor *e = OWNER(self,frame);
    if (view != e->view || !valid_rect(rect)) return Steinberg_kInvalidArgument;
    set_window_size(e,rect->right-rect->left,rect->bottom-rect->top);
    return view->lpVtbl->onSize(view,rect);
}

static Steinberg_IPlugFrameVtbl frame_vt = {query_frame,borrow,borrow,resize_view};
static Steinberg_Linux_IRunLoopVtbl loop_vt = {query_loop,borrow,borrow,register_fd,unregister_fd,register_timer,unregister_timer};
static Steinberg_Vst_IComponentHandlerVtbl handler_vt = {query_handler,borrow,borrow,gesture,perform,gesture,restart};

static const char *open_editor(Editor *e, void *controller, char *title) {
    Steinberg_Vst_IEditController *c = controller;
    e->controller = c;
    e->frame.lpVtbl = &frame_vt;
    e->loop.lpVtbl = &loop_vt;
    e->handler.lpVtbl = &handler_vt;
    if (!c->lpVtbl->createView) return "no editor";
    if (c->lpVtbl->setComponentHandler && !c->lpVtbl->setComponentHandler(c,&e->handler)) e->handler_set = 1;
    Steinberg_IPlugView *v = e->view = c->lpVtbl->createView(c, Steinberg_Vst_ViewType_kEditor);
    if (!v) return "no editor";
    const char *platform = Steinberg_kPlatformTypeX11EmbedWindowID;
    if (v->lpVtbl->isPlatformTypeSupported(v,platform)) return "editor does not support X11";
    struct Steinberg_ViewRect rect;
    if (v->lpVtbl->getSize(v,&rect) || !valid_rect(&rect)) return "invalid initial size";
    e->resizable = v->lpVtbl->canResize(v) == 0;
    Display *d = e->display = XOpenDisplay(NULL);
    if (!d) return "cannot open X display";
    Window w = e->window = XCreateSimpleWindow(d,DefaultRootWindow(d),0,0,1,1,0,0,0);
    XSelectInput(d,w,StructureNotifyMask|FocusChangeMask);
    XStoreName(d,w,title);
    e->protocols = XInternAtom(d,"WM_PROTOCOLS",False);
    e->wm_delete = XInternAtom(d,"WM_DELETE_WINDOW",False);
    XSetWMProtocols(d,w,&e->wm_delete,1);
    set_window_size(e,rect.right-rect.left,rect.bottom-rect.top);
    XSync(d,False);
    if (v->lpVtbl->setFrame(v,&e->frame)) return "setFrame failed";
    e->frame_set = 1;
    if (v->lpVtbl->attached(v,(void *)(uintptr_t)w,platform)) return "attachment failed";
    e->attached = 1;
    XMapRaised(d,w);
    XFlush(d);
    return NULL;
}

static int pump_editor(Editor *e) {
    Steinberg_IPlugView *v = e->view;
    // Process only the current batch. A continuously posting client cannot
    // monopolize the control thread. Check each timer and FD at most once.
    for (int n = 64; n > 0 && XPending(e->display); --n) {
        XEvent ev;
        XNextEvent(e->display,&ev);
        if (ev.type == ClientMessage && ev.xclient.message_type == e->protocols &&
            (Atom)ev.xclient.data.l[0] == e->wm_delete) return 0;
        if (ev.type == MapNotify) {
            XWindowAttributes attr;
            if (XGetWindowAttributes(e->display,e->window,&attr) && attr.map_state == IsViewable)
                XSetInputFocus(e->display,e->window,RevertToParent,CurrentTime);
        }
        if (ev.type == DestroyNotify) { e->window = 0; return 0; }
        if (ev.type == FocusIn || ev.type == FocusOut) v->lpVtbl->onFocus(v,ev.type == FocusIn);
        if (ev.type == ConfigureNotify && (ev.xconfigure.width != e->width || ev.xconfigure.height != e->height)) {
            struct Steinberg_ViewRect rect = {0,0,ev.xconfigure.width,ev.xconfigure.height};
            if (e->resizable && !v->lpVtbl->checkSizeConstraint(v,&rect) && valid_rect(&rect)
                && !v->lpVtbl->onSize(v,&rect)) {
                e->width = rect.right-rect.left;
                e->height = rect.bottom-rect.top;
            }
            if (ev.xconfigure.width != e->width || ev.xconfigure.height != e->height)
                set_window_size(e,e->width,e->height);
        }
    }
    for (size_t i = 0; i < LENGTH(e->fds); ++i) {
        FDSlot s = e->fds[i];
        struct pollfd fd = {.fd=s.fd,.events=POLLIN};
        if (!s.handler || poll(&fd,1,0) != 1 || !(fd.revents & POLLIN)) continue;
        s.handler->lpVtbl->addRef(s.handler);
        s.handler->lpVtbl->onFDIsSet(s.handler,s.fd);
        s.handler->lpVtbl->release(s.handler);
    }
    uint64_t now = now_ms();
    for (size_t i = 0; i < LENGTH(e->timers); ++i) {
        TimerSlot *s = &e->timers[i];
        Steinberg_Linux_ITimerHandler *h = s->handler;
        if (!h || now < s->deadline) continue;
        s->deadline = now + s->interval;
        h->lpVtbl->addRef(h);
        h->lpVtbl->onTimer(h);
        h->lpVtbl->release(h);
    }
    return 1;
}

static int close_editor(Editor *e) {
    Steinberg_IPlugView *v = e->view;
    int result = e->attached ? v->lpVtbl->removed(v) : 0;
    if (e->frame_set) v->lpVtbl->setFrame(v,NULL);
    if (v) v->lpVtbl->release(v);
    if (e->handler_set) e->controller->lpVtbl->setComponentHandler(e->controller,NULL);
    for (size_t i = 0; i < LENGTH(e->timers); ++i)
        if (e->timers[i].handler) unregister_timer(&e->loop,e->timers[i].handler);
    for (size_t i = 0; i < LENGTH(e->fds); ++i)
        if (e->fds[i].handler) unregister_fd(&e->loop,e->fds[i].handler);
    if (e->window) XDestroyWindow(e->display,e->window);
    if (e->display) XCloseDisplay(e->display);
    free(e->edits);
    free(e);
    return result;
}
