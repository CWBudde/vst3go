//go:build cgo && (amd64 || arm64) && (linux || windows || darwin)

package hosting

import (
	"errors"
	"fmt"
	"unsafe"

	"github.com/cwbudde/vst3go/pkg/vst3"
)

// ChildState holds the component and separate controller's opaque streams.
// A nil stream means the child did not implement that state interface.
type ChildState struct {
	Class      ClassID
	Component  []byte
	Controller []byte
}

func (c *VST3Child) SaveState() (ChildState, error) {
	if c.owner == nil {
		return ChildState{}, errors.New("VST3 child is closed")
	}
	component, err := readState(c.component, componentGetState)
	if err != nil {
		return ChildState{}, err
	}
	var controller []byte
	if c.separateController {
		controller, err = readState(c.controller, controllerGetState)
		if err != nil {
			return ChildState{}, err
		}
	}
	return ChildState{Class: c.class, Component: component, Controller: controller}, nil
}

// RestoreState supplies the component stream to the processor and to a
// separate controller before restoring that controller's own stream.
func (c *VST3Child) RestoreState(state ChildState) error {
	if c.owner == nil {
		return errors.New("VST3 child is closed")
	}
	if state.Class != c.class {
		return fmt.Errorf("VST3 state belongs to class %s, expected %s", state.Class, c.class)
	}
	if err := setState(c.component, componentSetState, state.Component, false); err != nil {
		return err
	}
	if !c.separateController {
		return nil
	}
	if err := setControllerState(c.controller, controllerSetComponentState, state.Component); err != nil {
		return err
	}
	return setState(c.controller, controllerSetState, state.Controller, false)
}

func setControllerState(controller *vst3Object, index int, data []byte) error {
	return setState(controller, index, data, true)
}

func setState(object *vst3Object, index int, data []byte, optional bool) error {
	if data == nil {
		return nil
	}
	stream := vst3.NewMemoryStreamFromBytes(data)
	if stream == nil {
		return errors.New("allocate VST3 state stream")
	}
	defer stream.Close()
	set := method[func(*vst3Object, unsafe.Pointer) int32](object, index)
	result := set(object, stream.Stream())
	// Some controllers have no dependency on the component state and
	// report kResultFalse instead of kNotImplemented for that method.
	if result != 0 && !(optional && (result == 1 || notImplemented(result))) {
		return failedCall("VST3 setState", result)
	}
	return nil
}

func readState(object *vst3Object, index int) ([]byte, error) {
	stream := vst3.NewMemoryStream()
	if stream == nil {
		return nil, errors.New("allocate VST3 state stream")
	}
	defer stream.Close()
	get := method[func(*vst3Object, unsafe.Pointer) int32](object, index)
	result := get(object, stream.Stream())
	if notImplemented(result) {
		return nil, nil
	}
	if result != 0 {
		return nil, failedCall("VST3 getState", result)
	}
	if stream.Len() == 0 {
		return []byte{}, nil
	}
	return stream.Bytes(), nil
}
