// native_host plays a DAW for the nativefixture module. It reads one command
// per line on stdin and answers each with "ok" (or "fail ...") on stdout:
//
//   attach <parent>   attach the editor to an X11 window ID (Linux)
//   attach            create a parent window and attach (Windows)
//   tick <n>          run n timer ticks (Linux IRunLoop) or pump messages
//                     for n*5 ms (Windows, where the frame has no run loop)
//   size              print "size <w> <h>"
//   child             print "child <native handle>"
//   scale <f>         setContentScaleFactor
//   param             print "param <normalized value of parameter 0>"
//   drag <x> <y> <dx> <dy>   Windows: press, move and release via SendMessage,
//                     checking GetCapture after the press
//   pixel <x> <y>     Windows: print "pixel <r> <g> <b>" from the child's DC
//   send <msg> <wparam> <x> <y>   Windows: SendMessage a mouse message
//   dump <path>       Windows: BitBlt the child into "<w>x<h>\n" + BGRA rows
//   remove            IPlugView::removed
//   quit              release everything and exit
//
// The component handler prints "begin <id>", "perform <id> <value>" and
// "end <id>" as the editor edits.
#include <vst3/vst3_c_api.h>
#include <assert.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
#else
#include <time.h>
#endif

extern struct Steinberg_IPluginFactory* GetPluginFactory(void);

#ifndef _WIN32
static void sleep_ms(int ms) {
    struct timespec ts = {0, ms * 1000000L};
    nanosleep(&ts, NULL);
}
#endif

// --- Linux run loop: one timer slot is enough for editorkit.
typedef struct {
    Steinberg_Linux_IRunLoop iface;
    Steinberg_Linux_ITimerHandler* timers[4];
    unsigned references;
} HostLoop;

static Steinberg_uint32 SMTG_STDMETHODCALLTYPE loop_add_ref(void* self) { return ++((HostLoop*)self)->references; }
static Steinberg_uint32 SMTG_STDMETHODCALLTYPE loop_release(void* self) { return --((HostLoop*)self)->references; }

static Steinberg_tresult SMTG_STDMETHODCALLTYPE loop_register(void* self, Steinberg_Linux_ITimerHandler* timer,
                                                             Steinberg_Linux_TimerInterval interval) {
    HostLoop* loop = self;
    (void)interval;
    for (int i = 0; i < 4; i++) {
        if (!loop->timers[i]) {
            timer->lpVtbl->addRef(timer);
            loop->timers[i] = timer;
            return Steinberg_kResultOk;
        }
    }
    return Steinberg_kResultFalse;
}

static Steinberg_tresult SMTG_STDMETHODCALLTYPE loop_unregister(void* self, Steinberg_Linux_ITimerHandler* timer) {
    HostLoop* loop = self;
    for (int i = 0; i < 4; i++) {
        if (loop->timers[i] == timer) {
            loop->timers[i] = NULL;
            timer->lpVtbl->release(timer);
            return Steinberg_kResultOk;
        }
    }
    return Steinberg_kResultFalse;
}

static Steinberg_Linux_IRunLoopVtbl loop_vtable = {
    .addRef = loop_add_ref, .release = loop_release,
    .registerTimer = loop_register, .unregisterTimer = loop_unregister,
};

#ifndef _WIN32
static void loop_tick(HostLoop* loop) {
    for (int i = 0; i < 4; i++) {
        Steinberg_Linux_ITimerHandler* timer = loop->timers[i];
        if (timer) {
            timer->lpVtbl->addRef(timer);
            timer->lpVtbl->onTimer(timer);
            timer->lpVtbl->release(timer);
        }
    }
}
#endif

// --- Frame: resizes synchronously and offers the run loop on Linux only.
typedef struct {
    Steinberg_IPlugFrame iface;
    unsigned references;
    HostLoop* loop;
} HostFrame;

static Steinberg_tresult SMTG_STDMETHODCALLTYPE frame_query(void* self, const Steinberg_TUID iid, void** obj) {
    HostLoop* loop = ((HostFrame*)self)->loop;
    if (loop && memcmp(iid, Steinberg_Linux_IRunLoop_iid, sizeof(Steinberg_TUID)) == 0) {
        *obj = &loop->iface;
        loop_add_ref(loop);
        return Steinberg_kResultOk;
    }
    *obj = NULL;
    return Steinberg_kNoInterface;
}

static Steinberg_uint32 SMTG_STDMETHODCALLTYPE frame_add_ref(void* self) { return ++((HostFrame*)self)->references; }
static Steinberg_uint32 SMTG_STDMETHODCALLTYPE frame_release(void* self) { return --((HostFrame*)self)->references; }

static Steinberg_tresult SMTG_STDMETHODCALLTYPE frame_resize(void* self, Steinberg_IPlugView* view,
                                                            struct Steinberg_ViewRect* size) {
    (void)self;
    printf("resize %d %d\n", size->right - size->left, size->bottom - size->top);
    return view->lpVtbl->onSize(view, size);
}

static Steinberg_IPlugFrameVtbl frame_vtable = {
    .queryInterface = frame_query, .addRef = frame_add_ref, .release = frame_release, .resizeView = frame_resize,
};

// --- Component handler: prints the editor's gestures.
typedef struct {
    Steinberg_Vst_IComponentHandler iface;
    unsigned references;
} HostHandler;

static Steinberg_tresult SMTG_STDMETHODCALLTYPE handler_query(void* self, const Steinberg_TUID iid, void** obj) {
    (void)self;
    (void)iid;
    *obj = NULL;
    return Steinberg_kNoInterface;
}
static Steinberg_uint32 SMTG_STDMETHODCALLTYPE handler_add_ref(void* self) { return ++((HostHandler*)self)->references; }
static Steinberg_uint32 SMTG_STDMETHODCALLTYPE handler_release(void* self) { return --((HostHandler*)self)->references; }
static Steinberg_tresult SMTG_STDMETHODCALLTYPE handler_begin(void* self, Steinberg_Vst_ParamID id) {
    (void)self;
    printf("begin %u\n", (unsigned)id);
    return Steinberg_kResultOk;
}
static Steinberg_tresult SMTG_STDMETHODCALLTYPE handler_perform(void* self, Steinberg_Vst_ParamID id,
                                                               Steinberg_Vst_ParamValue value) {
    (void)self;
    printf("perform %u %.4f\n", (unsigned)id, value);
    return Steinberg_kResultOk;
}
static Steinberg_tresult SMTG_STDMETHODCALLTYPE handler_end(void* self, Steinberg_Vst_ParamID id) {
    (void)self;
    printf("end %u\n", (unsigned)id);
    return Steinberg_kResultOk;
}
static Steinberg_tresult SMTG_STDMETHODCALLTYPE handler_restart(void* self, Steinberg_int32 flags) {
    (void)self;
    (void)flags;
    return Steinberg_kResultOk;
}

static Steinberg_Vst_IComponentHandlerVtbl handler_vtable = {
    .queryInterface = handler_query, .addRef = handler_add_ref, .release = handler_release,
    .beginEdit = handler_begin, .performEdit = handler_perform, .endEdit = handler_end,
    .restartComponent = handler_restart,
};

#ifdef _WIN32
static LRESULT CALLBACK parent_proc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    return DefWindowProcW(hwnd, msg, wp, lp);
}

static HWND create_parent(void) {
    WNDCLASSW wc = {0};
    wc.lpfnWndProc = parent_proc;
    wc.hInstance = GetModuleHandleW(NULL);
    wc.lpszClassName = L"NativeHostParent";
    RegisterClassW(&wc);
    HWND hwnd = CreateWindowExW(0, L"NativeHostParent", L"native host", WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN,
        20, 20, 640, 480, NULL, NULL, wc.hInstance, NULL);
    ShowWindow(hwnd, SW_SHOW);
    return hwnd;
}

static void pump(int ms) {
    DWORD end = GetTickCount() + (DWORD)ms;
    do {
        MSG msg;
        while (PeekMessageW(&msg, NULL, 0, 0, PM_REMOVE)) {
            TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }
        Sleep(1);
    } while ((int)(end - GetTickCount()) > 0);
}
#endif

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);
    Steinberg_IPluginFactory* factory = GetPluginFactory();
    struct Steinberg_PClassInfo info;
    Steinberg_Vst_IEditController* controller = NULL;
    assert(factory->lpVtbl->getClassInfo(factory, 0, &info) == Steinberg_kResultOk);
    assert(factory->lpVtbl->createInstance(factory, info.cid, Steinberg_Vst_IEditController_iid,
        (void**)&controller) == Steinberg_kResultOk);
    Steinberg_Vst_IComponent* component = NULL;
    assert(controller->lpVtbl->queryInterface(controller, Steinberg_Vst_IComponent_iid, (void**)&component) == Steinberg_kResultOk);
    assert(component->lpVtbl->initialize(component, NULL) == Steinberg_kResultOk);
    HostHandler handler = {.iface = {&handler_vtable}, .references = 1};
    assert(controller->lpVtbl->setComponentHandler(controller, &handler.iface) == Steinberg_kResultOk);

    Steinberg_IPlugView* view = controller->lpVtbl->createView(controller, Steinberg_Vst_ViewType_kEditor);
    assert(view);
    Steinberg_IPlugViewContentScaleSupport* scale = NULL;
    view->lpVtbl->queryInterface(view, Steinberg_IPlugViewContentScaleSupport_iid, (void**)&scale);
    HostLoop loop = {.iface = {&loop_vtable}, .references = 1};
#ifdef _WIN32
    HostFrame frame = {.iface = {&frame_vtable}, .references = 1, .loop = NULL};
    HWND parent = NULL;
#else
    HostFrame frame = {.iface = {&frame_vtable}, .references = 1, .loop = &loop};
#endif
    assert(view->lpVtbl->setFrame(view, &frame.iface) == Steinberg_kResultOk);

    char line[256];
    while (fgets(line, sizeof line, stdin)) {
        char cmd[32] = {0};
        double a = 0, b = 0, c = 0, d = 0;
        int n = sscanf(line, "%31s %lf %lf %lf %lf", cmd, &a, &b, &c, &d);
        if (n < 1) continue;
        if (!strcmp(cmd, "attach")) {
#ifdef _WIN32
            if (!parent) parent = create_parent();
            void* handle = parent;
            Steinberg_FIDString kind = Steinberg_kPlatformTypeHWND;
#else
            void* handle = (void*)(uintptr_t)strtoull(line + 7, NULL, 0);
            Steinberg_FIDString kind = Steinberg_kPlatformTypeX11EmbedWindowID;
#endif
            if (view->lpVtbl->attached(view, handle, kind) != Steinberg_kResultOk) {
                printf("fail attach\n");
                continue;
            }
        } else if (!strcmp(cmd, "tick")) {
            for (int i = 0; i < (int)a; i++) {
#ifdef _WIN32
                pump(5);
#else
                loop_tick(&loop);
                sleep_ms(5);
#endif
            }
        } else if (!strcmp(cmd, "size")) {
            struct Steinberg_ViewRect r = {0};
            view->lpVtbl->getSize(view, &r);
            printf("size %d %d\n", r.right - r.left, r.bottom - r.top);
        } else if (!strcmp(cmd, "scale")) {
            if (!scale || scale->lpVtbl->setContentScaleFactor(scale, (float)a) != Steinberg_kResultOk) {
                printf("fail scale\n");
                continue;
            }
        } else if (!strcmp(cmd, "param")) {
            printf("param %.4f\n", controller->lpVtbl->getParamNormalized(controller, 0));
#ifdef _WIN32
        } else if (!strcmp(cmd, "child")) {
            printf("child %p\n", (void*)GetWindow(parent, GW_CHILD));
        } else if (!strcmp(cmd, "drag")) {
            HWND child = GetWindow(parent, GW_CHILD);
            int x = (int)a, y = (int)b;
            SendMessageW(child, WM_MOUSEMOVE, 0, MAKELPARAM(x, y));
            SendMessageW(child, WM_LBUTTONDOWN, MK_LBUTTON, MAKELPARAM(x, y));
            if (GetCapture() != child) {
                printf("fail capture\n");
                continue;
            }
            SendMessageW(child, WM_MOUSEMOVE, MK_LBUTTON, MAKELPARAM(x + (int)c, y + (int)d));
            SendMessageW(child, WM_LBUTTONUP, 0, MAKELPARAM(x + (int)c, y + (int)d));
            if (GetCapture() == child) {
                printf("fail release\n");
                continue;
            }
        } else if (!strcmp(cmd, "pixel")) {
            HWND child = GetWindow(parent, GW_CHILD);
            HDC dc = GetDC(child);
            COLORREF color = GetPixel(dc, (int)a, (int)b);
            ReleaseDC(child, dc);
            printf("pixel %d %d %d\n", GetRValue(color), GetGValue(color), GetBValue(color));
        } else if (!strcmp(cmd, "send")) {
            HWND child = GetWindow(parent, GW_CHILD);
            SendMessageW(child, (UINT)a, (WPARAM)b, MAKELPARAM((int)c, (int)d));
        } else if (!strcmp(cmd, "dump")) {
            char path[200] = {0};
            sscanf(line, "%*s %199s", path);
            HWND child = GetWindow(parent, GW_CHILD);
            RECT r;
            GetClientRect(child, &r);
            int w = r.right, h = r.bottom;
            BITMAPINFO bi = {0};
            bi.bmiHeader.biSize = sizeof(bi.bmiHeader);
            bi.bmiHeader.biWidth = w;
            bi.bmiHeader.biHeight = -h;
            bi.bmiHeader.biPlanes = 1;
            bi.bmiHeader.biBitCount = 32;
            void* bits = NULL;
            HDC dc = GetDC(child), mem = CreateCompatibleDC(dc);
            HBITMAP bmp = CreateDIBSection(mem, &bi, DIB_RGB_COLORS, &bits, NULL, 0);
            HGDIOBJ old = SelectObject(mem, bmp);
            BitBlt(mem, 0, 0, w, h, dc, 0, 0, SRCCOPY);
            GdiFlush();
            FILE* f = fopen(path, "wb");
            if (!f) {
                printf("fail dump open\n");
                continue;
            }
            fprintf(f, "%dx%d\n", w, h);
            fwrite(bits, 4, (size_t)w * h, f);
            fclose(f);
            SelectObject(mem, old);
            DeleteObject(bmp);
            DeleteDC(mem);
            ReleaseDC(child, dc);
#endif
        } else if (!strcmp(cmd, "remove")) {
            if (view->lpVtbl->removed(view) != Steinberg_kResultOk) {
                printf("fail remove\n");
                continue;
            }
        } else if (!strcmp(cmd, "quit")) {
            break;
        } else {
            printf("fail unknown %s\n", cmd);
            continue;
        }
        printf("ok\n");
    }

    if (scale) scale->lpVtbl->release(scale);
    view->lpVtbl->release(view);
    controller->lpVtbl->setComponentHandler(controller, NULL);
    component->lpVtbl->terminate(component);
    component->lpVtbl->release(component);
    controller->lpVtbl->release(controller);
    factory->lpVtbl->release(factory);
    for (int i = 0; i < 4; i++) assert(loop.timers[i] == NULL);
    printf("bye\n");
    return 0;
}
