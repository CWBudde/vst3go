//go:build windows

package uitimer

import (
	"runtime"
	"testing"
	"time"
	"unsafe"
)

var (
	procPeekMessageW     = user32.NewProc("PeekMessageW")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
)

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

func pumpFor(d time.Duration, done func() bool) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) && (done == nil || !done()) {
		var m msg
		for {
			r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1) // PM_REMOVE
			if r == 0 {
				break
			}
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWindowsTimer(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var a, b int
	var stopA func()
	stopA, err := Start(10*time.Millisecond, func() {
		a++
		if a == 3 {
			stopA()
			stopA() // idempotent, also from inside tick
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	stopB, err := Start(15*time.Millisecond, func() { b++ })
	if err != nil {
		t.Fatal(err)
	}
	pumpFor(3*time.Second, func() bool { return a >= 3 && b >= 3 })
	stopB()
	stopB()
	if a != 3 || b < 3 {
		t.Fatalf("ticks a=%d b=%d", a, b)
	}
	// No ticks after stop.
	gotB := b
	pumpFor(100*time.Millisecond, nil)
	if a != 3 || b != gotB {
		t.Fatalf("ticked after stop: a=%d b=%d (was %d)", a, b, gotB)
	}
	if _, err := Start(0, func() {}); err == nil {
		t.Fatal("zero interval accepted")
	}
}
