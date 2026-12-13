//go:build cgo && (amd64 || arm64) && !vst3go_no_x11

package hosting

/*
#cgo LDFLAGS: -lX11
#include <stddef.h>
#include "editor_linux.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"

	"github.com/cwbudde/vst3go/pkg/framework/process"
)

// X11Editor owns one top-level X11 window and a VST3 editor view. All
// operations must run on the child's locked control thread.
type X11Editor struct {
	child  *VST3Child
	native *C.Editor
}

// OpenX11Editor attaches the controller's editor to a new X11 parent.
// A child can have one editor open at a time.
func (c *VST3Child) OpenX11Editor(title string) (*X11Editor, error) {
	ctrl, err := c.editController()
	if err != nil {
		return nil, err
	}
	if c.editor != nil {
		return nil, errors.New("VST3 editor is already open")
	}
	name := C.CString(title)
	defer C.free(unsafe.Pointer(name))
	editor := (*C.Editor)(C.calloc(1, C.sizeof_Editor))
	if editor == nil {
		return nil, errors.New("allocate VST3 editor")
	}
	if msg := C.open_editor(editor, unsafe.Pointer(ctrl), name); msg != nil {
		C.close_editor(editor)
		return nil, fmt.Errorf("open VST3 editor: %s", C.GoString(msg))
	}
	e := &X11Editor{child: c, native: editor}
	c.editor = e
	return e, nil
}

// Pump dispatches pending parent events, ready file descriptors and due
// timers without waiting. Changes contain the latest value of each edited
// parameter to deliver at the next block boundary. Close after false.
func (e *X11Editor) Pump() (bool, []process.ParameterChange) {
	if e.native == nil {
		return false, nil
	}
	open := C.pump_editor(e.native) != 0
	var edits []process.ParameterChange
	for _, p := range unsafe.Slice(e.native.edits, int(e.native.count)) {
		edits = append(edits, process.ParameterChange{ParamID: uint32(p.id), Value: float64(p.value)})
	}
	e.native.count = 0
	return open, edits
}

// Close detaches the view before destroying its parent. The child remains
// available for processing, generic editing, or a later editor session.
func (e *X11Editor) Close() error {
	if e.native == nil {
		return nil
	}
	result := C.close_editor(e.native)
	e.child.editor = nil
	e.native = nil
	if result != 0 {
		return failedCall("IPlugView.removed", int32(result))
	}
	return nil
}
