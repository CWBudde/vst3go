//go:build darwin

package uitimer

// A CFRunLoopTimer on the main run loop, in the common modes so it keeps
// firing during menu tracking, live resize and modal sessions. Bound with
// purego, without cgo. ABI: CFRunLoopTimerCreate(alloc, fireDate double,
// interval double, flags, order, callout, context*) puts the doubles in
// d0/d1 (arm64) or xmm0/xmm1 (amd64) and the rest in integer registers;
// the context struct is passed by pointer and copied by CoreFoundation.

import (
	"fmt"
	"log"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// cfTimerContext mirrors CFRunLoopTimerContext.
type cfTimerContext struct {
	version, info, retain, release, copyDescription uintptr
}

var (
	cfOnce sync.Once
	cfErr  error

	cfTimerCreate     func(alloc uintptr, fire, interval float64, flags uint64, order int64, callout uintptr, ctx *cfTimerContext) uintptr
	cfAbsoluteTime    func() float64
	cfRunLoopGetMain  func() uintptr
	cfRunLoopAddTimer func(loop, timer, mode uintptr)
	cfTimerInvalidate func(timer uintptr)
	cfRelease         func(ref uintptr)
	poolPush          func() uintptr
	poolPop           func(uintptr)
	commonModes       uintptr
	callout           uintptr

	mu     sync.Mutex
	nextID uintptr
	ticks  = map[uintptr]func(){}
)

func load() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("uitimer: loading CoreFoundation: %v", r)
		}
	}()
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation",
		purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	objc, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	purego.RegisterLibFunc(&cfTimerCreate, cf, "CFRunLoopTimerCreate")
	purego.RegisterLibFunc(&cfAbsoluteTime, cf, "CFAbsoluteTimeGetCurrent")
	purego.RegisterLibFunc(&cfRunLoopGetMain, cf, "CFRunLoopGetMain")
	purego.RegisterLibFunc(&cfRunLoopAddTimer, cf, "CFRunLoopAddTimer")
	purego.RegisterLibFunc(&cfTimerInvalidate, cf, "CFRunLoopTimerInvalidate")
	purego.RegisterLibFunc(&cfRelease, cf, "CFRelease")
	purego.RegisterLibFunc(&poolPush, objc, "objc_autoreleasePoolPush")
	purego.RegisterLibFunc(&poolPop, objc, "objc_autoreleasePoolPop")
	addr, err := purego.Dlsym(cf, "kCFRunLoopCommonModes")
	if err != nil {
		return err
	}
	// addr is the address of the CFStringRef variable in CoreFoundation.
	commonModes = **(**uintptr)(unsafe.Pointer(&addr))
	// One callout for the whole process; info selects the tick.
	callout = purego.NewCallback(fire)
	return nil
}

func fire(timer, info uintptr) {
	defer func() {
		if r := recover(); r != nil {
			// Do not unwind through the host's run loop.
			log.Printf("uitimer: panic in tick: %v", r)
		}
	}()
	pool := poolPush()
	defer poolPop(pool)
	mu.Lock()
	tick := ticks[info]
	mu.Unlock()
	if tick != nil {
		tick()
	}
}

func start(interval time.Duration, tick func()) (func(), error) {
	cfOnce.Do(func() { cfErr = load() })
	if cfErr != nil {
		return nil, cfErr
	}
	mu.Lock()
	nextID++
	id := nextID
	ticks[id] = tick
	mu.Unlock()
	seconds := interval.Seconds()
	ctx := cfTimerContext{info: id}
	timer := cfTimerCreate(0, cfAbsoluteTime()+seconds, seconds, 0, 0, callout, &ctx)
	if timer == 0 {
		mu.Lock()
		delete(ticks, id)
		mu.Unlock()
		return nil, fmt.Errorf("uitimer: CFRunLoopTimerCreate failed")
	}
	cfRunLoopAddTimer(cfRunLoopGetMain(), timer, commonModes)
	var once sync.Once
	return func() {
		once.Do(func() {
			mu.Lock()
			delete(ticks, id)
			mu.Unlock()
			// Invalidating from inside the callout is allowed; the run
			// loop holds its own reference while it fires the timer.
			cfTimerInvalidate(timer)
			cfRelease(timer)
		})
	}, nil
}
