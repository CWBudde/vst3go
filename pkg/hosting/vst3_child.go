//go:build cgo && (amd64 || arm64) && (linux || windows || darwin)

package hosting

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/cwbudde/vst3go/pkg/vst3"
)

// VST3Child owns the VST3 component and its controller. It must not be copied.
type VST3Child struct {
	owner                 *VST3Module
	class                 ClassID
	component, controller *vst3Object
	separateController    bool
	componentInitialized  bool
	controllerInitialized bool
	componentConnection   *vst3Object
	controllerConnection  *vst3Object
	componentConnected    bool
	controllerConnected   bool
	audio                 childAudio
	editor                interface{ Close() error }
}

// NewChild creates an independent instance of the selected audio class.
func (m *VST3Module) NewChild(id ClassID) (*VST3Child, error) {
	if m.module == nil {
		return nil, errors.New("VST3 module is closed")
	}
	found := false
	for _, class := range m.module.classes {
		if class.ID == id {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("unknown VST3 audio class %s", id)
	}
	initApplication()
	child := &VST3Child{class: id}
	if err := child.open(m.module.factory); err != nil {
		return nil, errors.Join(err, child.close())
	}
	child.owner = m
	m.children++
	return child, nil
}

func (c *VST3Child) open(factory *vst3Object) error {
	class := platformID(c.class)
	component, err := createInstance(factory, &class, &componentID)
	if err != nil {
		return err
	}
	c.component = component
	initialize := method[func(*vst3Object, *vst3Object) int32](component, baseInitialize)
	if result := initialize(component, &application); result != 0 {
		return failedCall("IComponent.initialize", result)
	}
	c.componentInitialized = true
	c.controller = query(component, &controllerID)
	if c.controller != nil {
		return nil
	}

	var controllerClass ClassID
	getClass := method[func(*vst3Object, *ClassID) int32](component, componentGetControllerCID)
	if result := getClass(component, &controllerClass); result != 0 || controllerClass == (ClassID{}) {
		return nil
	}
	c.controller, err = createInstance(factory, &controllerClass, &controllerID)
	if err != nil {
		return err
	}
	c.separateController = true
	if result := method[func(*vst3Object, *vst3Object) int32](c.controller, baseInitialize)(c.controller, &application); result != 0 {
		return failedCall("IEditController.initialize", result)
	}
	c.controllerInitialized = true
	if err := c.connect(); err != nil {
		return err
	}
	state, err := readState(c.component, componentGetState)
	if err != nil {
		return err
	}
	return setControllerState(c.controller, controllerSetComponentState, state)
}

func createInstance(factory *vst3Object, class, iid *ClassID) (*vst3Object, error) {
	var object *vst3Object
	create := method[func(*vst3Object, *ClassID, *ClassID, **vst3Object) int32](factory, factoryCreateInstance)
	if result := create(factory, class, iid, &object); result != 0 {
		return nil, failedCall("IPluginFactory.createInstance", result)
	}
	if object == nil {
		return nil, errors.New("VST3 factory returned no instance")
	}
	return object, nil
}

func (c *VST3Child) connect() error {
	c.componentConnection = query(c.component, &connectionPointID)
	c.controllerConnection = query(c.controller, &connectionPointID)
	if c.componentConnection == nil || c.controllerConnection == nil {
		return nil
	}
	pointA, pointB := c.componentConnection, c.controllerConnection
	if result := method[func(*vst3Object, *vst3Object) int32](pointA, connectionConnect)(pointA, pointB); result != 0 {
		return failedCall("component IConnectionPoint.connect", result)
	}
	c.componentConnected = true
	if result := method[func(*vst3Object, *vst3Object) int32](pointB, connectionConnect)(pointB, pointA); result != 0 {
		return failedCall("controller IConnectionPoint.connect", result)
	}
	c.controllerConnected = true
	return nil
}

// Close releases this instance. Closing a child twice is safe.
func (c *VST3Child) Close() error {
	if c.owner == nil {
		return nil
	}
	err := c.close()
	c.owner.children--
	c.owner = nil
	return err
}

func (c *VST3Child) close() error {
	var failures []error
	if c.editor != nil {
		failures = append(failures, c.editor.Close())
	}
	if err := c.StopAudio(); err != nil {
		failures = append(failures, err)
		if c.audio.processing && c.audio.active {
			// Termination is still required if setProcessing(false) failed.
			// Give the component a chance to release its active resources.
			if err := setAudioFlag(c.component, componentSetActive, 0, "IComponent.setActive", false); err != nil {
				failures = append(failures, err)
			}
		}
	}
	release(c.audio.processor)
	c.audio.parameters.native.Close()
	c.audio = childAudio{}
	disconnect := func(point, other *vst3Object) {
		result := method[func(*vst3Object, *vst3Object) int32](point, connectionDisconnect)(point, other)
		if result != 0 {
			failures = append(failures, failedCall("IConnectionPoint.disconnect", result))
		}
	}
	if c.controllerConnected {
		disconnect(c.controllerConnection, c.componentConnection)
	}
	if c.componentConnected {
		disconnect(c.componentConnection, c.controllerConnection)
	}
	release(c.controllerConnection)
	release(c.componentConnection)

	terminate := func(object *vst3Object, context string) {
		if result := method[func(*vst3Object) int32](object, baseTerminate)(object); result != 0 {
			failures = append(failures, failedCall(context, result))
		}
	}
	if c.controllerInitialized {
		terminate(c.controller, "IEditController.terminate")
	}
	release(c.controller)
	if c.componentInitialized {
		terminate(c.component, "IComponent.terminate")
	}
	release(c.component)
	return errors.Join(failures...)
}

// Parameters describes the child's parameters in the controller's order.
func (c *VST3Child) Parameters() ([]vst3.ParameterInfo, error) {
	if c.owner == nil {
		return nil, errors.New("VST3 child is closed")
	}
	controller := c.controller
	if controller == nil {
		return nil, nil
	}
	count := method[func(*vst3Object) int32](controller, controllerParameterCount)(controller)
	if count < 0 {
		return nil, fmt.Errorf("VST3 controller returned invalid parameter count %d", count)
	}
	parameters := make([]vst3.ParameterInfo, 0, count)
	getInfo := method[func(*vst3Object, int32, *nativeParameterInfo) int32](controller, controllerParameterInfo)
	for index := range count {
		var info nativeParameterInfo
		if result := getInfo(controller, index, &info); result != 0 {
			return nil, failedCall("IEditController.getParameterInfo", result)
		}
		parameters = append(parameters, vst3.ParameterInfo{
			ID: info.id, Title: utf16String(info.title[:]), ShortTitle: utf16String(info.shortTitle[:]),
			Units: utf16String(info.units[:]), StepCount: info.stepCount, DefaultValue: info.defaultValue,
			UnitID: info.unitID, Flags: info.flags,
		})
	}
	return parameters, nil
}

// Parameter reads the normalized control value from the edit controller.
func (c *VST3Child) Parameter(id uint32) (float64, error) {
	controller, err := c.editController()
	if err != nil {
		return 0, err
	}
	get := method[func(*vst3Object, uint32) float64](controller, controllerGetParameter)
	return get(controller, id), nil
}

// SetParameter sets the edit controller's normalized value. A host must
// deliver the corresponding change to a separate processor during process.
func (c *VST3Child) SetParameter(id uint32, normalized float64) error {
	controller, err := c.editController()
	if err != nil {
		return err
	}
	if !validNormalized(normalized) {
		return fmt.Errorf("invalid VST3 parameter value %g", normalized)
	}
	set := method[func(*vst3Object, uint32, float64) int32](controller, controllerSetParameter)
	if result := set(controller, id, normalized); result != 0 {
		return failedCall("IEditController.setParamNormalized", result)
	}
	return nil
}

// FormatParameter asks the controller to format a normalized value.
func (c *VST3Child) FormatParameter(id uint32, normalized float64) (string, error) {
	controller, err := c.editController()
	if err != nil {
		return "", err
	}
	if !validNormalized(normalized) {
		return "", fmt.Errorf("invalid VST3 parameter value %g", normalized)
	}
	var text [128]uint16
	format := method[func(*vst3Object, uint32, float64, *[128]uint16) int32](controller, controllerParameterString)
	if result := format(controller, id, normalized, &text); result != 0 {
		return "", failedCall("IEditController.getParamStringByValue", result)
	}
	return utf16String(text[:]), nil
}

// ParseParameter asks the controller to interpret a text entry in its units.
func (c *VST3Child) ParseParameter(id uint32, value string) (float64, error) {
	controller, err := c.editController()
	if err != nil {
		return 0, err
	}
	if strings.IndexByte(value, 0) >= 0 {
		return 0, errors.New("invalid VST3 parameter text")
	}
	var text [128]uint16
	units := utf16.Encode([]rune(value))
	if len(units) >= len(text) {
		return 0, errors.New("VST3 parameter text exceeds 127 UTF-16 code units")
	}
	copy(text[:], units)
	var normalized float64
	parse := method[func(*vst3Object, uint32, *[128]uint16, *float64) int32](controller, controllerParseParameter)
	if result := parse(controller, id, &text, &normalized); result != 0 {
		return 0, failedCall("IEditController.getParamValueByString", result)
	}
	if !validNormalized(normalized) {
		return 0, fmt.Errorf("controller returned invalid normalized value %g", normalized)
	}
	return normalized, nil
}

func (c *VST3Child) editController() (*vst3Object, error) {
	if c.owner == nil {
		return nil, errors.New("VST3 child is closed")
	}
	if c.controller == nil {
		return nil, errors.New("VST3 child has no edit controller")
	}
	return c.controller, nil
}

func validNormalized(value float64) bool {
	return value >= 0 && value <= 1
}
