//go:build cgo && (amd64 || arm64)

package hosting

/*
#include <pthread.h>
#include "editor_nsview.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"github.com/cwbudde/vst3go/pkg/framework/process"
	"unsafe"
)

// NSViewEditor borrows the NSView supplied by the host. Call all methods on
// the Cocoa main thread, and detach before releasing the parent window.
type NSViewEditor struct {
	child  *VST3Child
	native *C.Editor
}

// AttachNSView creates an editor for a controller on the host's AppKit thread.
func (c *VST3Child) AttachNSView(parent unsafe.Pointer) (*NSViewEditor, error) {
	if parent == nil || C.pthread_main_np() == 0 {
		return nil, errors.New("expected NSView on the main thread")
	}
	ctrl, err := c.editController()
	if err != nil {
		return nil, err
	}
	if c.editor != nil {
		return nil, errors.New("VST3 editor is already open")
	}
	n := (*C.Editor)(C.calloc(1, C.sizeof_Editor))
	if n == nil {
		return nil, errors.New("allocate VST3 editor")
	}
	if msg := C.attach_nsview(n, unsafe.Pointer(ctrl), parent); msg != nil {
		C.detach_nsview(n)
		return nil, fmt.Errorf("open VST3 editor: %s", C.GoString(msg))
	}
	e := &NSViewEditor{child: c, native: n}
	c.editor = e
	return e, nil
}

// Size returns the most recent requested size in Cocoa points.
func (e *NSViewEditor) Size() (int, int) {
	if e.native == nil {
		return 0, 0
	}
	return int(e.native.width), int(e.native.height)
}

// Edits drains parameter gestures since the last AppKit event batch.
func (e *NSViewEditor) Edits() []process.ParameterChange {
	if e.native == nil {
		return nil
	}
	var edits []process.ParameterChange
	for _, p := range unsafe.Slice(e.native.edits, int(e.native.count)) {
		edits = append(edits, process.ParameterChange{ParamID: uint32(p.id), Value: float64(p.value)})
	}
	e.native.count = 0
	return edits
}

// Close detaches the plug-in view and clears the component handler.
func (e *NSViewEditor) Close() error {
	if e.native == nil {
		return nil
	}
	result := C.detach_nsview(e.native)
	e.child.editor = nil
	e.native = nil
	if result != 0 {
		return failedCall("IPlugView.removed", int32(result))
	}
	return nil
}
