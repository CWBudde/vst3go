//go:build windows

package uitimer

import (
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var (
	user32       = windows.NewLazySystemDLL("user32.dll")
	procSetTimer = user32.NewProc("SetTimer")
	procKillTim  = user32.NewProc("KillTimer")

	// One TIMERPROC for the process: callback slots are limited and never
	// freed, so timers dispatch through a table keyed by timer ID.
	callbackOnce sync.Once
	callback     uintptr

	mu     sync.Mutex
	timers = map[uintptr]func(){}
)

func timerProc(_, _, id, _ uintptr) uintptr {
	mu.Lock()
	tick := timers[id]
	mu.Unlock()
	if tick != nil {
		tick()
	}
	return 0
}

// start creates a thread timer with SetTimer(NULL, 0, ...). WM_TIMER arrives
// through the calling thread's message loop, which the host runs.
func start(interval time.Duration, tick func()) (func(), error) {
	callbackOnce.Do(func() { callback = windows.NewCallback(timerProc) })
	ms := max(1, min(interval.Milliseconds(), 0x7fffffff))
	id, _, err := procSetTimer.Call(0, 0, uintptr(ms), callback)
	if id == 0 {
		return nil, fmt.Errorf("uitimer: SetTimer: %w", err)
	}
	mu.Lock()
	timers[id] = tick
	mu.Unlock()
	stopped := false
	return func() {
		// Once only: Windows may reuse the ID for a later timer.
		if stopped {
			return
		}
		stopped = true
		procKillTim.Call(0, id)
		mu.Lock()
		delete(timers, id)
		mu.Unlock()
	}, nil
}
