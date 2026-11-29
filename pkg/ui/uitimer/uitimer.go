// Package uitimer runs periodic callbacks on the UI thread of hosts that do
// not offer a VST3 run loop: SetTimer on Windows and a main-run-loop
// CFRunLoopTimer on macOS. Linux hosts provide IRunLoop, and Start returns
// ErrUnsupported there.
package uitimer

import (
	"errors"
	"time"
)

// ErrUnsupported reports a platform without a UI timer.
var ErrUnsupported = errors.New("uitimer: unsupported on this platform")

// Start calls tick every interval on the calling thread's UI loop. Call it
// on the host UI thread. stop may be called repeatedly, including from tick.
func Start(interval time.Duration, tick func()) (stop func(), err error) {
	if interval <= 0 || tick == nil {
		return nil, errors.New("uitimer: invalid interval or callback")
	}
	return start(interval, tick)
}
