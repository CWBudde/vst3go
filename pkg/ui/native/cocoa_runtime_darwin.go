//go:build darwin

package native

// Objective-C runtime, AppKit and CoreGraphics bindings through purego.
//
// ABI notes, all for 64-bit Apple platforms (unverified on hardware here,
// only cross-compiled and vetted; see the package report):
//
//   - objc_msgSend must be called through a function type that matches the
//     method's C signature. Each msg* variable below is bound with
//     purego.RegisterFunc to one such signature; purego then places integer,
//     float and struct arguments like a C compiler would.
//   - Struct returns: on arm64 there is no stret variant; CGPoint and CGSize
//     come back in d0/d1 and CGRect, a four-double HFA, in d0-d3, all via
//     plain objc_msgSend. On amd64 CGPoint and CGSize (16 bytes, two SSE
//     eightbytes) come back in xmm0/xmm1 via objc_msgSend, but CGRect (32
//     bytes, MEMORY class) is returned through a hidden pointer in rdi, which
//     requires objc_msgSend_stret; purego inserts that hidden pointer itself
//     for >16-byte results, so CGRect-returning variables are bound to
//     objc_msgSend_stret on amd64 and to objc_msgSend on arm64.
//   - double results use objc_msgSend on both (objc_msgSend_fpret is only
//     needed for long double on amd64).
//   - BOOL is bool on arm64 and signed char on amd64; either way the value
//     is in the low byte of x0/rax, which purego's bool conversion reads.

import (
	"errors"
	"fmt"
	"runtime"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// objcSuper mirrors struct objc_super for objc_msgSendSuper.
type objcSuper struct {
	_          structs.HostLayout
	receiver   objc.ID
	superClass objc.Class
}

var (
	cocoaOnce sync.Once
	cocoaErr  error

	// libobjc
	objcPoolPush         func() uintptr
	objcPoolPop          func(uintptr)
	objcAllocClassPair   func(super objc.Class, name string, extra uintptr) objc.Class
	objcRegisterClass    func(objc.Class)
	objcGetInstMethod    func(cls objc.Class, sel objc.SEL) uintptr
	objcMethodTypes      func(method uintptr) uintptr
	objcAddMethod        func(cls objc.Class, sel objc.SEL, imp uintptr, types uintptr) bool
	objcMsgSendSuper     func(sup *objcSuper, sel objc.SEL, args ...any) uintptr
	objcMsgSendSuperBool func(sup *objcSuper, sel objc.SEL, args ...any) bool

	// objc_msgSend with typed signatures.
	msgU          func(id objc.ID, sel objc.SEL, args ...any) uint64
	msgBool       func(id objc.ID, sel objc.SEL, args ...any) bool
	msgFloat      func(id objc.ID, sel objc.SEL) float64
	msgString     func(id objc.ID, sel objc.SEL) string
	msgPoint      func(id objc.ID, sel objc.SEL) cgPoint
	msgPointConv  func(id objc.ID, sel objc.SEL, p cgPoint, view objc.ID) cgPoint
	msgSizeConv   func(id objc.ID, sel objc.SEL, s cgSize) cgSize
	msgRect       func(id objc.ID, sel objc.SEL) cgRect           // stret on amd64
	msgRectConv   func(id objc.ID, sel objc.SEL, r cgRect) cgRect // stret on amd64
	msgSetRect    func(id objc.ID, sel objc.SEL, r cgRect)
	msgSetSize    func(id objc.ID, sel objc.SEL, s cgSize)
	msgInitRect   func(id objc.ID, sel objc.SEL, r cgRect) objc.ID
	msgFrameDisp  func(id objc.ID, sel objc.SEL, r cgRect, display bool)
	msgRectCursor func(id objc.ID, sel objc.SEL, r cgRect, cursor objc.ID)
	msgInitPanel  func(id objc.ID, sel objc.SEL, r cgRect, style, backing uint64, deferred bool) objc.ID
	msgInitTrack  func(id objc.ID, sel objc.SEL, r cgRect, options uint64, owner, info objc.ID) objc.ID
	msgPopUpMenu  func(id objc.ID, sel objc.SEL, item objc.ID, at cgPoint, view objc.ID) bool
	msgPerform    func(id objc.ID, sel objc.SEL, action objc.SEL, arg objc.ID, delay float64, modes objc.ID)
	msgInitBytes  func(id objc.ID, sel objc.SEL, bytes *byte, length uint64, encoding uint64) objc.ID

	// CoreGraphics and CoreFoundation
	cgSaveGState        func(ctx uintptr)
	cgRestoreGState     func(ctx uintptr)
	cgSetInterpolation  func(ctx uintptr, quality int32)
	cgTranslateCTM      func(ctx uintptr, tx, ty float64)
	cgScaleCTM          func(ctx uintptr, sx, sy float64)
	cgDrawImage         func(ctx uintptr, r cgRect, image uintptr)
	cgSetRGBFill        func(ctx uintptr, r, g, b, a float64)
	cgFillRect          func(ctx uintptr, r cgRect)
	cgColorSpaceCreate  func(name uintptr) uintptr
	cgProviderCreate    func(data uintptr) uintptr
	cgProviderRelease   func(provider uintptr)
	cgImageRelease      func(image uintptr)
	cfDataCreate        func(alloc uintptr, bytes *byte, length int) uintptr
	cfRelease           func(ref uintptr)
	pthreadMainNP       func() int32
	cgImageCreateRaw    func(w, h, bpc, bpp, bpr, space uintptr, info uint32, provider, decode uintptr, interpolate bool, intent int32) uintptr
	cocoaSRGB           uintptr // CGColorSpaceRef, created once and kept
	cocoaCommonModes    objc.ID // kCFRunLoopCommonModes, an NSString by toll-free bridging
	cocoaPasteboardType objc.ID // NSPasteboardTypeString
	cocoaResignKeyName  objc.ID // NSWindowDidResignKeyNotification
)

// Classes, looked up after AppKit is loaded.
var (
	clsNSView, clsNSString, clsNSEvent, clsNSCursor, clsNSPasteboard       objc.Class
	clsNSPanel, clsNSScreen, clsNSMenu, clsNSMenuItem, clsNSAlert          objc.Class
	clsNSOpenPanel, clsNSURL, clsNSArray, clsNSGraphicsContext, clsNSTrack objc.Class
	clsNSNotificationCenter, clsNSObject, cocoaViewClass                   objc.Class
)

func cocoaLoad() error {
	cocoaOnce.Do(func() { cocoaErr = cocoaLoadOnce() })
	return cocoaErr
}

func cocoaLoadOnce() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("native: loading AppKit: %v", r)
		}
	}()
	libs := map[string]uintptr{}
	for _, path := range []string{
		"/usr/lib/libobjc.A.dylib",
		"/usr/lib/libSystem.B.dylib",
		"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation",
		"/System/Library/Frameworks/Foundation.framework/Foundation",
		"/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics",
		"/System/Library/Frameworks/AppKit.framework/AppKit",
	} {
		h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return fmt.Errorf("native: %s: %w", path, err)
		}
		libs[path] = h
	}
	lobjc := libs["/usr/lib/libobjc.A.dylib"]
	lsys := libs["/usr/lib/libSystem.B.dylib"]
	cf := libs["/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"]
	cg := libs["/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics"]
	appkit := libs["/System/Library/Frameworks/AppKit.framework/AppKit"]

	purego.RegisterLibFunc(&objcPoolPush, lobjc, "objc_autoreleasePoolPush")
	purego.RegisterLibFunc(&objcPoolPop, lobjc, "objc_autoreleasePoolPop")
	purego.RegisterLibFunc(&objcAllocClassPair, lobjc, "objc_allocateClassPair")
	purego.RegisterLibFunc(&objcRegisterClass, lobjc, "objc_registerClassPair")
	purego.RegisterLibFunc(&objcGetInstMethod, lobjc, "class_getInstanceMethod")
	purego.RegisterLibFunc(&objcMethodTypes, lobjc, "method_getTypeEncoding")
	purego.RegisterLibFunc(&objcAddMethod, lobjc, "class_addMethod")
	purego.RegisterLibFunc(&objcMsgSendSuper, lobjc, "objc_msgSendSuper")
	purego.RegisterLibFunc(&objcMsgSendSuperBool, lobjc, "objc_msgSendSuper")

	send, err := purego.Dlsym(lobjc, "objc_msgSend")
	if err != nil {
		return err
	}
	sendRect := send
	if runtime.GOARCH == "amd64" {
		if sendRect, err = purego.Dlsym(lobjc, "objc_msgSend_stret"); err != nil {
			return err
		}
	}
	for _, f := range []any{&msgU, &msgBool, &msgFloat, &msgString, &msgPoint, &msgPointConv, &msgSizeConv,
		&msgSetRect, &msgSetSize, &msgInitRect, &msgFrameDisp, &msgRectCursor, &msgInitPanel, &msgInitTrack,
		&msgPopUpMenu, &msgPerform, &msgInitBytes} {
		purego.RegisterFunc(f, send)
	}
	purego.RegisterFunc(&msgRect, sendRect)
	purego.RegisterFunc(&msgRectConv, sendRect)

	purego.RegisterLibFunc(&pthreadMainNP, lsys, "pthread_main_np")
	purego.RegisterLibFunc(&cfDataCreate, cf, "CFDataCreate")
	purego.RegisterLibFunc(&cfRelease, cf, "CFRelease")
	purego.RegisterLibFunc(&cgSaveGState, cg, "CGContextSaveGState")
	purego.RegisterLibFunc(&cgRestoreGState, cg, "CGContextRestoreGState")
	purego.RegisterLibFunc(&cgSetInterpolation, cg, "CGContextSetInterpolationQuality")
	purego.RegisterLibFunc(&cgTranslateCTM, cg, "CGContextTranslateCTM")
	purego.RegisterLibFunc(&cgScaleCTM, cg, "CGContextScaleCTM")
	purego.RegisterLibFunc(&cgDrawImage, cg, "CGContextDrawImage")
	purego.RegisterLibFunc(&cgSetRGBFill, cg, "CGContextSetRGBFillColor")
	purego.RegisterLibFunc(&cgFillRect, cg, "CGContextFillRect")
	purego.RegisterLibFunc(&cgColorSpaceCreate, cg, "CGColorSpaceCreateWithName")
	purego.RegisterLibFunc(&cgProviderCreate, cg, "CGDataProviderCreateWithCFData")
	purego.RegisterLibFunc(&cgProviderRelease, cg, "CGDataProviderRelease")
	purego.RegisterLibFunc(&cgImageRelease, cg, "CGImageRelease")
	// CGImageCreate has eleven arguments. On arm64 the last three go on the
	// stack with Apple's packing (decode at +0, the bool at +8, the int32
	// intent at +12), which purego reproduces from the Go types; on amd64
	// the last five take one 8-byte stack slot each.
	purego.RegisterLibFunc(&cgImageCreateRaw, cg, "CGImageCreate")

	if cocoaCommonModes, err = cocoaGlobal(cf, "kCFRunLoopCommonModes"); err != nil {
		return err
	}
	if cocoaPasteboardType, err = cocoaGlobal(appkit, "NSPasteboardTypeString"); err != nil {
		return err
	}
	if cocoaResignKeyName, err = cocoaGlobal(appkit, "NSWindowDidResignKeyNotification"); err != nil {
		return err
	}
	srgbName, err := cocoaGlobal(cg, "kCGColorSpaceSRGB")
	if err != nil {
		return err
	}
	if cocoaSRGB = cgColorSpaceCreate(uintptr(srgbName)); cocoaSRGB == 0 {
		return errors.New("native: no sRGB colour space")
	}

	for _, c := range []struct {
		dst  *objc.Class
		name string
	}{
		{&clsNSView, "NSView"}, {&clsNSString, "NSString"}, {&clsNSEvent, "NSEvent"},
		{&clsNSCursor, "NSCursor"}, {&clsNSPasteboard, "NSPasteboard"}, {&clsNSPanel, "NSPanel"},
		{&clsNSScreen, "NSScreen"}, {&clsNSMenu, "NSMenu"}, {&clsNSMenuItem, "NSMenuItem"},
		{&clsNSAlert, "NSAlert"}, {&clsNSOpenPanel, "NSOpenPanel"}, {&clsNSURL, "NSURL"},
		{&clsNSArray, "NSArray"}, {&clsNSGraphicsContext, "NSGraphicsContext"},
		{&clsNSTrack, "NSTrackingArea"}, {&clsNSNotificationCenter, "NSNotificationCenter"},
		{&clsNSObject, "NSObject"},
	} {
		if *c.dst = objc.GetClass(c.name); *c.dst == 0 {
			return fmt.Errorf("native: class %s not found", c.name)
		}
	}
	return cocoaRegisterViewClass()
}

// cocoaGlobal reads an exported object constant such as an NSString *.
// Dlsym returns the address of the variable, which is dereferenced once.
func cocoaGlobal(lib uintptr, name string) (objc.ID, error) {
	addr, err := purego.Dlsym(lib, name)
	if err != nil || addr == 0 {
		return 0, fmt.Errorf("native: symbol %s: %v", name, err)
	}
	// Dereference without converting a uintptr to unsafe.Pointer directly,
	// which go vet flags; addr points into a loaded image, not Go memory.
	return **(**objc.ID)(unsafe.Pointer(&addr)), nil
}

func cocoaMainThread() bool { return pthreadMainNP() != 0 }

// cocoaPool pushes an autorelease pool; call the result to pop it. Before
// cocoaLoad has bound libobjc it does nothing.
func cocoaPool() func() {
	if objcPoolPush == nil {
		return func() {}
	}
	p := objcPoolPush()
	return func() { objcPoolPop(p) }
}

// Selectors. sel_registerName works before AppKit is loaded, so they are
// registered at package initialisation.
var (
	selAlloc            = objc.RegisterName("alloc")
	selInit             = objc.RegisterName("init")
	selNew              = objc.RegisterName("new")
	selRelease          = objc.RegisterName("release")
	selRetain           = objc.RegisterName("retain")
	selAutorelease      = objc.RegisterName("autorelease")
	selInitWithFrame    = objc.RegisterName("initWithFrame:")
	selBounds           = objc.RegisterName("bounds")
	selFrame            = objc.RegisterName("frame")
	selSetFrame         = objc.RegisterName("setFrame:")
	selSetFrameSize     = objc.RegisterName("setFrameSize:")
	selIsFlipped        = objc.RegisterName("isFlipped")
	selIsOpaque         = objc.RegisterName("isOpaque")
	selSuperview        = objc.RegisterName("superview")
	selWindow           = objc.RegisterName("window")
	selAddSubview       = objc.RegisterName("addSubview:")
	selRemoveFromSuper  = objc.RegisterName("removeFromSuperview")
	selSetAutoresizing  = objc.RegisterName("setAutoresizingMask:")
	selIsKindOfClass    = objc.RegisterName("isKindOfClass:")
	selRespondsTo       = objc.RegisterName("respondsToSelector:")
	selConvertFromView  = objc.RegisterName("convertPoint:fromView:")
	selConvertToView    = objc.RegisterName("convertPoint:toView:")
	selSizeToBacking    = objc.RegisterName("convertSizeToBacking:")
	selRectToScreen     = objc.RegisterName("convertRectToScreen:")
	selRectFromScreen   = objc.RegisterName("convertRectFromScreen:")
	selSetNeedsDisplay  = objc.RegisterName("setNeedsDisplay:")
	selDisplayIfNeeded  = objc.RegisterName("displayIfNeeded")
	selCurrentContext   = objc.RegisterName("currentContext")
	selCGContext        = objc.RegisterName("CGContext")
	selLocationInWindow = objc.RegisterName("locationInWindow")
	selModifierFlags    = objc.RegisterName("modifierFlags")
	selButtonNumber     = objc.RegisterName("buttonNumber")
	selClickCount       = objc.RegisterName("clickCount")
	selType             = objc.RegisterName("type")
	selKeyCode          = objc.RegisterName("keyCode")
	selCharacters       = objc.RegisterName("characters")
	selIsARepeat        = objc.RegisterName("isARepeat")
	selDeltaX           = objc.RegisterName("deltaX")
	selDeltaY           = objc.RegisterName("deltaY")
	selMouseLocation    = objc.RegisterName("mouseLocation")
	selMakeFirstResp    = objc.RegisterName("makeFirstResponder:")
	selFirstResp        = objc.RegisterName("firstResponder")
	selDefaultCenter    = objc.RegisterName("defaultCenter")
	selAddObserver      = objc.RegisterName("addObserver:selector:name:object:")
	selRemoveObserver   = objc.RegisterName("removeObserver:")
	selRemoveObsName    = objc.RegisterName("removeObserver:name:object:")
	selInitTracking     = objc.RegisterName("initWithRect:options:owner:userInfo:")
	selAddTracking      = objc.RegisterName("addTrackingArea:")
	selRemoveTracking   = objc.RegisterName("removeTrackingArea:")
	selArrowCursor      = objc.RegisterName("arrowCursor")
	selHandCursor       = objc.RegisterName("pointingHandCursor")
	selIBeamCursor      = objc.RegisterName("IBeamCursor")
	selResizeLRCursor   = objc.RegisterName("resizeLeftRightCursor")
	selResizeUDCursor   = objc.RegisterName("resizeUpDownCursor")
	selCrosshairCursor  = objc.RegisterName("crosshairCursor")
	selSet              = objc.RegisterName("set")
	selHide             = objc.RegisterName("hide")
	selUnhide           = objc.RegisterName("unhide")
	selAddCursorRect    = objc.RegisterName("addCursorRect:cursor:")
	selInvalidateCursor = objc.RegisterName("invalidateCursorRectsForView:")
	selGeneralPboard    = objc.RegisterName("generalPasteboard")
	selClearContents    = objc.RegisterName("clearContents")
	selSetStringForType = objc.RegisterName("setString:forType:")
	selStringForType    = objc.RegisterName("stringForType:")
	selPerformAfter     = objc.RegisterName("performSelector:withObject:afterDelay:inModes:")
	selCancelPerform    = objc.RegisterName("cancelPreviousPerformRequestsWithTarget:")
	selArrayWithObject  = objc.RegisterName("arrayWithObject:")
	selArrayWithObjects = objc.RegisterName("arrayWithObjects:count:")
	selInitPanel        = objc.RegisterName("initWithContentRect:styleMask:backing:defer:")
	selSetLevel         = objc.RegisterName("setLevel:")
	selSetContentView   = objc.RegisterName("setContentView:")
	selSetReleasedClose = objc.RegisterName("setReleasedWhenClosed:")
	selSetHidesOnDeact  = objc.RegisterName("setHidesOnDeactivate:")
	selSetHasShadow     = objc.RegisterName("setHasShadow:")
	selOrderFront       = objc.RegisterName("orderFront:")
	selOrderOut         = objc.RegisterName("orderOut:")
	selClose            = objc.RegisterName("close")
	selSetTitle         = objc.RegisterName("setTitle:")
	selScreen           = objc.RegisterName("screen")
	selMainScreen       = objc.RegisterName("mainScreen")
	selVisibleFrame     = objc.RegisterName("visibleFrame")
	selSetFrameDisplay  = objc.RegisterName("setFrame:display:")
	selAddLocalMonitor  = objc.RegisterName("addLocalMonitorForEventsMatchingMask:handler:")
	selRemoveMonitor    = objc.RegisterName("removeMonitor:")
	selInitWithTitle    = objc.RegisterName("initWithTitle:")
	selInitMenuItem     = objc.RegisterName("initWithTitle:action:keyEquivalent:")
	selSetAutoenables   = objc.RegisterName("setAutoenablesItems:")
	selAddItem          = objc.RegisterName("addItem:")
	selSeparatorItem    = objc.RegisterName("separatorItem")
	selSetTarget        = objc.RegisterName("setTarget:")
	selSetTag           = objc.RegisterName("setTag:")
	selTag              = objc.RegisterName("tag")
	selSetState         = objc.RegisterName("setState:")
	selSetEnabled       = objc.RegisterName("setEnabled:")
	selSetSubmenu       = objc.RegisterName("setSubmenu:")
	selSetKeyEquivMask  = objc.RegisterName("setKeyEquivalentModifierMask:")
	selPopUpMenu        = objc.RegisterName("popUpMenuPositioningItem:atLocation:inView:")
	selCancelTracking   = objc.RegisterName("cancelTracking")
	selSetMessageText   = objc.RegisterName("setMessageText:")
	selSetInfoText      = objc.RegisterName("setInformativeText:")
	selSetAlertStyle    = objc.RegisterName("setAlertStyle:")
	selRunModal         = objc.RegisterName("runModal")
	selOpenPanel        = objc.RegisterName("openPanel")
	selSetChooseFiles   = objc.RegisterName("setCanChooseFiles:")
	selSetChooseDirs    = objc.RegisterName("setCanChooseDirectories:")
	selSetMultiple      = objc.RegisterName("setAllowsMultipleSelection:")
	selSetAllowedTypes  = objc.RegisterName("setAllowedFileTypes:")
	selSetDirectoryURL  = objc.RegisterName("setDirectoryURL:")
	selSetMessage       = objc.RegisterName("setMessage:")
	selFileURLWithPath  = objc.RegisterName("fileURLWithPath:isDirectory:")
	selURLs             = objc.RegisterName("URLs")
	selFirstObject      = objc.RegisterName("firstObject")
	selPath             = objc.RegisterName("path")
	selUTF8String       = objc.RegisterName("UTF8String")
	selInitWithBytes    = objc.RegisterName("initWithBytes:length:encoding:")
	selString           = objc.RegisterName("string")

	// NSView overrides.
	selDrawRect          = objc.RegisterName("drawRect:")
	selAcceptsFirstMouse = objc.RegisterName("acceptsFirstMouse:")
	selAcceptsFirstResp  = objc.RegisterName("acceptsFirstResponder")
	selBecomeFirstResp   = objc.RegisterName("becomeFirstResponder")
	selResignFirstResp   = objc.RegisterName("resignFirstResponder")
	selKeyDown           = objc.RegisterName("keyDown:")
	selKeyUp             = objc.RegisterName("keyUp:")
	selKeyEquivalent     = objc.RegisterName("performKeyEquivalent:")
	selMouseDown         = objc.RegisterName("mouseDown:")
	selMouseUp           = objc.RegisterName("mouseUp:")
	selMouseDragged      = objc.RegisterName("mouseDragged:")
	selRightMouseDown    = objc.RegisterName("rightMouseDown:")
	selRightMouseUp      = objc.RegisterName("rightMouseUp:")
	selRightMouseDragged = objc.RegisterName("rightMouseDragged:")
	selOtherMouseDown    = objc.RegisterName("otherMouseDown:")
	selOtherMouseUp      = objc.RegisterName("otherMouseUp:")
	selOtherMouseDragged = objc.RegisterName("otherMouseDragged:")
	selScrollWheel       = objc.RegisterName("scrollWheel:")
	selMouseEntered      = objc.RegisterName("mouseEntered:")
	selMouseMoved        = objc.RegisterName("mouseMoved:")
	selMouseExited       = objc.RegisterName("mouseExited:")
	selBackingChanged    = objc.RegisterName("viewDidChangeBackingProperties")
	selWillMoveToWindow  = objc.RegisterName("viewWillMoveToWindow:")
	selResetCursorRects  = objc.RegisterName("resetCursorRects")

	// Methods of our own.
	selMenuSelect    = objc.RegisterName("vst3goNativeMenuSelect:")
	selWindowResign  = objc.RegisterName("vst3goNativeWindowResigned:")
	selClipboardRead = objc.RegisterName("vst3goNativeReadClipboard:")
)

// Object helpers.

func cocoaAlloc(c objc.Class) objc.ID { return objc.ID(c).Send(selAlloc) }
func cocoaRetain(id objc.ID)          { id.Send(selRetain) }
func cocoaRelease(id objc.ID)         { id.Send(selRelease) }
func cocoaClassSend(c objc.Class, s objc.SEL, args ...any) objc.ID {
	return objc.ID(c).Send(s, args...)
}

// cocoaString returns an autoreleased NSString with a copy of s.
func cocoaString(s string) objc.ID {
	if s == "" {
		return cocoaClassSend(clsNSString, selString)
	}
	b := []byte(s)
	const utf8Encoding = 4 // NSUTF8StringEncoding
	str := msgInitBytes(cocoaAlloc(clsNSString), selInitWithBytes, &b[0], uint64(len(b)), utf8Encoding)
	runtime.KeepAlive(b)
	if str == 0 {
		return cocoaClassSend(clsNSString, selString)
	}
	return str.Send(selAutorelease)
}

// cocoaGoString copies an NSString; nil gives "".
func cocoaGoString(str objc.ID) string {
	if str == 0 {
		return ""
	}
	return msgString(str, selUTF8String)
}
