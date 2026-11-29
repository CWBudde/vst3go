// native_host plays a DAW for the nativefixture module. It reads one command
// per line on stdin and answers each with "ok" (or "fail ...") on stdout:
//
//   attach <parent>   attach the editor to an X11 window ID (Linux)
//   attach            create a parent window and attach (Windows, macOS)
//   tick <n>          run n timer ticks (Linux IRunLoop) or pump messages /
//                     the main run loop for n*5 ms (Windows, macOS: the frame
//                     has no run loop, so the editor runs on uitimer)
//   size              print "size <w> <h>"
//   child             print "child <native handle>"
//   scale <f>         setContentScaleFactor
//   param             print "param <normalized value of parameter 0>"
//   drag <x> <y> <dx> <dy>   Windows: press, move and release via SendMessage,
//                     checking GetCapture after the press; macOS: the same
//                     as NSEvents, routed the way NSWindow does
//   pixel <x> <y>     Windows: print "pixel <r> <g> <b>" from the child's DC;
//                     macOS: from cacheDisplayInRect, read back as sRGB
//   send <msg> <wparam> <x> <y>   Windows: SendMessage a mouse message
//   dump <path>       Windows: BitBlt the child into "<w>x<h>\n" + BGRA rows;
//                     macOS: "<w>x<h>\n" + RGBA rows in backing pixels, sRGB
//
// On macOS the file is compiled as Objective-C (-x objective-c).
//   remove            IPlugView::removed
//   quit              release everything and exit
//
// The component handler prints "begin <id>", "perform <id> <value>" and
// "end <id>" as the editor edits.
#include <vst3/vst3_c_api.h>
#include <assert.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
#else
#include <time.h>
#endif
#ifdef __APPLE__
#import <Cocoa/Cocoa.h>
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

#if !defined(_WIN32) && !defined(__APPLE__)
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

#ifdef __APPLE__
// A borderless window that is never ordered front: cacheDisplayInRect and
// sendEvent: work without it, and the test does not take the screen.
static NSWindow* create_parent(void) {
    [NSApplication sharedApplication];
    NSWindow* window = [[NSWindow alloc] initWithContentRect:NSMakeRect(200, 200, 640, 480)
                                                   styleMask:NSWindowStyleMaskBorderless
                                                     backing:NSBackingStoreBuffered
                                                       defer:NO];
    [window setReleasedWhenClosed:NO];
    return window;
}

static void pump(int ms) {
    CFAbsoluteTime end = CFAbsoluteTimeGetCurrent() + ms / 1000.0;
    for (;;) {
        CFTimeInterval left = end - CFAbsoluteTimeGetCurrent();
        if (left <= 0) break;
        @autoreleasepool {
            if (CFRunLoopRunInMode(kCFRunLoopDefaultMode, left, false) == kCFRunLoopRunFinished) sleep_ms(1);
        }
    }
}

static NSView* child_view(NSWindow* window) {
    NSArray* children = [[window contentView] subviews];
    return children.count ? children[0] : nil;
}

// send_mouse routes like -[NSWindow sendEvent:], which ignores windows that
// were never on screen: a press goes to the hit-tested view, drags and the
// release to the view that took the press.
static NSView* mouse_target;

static void send_mouse(NSView* child, NSEventType type, double x, double y) {
    NSWindow* window = [child window];
    NSPoint at = [child convertPoint:NSMakePoint(x, y) toView:nil];
    NSEvent* event = [NSEvent mouseEventWithType:type location:at modifierFlags:0 timestamp:0
                                    windowNumber:[window windowNumber] context:nil eventNumber:0
                                      clickCount:1 pressure:type == NSEventTypeLeftMouseUp ? 0 : 1];
    NSView* content = [window contentView];
    NSView* hit = [content hitTest:[[content superview] convertPoint:at fromView:nil]];
    switch (type) {
    case NSEventTypeMouseMoved: [hit mouseMoved:event]; break;
    case NSEventTypeLeftMouseDown:
        mouse_target = hit;
        [hit mouseDown:event];
        break;
    case NSEventTypeLeftMouseDragged: [mouse_target mouseDragged:event]; break;
    case NSEventTypeLeftMouseUp:
        [mouse_target mouseUp:event];
        mouse_target = nil;
        break;
    default: break;
    }
}

// snapshot draws the child in backing pixels into a bitmap tagged sRGB, the
// colour space frames are presented in, so no colour matching happens and
// the bytes are the presented ones. (The view's own caching rep would be in
// the display's space, Display P3 on recent Macs.) Autoreleased.
static NSBitmapImageRep* snapshot(NSView* child) {
    NSRect bounds = [child bounds];
    NSSize backing = [child convertSizeToBacking:bounds.size];
    NSBitmapImageRep* plain = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL
        pixelsWide:(NSInteger)lround(backing.width) pixelsHigh:(NSInteger)lround(backing.height)
        bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSDeviceRGBColorSpace
        bytesPerRow:0 bitsPerPixel:0];
    NSBitmapImageRep* rep = [plain bitmapImageRepByRetaggingWithColorSpace:[NSColorSpace sRGBColorSpace]];
    [plain release];
    [rep setSize:bounds.size];
    [child cacheDisplayInRect:bounds toBitmapImageRep:rep];
    return rep;
}

static void rgb_at(NSBitmapImageRep* rep, NSInteger x, NSInteger y, NSUInteger out[3]) {
    NSUInteger px[5] = {0};
    [rep getPixel:px atX:x y:y];
    int first = ([rep bitmapFormat] & NSBitmapFormatAlphaFirst) && [rep hasAlpha];
    for (int i = 0; i < 3; i++) out[i] = px[i + first];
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
#elif defined(__APPLE__)
    HostFrame frame = {.iface = {&frame_vtable}, .references = 1, .loop = NULL};
    NSWindow* parent = nil;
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
#elif defined(__APPLE__)
            if (!parent) parent = create_parent();
            void* handle = (void*)[parent contentView];
            Steinberg_FIDString kind = Steinberg_kPlatformTypeNSView;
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
#if defined(_WIN32) || defined(__APPLE__)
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
#ifdef __APPLE__
        } else if (!strcmp(cmd, "child")) {
            printf("child %p\n", (void*)child_view(parent));
        } else if (!strcmp(cmd, "drag")) {
            NSView* child = child_view(parent);
            if (!child) {
                printf("fail no child\n");
                continue;
            }
            @autoreleasepool {
                send_mouse(child, NSEventTypeMouseMoved, a, b);
                send_mouse(child, NSEventTypeLeftMouseDown, a, b);
                send_mouse(child, NSEventTypeLeftMouseDragged, a + c, b + d);
                send_mouse(child, NSEventTypeLeftMouseUp, a + c, b + d);
            }
        } else if (!strcmp(cmd, "pixel")) {
            NSView* child = child_view(parent);
            if (!child) {
                printf("fail no child\n");
                continue;
            }
            @autoreleasepool {
                NSBitmapImageRep* rep = snapshot(child);
                NSRect bounds = [child bounds];
                NSUInteger rgb[3];
                rgb_at(rep, (NSInteger)(a * [rep pixelsWide] / bounds.size.width),
                    (NSInteger)(b * [rep pixelsHigh] / bounds.size.height), rgb);
                printf("pixel %lu %lu %lu\n", (unsigned long)rgb[0], (unsigned long)rgb[1], (unsigned long)rgb[2]);
            }
        } else if (!strcmp(cmd, "dump")) {
            char path[200] = {0};
            sscanf(line, "%*s %199s", path);
            NSView* child = child_view(parent);
            FILE* f = child ? fopen(path, "wb") : NULL;
            if (!f) {
                printf("fail dump open\n");
                continue;
            }
            @autoreleasepool {
                NSBitmapImageRep* rep = snapshot(child);
                NSInteger w = [rep pixelsWide], h = [rep pixelsHigh];
                fprintf(f, "%ldx%ld\n", (long)w, (long)h);
                for (NSInteger y = 0; y < h; y++) {
                    for (NSInteger x = 0; x < w; x++) {
                        NSUInteger rgb[3];
                        rgb_at(rep, x, y, rgb);
                        unsigned char px[4] = {(unsigned char)rgb[0], (unsigned char)rgb[1], (unsigned char)rgb[2], 255};
                        fwrite(px, 1, 4, f);
                    }
                }
            }
            fclose(f);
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
#ifdef __APPLE__
    if (parent) {
        [parent orderOut:nil];
        [parent release];
    }
#endif
    for (int i = 0; i < 4; i++) assert(loop.timers[i] == NULL);
    printf("bye\n");
    return 0;
}
