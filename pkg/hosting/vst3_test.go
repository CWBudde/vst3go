//go:build cgo && (amd64 || arm64) && (linux || windows || darwin)

package hosting

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"github.com/cwbudde/vst3go/pkg/framework/process"
	"github.com/ebitengine/purego"
)

func TestVST3OptionalLifecycle(t *testing.T) {
	notImplementedResult := uintptr(3)
	if runtime.GOOS == "windows" {
		notImplementedResult = 0x80004001
	}
	var component, processor, controller [24]uintptr
	var active bool
	component[componentSetActive] = purego.NewCallback(func(_ *vst3Object, flag uintptr) uintptr {
		active = flag != 0
		return 0
	})
	processor[audioSetProcessing] = purego.NewCallback(func(_ *vst3Object, _ uintptr) uintptr {
		return notImplementedResult
	})
	controller[controllerSetComponentState] = purego.NewCallback(func(_ *vst3Object, _ unsafe.Pointer) uintptr {
		return 1
	})
	child := VST3Child{
		owner:     &VST3Module{},
		component: &vst3Object{vtable: &component},
		audio: childAudio{
			processor: &vst3Object{vtable: &processor},
			maxFrames: 32,
		},
	}
	if err := child.StartAudio(); err != nil || !active || !child.audio.processing {
		t.Fatalf("start with SDK default setProcessing = %v, active = %v", err, active)
	}
	if err := child.StopAudio(); err != nil || active || child.audio.processing {
		t.Fatalf("stop with SDK default setProcessing = %v, active = %v", err, active)
	}
	if err := setControllerState(&vst3Object{vtable: &controller}, controllerSetComponentState, []byte{1}); err != nil {
		t.Fatalf("controller does not use processor state: %v", err)
	}
}

func TestVST3DelayInstancesAndRecall(t *testing.T) {
	path := os.Getenv("VST3GO_TEST_DELAY_MODULE")
	if path == "" {
		t.Skip("set VST3GO_TEST_DELAY_MODULE to a built Simple Delay VST3")
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	module, err := OpenVST3(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := module.Close(); err != nil {
			t.Error(err)
		}
	}()

	classes := module.Classes()
	if len(classes) != 2 || classes[0].Name != "Simple Delay" ||
		classes[1].Name != "Simple Delay (Host Panel)" || classes[0].ID == classes[1].ID {
		t.Fatalf("classes = %+v", classes)
	}
	if bad, err := module.NewChild(ClassID{}); bad != nil || err == nil {
		t.Fatalf("unknown class = %v, %v", bad, err)
	}

	each := make([]*VST3Child, 0, len(classes))
	for _, class := range classes {
		child, err := module.NewChild(class.ID)
		if err != nil {
			t.Fatal(err)
		}
		each = append(each, child)
		defer func() {
			if err := child.Close(); err != nil {
				t.Error(err)
			}
		}()
		parameters, err := child.Parameters()
		if err != nil || len(parameters) < 5 || parameters[0].Title != "Delay Length" ||
			parameters[0].StepCount != 44100 || parameters[0].Units != "Samples" {
			t.Fatalf("%s parameters = %+v, %v", class.Name, parameters, err)
		}
	}
	first, second := each[0], each[1]
	if err := module.Close(); err == nil {
		t.Fatal("module accepted close with live children")
	}
	if text, err := first.FormatParameter(0, .5); err != nil || text != "22050" {
		t.Fatalf("formatted half delay = %q, %v", text, err)
	}

	if err := first.SetParameter(0, .25); err != nil {
		t.Fatal(err)
	}
	state, err := first.SaveState()
	if err != nil || len(state.Component) == 0 {
		t.Fatalf("save state = %+v, %v", state, err)
	}
	if err := first.SetParameter(0, .75); err != nil {
		t.Fatal(err)
	}
	if err := first.RestoreState(state); err != nil {
		t.Fatal(err)
	}
	mustCheckParameter(t, first, 0, .25)
	mustCheckParameter(t, second, 0, .01)
	if err := second.RestoreState(state); err == nil {
		t.Fatal("second class accepted state from first class")
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Parameters(); err == nil {
		t.Fatal("closed instance returned parameter metadata")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err = module.NewChild(classes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := second.RestoreState(state); err != nil {
		t.Fatal(err)
	}
	mustCheckParameter(t, second, 0, .25)
}

func TestVST3DelayProcessing(t *testing.T) {
	path := os.Getenv("VST3GO_TEST_DELAY_MODULE")
	if path == "" {
		t.Skip("set VST3GO_TEST_DELAY_MODULE to a built Simple Delay VST3")
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	module, err := OpenVST3(path)
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	lease, err := OpenVST3(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	child, err := lease.NewChild(lease.Classes()[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	if err := module.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.ConfigureAudio(48000, 32, 2); err != nil {
		t.Fatal(err)
	}
	if err := child.SetParameter(0, 3.0/44100); err != nil {
		t.Fatal(err)
	}

	var inputLeft, inputRight, outputLeft, outputRight [32]float32
	inputLeft[0], inputRight[4] = 0.75, -0.5
	in := [][]float32{inputLeft[:], inputRight[:]}
	out := [][]float32{outputLeft[:], outputRight[:]}
	if err := child.ProcessAudio(in, out); err == nil {
		t.Fatal("inactive child accepted an audio block")
	}
	if err := child.StartAudio(); err != nil {
		t.Fatal(err)
	}
	if err := child.ProcessAudio(in, out); err != nil {
		t.Fatal(err)
	}
	var wantLeft, wantRight [32]float32
	wantLeft[3], wantRight[7] = .75, -.5
	if outputLeft != wantLeft || outputRight != wantRight {
		t.Fatalf("unexpected render: %v / %v", outputLeft, outputRight)
	}
	if got := testing.AllocsPerRun(25, func() {
		if err := child.ProcessAudio(in, out); err != nil {
			t.Fatal(err)
		}
	}); got != 0 {
		t.Errorf("steady audio path allocated %g times per block", got)
	}
	if err := child.StopAudio(); err != nil {
		t.Fatal(err)
	}
}

func TestVST3MonoSplitController(t *testing.T) {
	path := os.Getenv("VST3GO_TEST_SPLIT_MODULE")
	if path == "" {
		if runtime.GOOS != "linux" {
			t.Skip("set VST3GO_TEST_SPLIT_MODULE to a built testdata/split.c module")
		}
		path = filepath.Join(t.TempDir(), "split.so")
		if out, err := exec.Command("cc", "-fPIC", "-shared", "-I../../include", "testdata/split.c", "-o", path).CombinedOutput(); err != nil {
			t.Fatalf("build split module: %v: %s", err, out)
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	module, err := OpenVST3(path)
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	classes := module.Classes()
	if len(classes) != 1 || classes[0].Name != "Mono state test" {
		t.Fatalf("audio classes = %+v", classes)
	}
	child, err := module.NewChild(classes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	initial, err := child.SaveState()
	if err != nil || !bytes.Equal(initial.Component, []byte{4}) || !bytes.Equal(initial.Controller, []byte{24}) {
		t.Fatalf("initial state = %+v, %v", initial, err)
	}
	updated := ChildState{Class: classes[0].ID, Component: []byte{6}, Controller: []byte{18}}
	if err := child.RestoreState(updated); err != nil {
		t.Fatal(err)
	}
	actual, err := child.SaveState()
	if err != nil || !bytes.Equal(actual.Component, updated.Component) || !bytes.Equal(actual.Controller, updated.Controller) {
		t.Fatalf("restored state = %+v, %v", actual, err)
	}
	if err := child.ConfigureOffline(48000, 32, 1, 64); err == nil {
		t.Fatal("32-bit child accepted 64-bit processing")
	}
	if err := child.ConfigureAudio(48000, 32, 1); err != nil {
		t.Fatal(err)
	}
	if err := child.StartAudio(); err != nil {
		t.Fatal(err)
	}
	if err := child.ProcessAudio64WithParameters([][]float64{{1}}, [][]float64{{0}}, nil); err == nil {
		t.Fatal("32-bit setup accepted a 64-bit buffer")
	}
	output := [][]float32{{0, 0, 0}}
	if err := child.ProcessAudio([][]float32{{1, 0, -0.5}}, output); err != nil {
		t.Fatal(err)
	}
	if output[0][0] != 0.75 || output[0][1] != 0 || output[0][2] != -0.375 {
		t.Fatalf("unexpected mono output = %v", output)
	}
	input := [][]float32{{1, 1, 1, 1, 1, 1}}
	output = [][]float32{make([]float32, len(input[0]))}
	changes := []process.ParameterChange{
		{ParamID: 71, Value: 0.25, SampleOffset: 1},
		{ParamID: 72, Value: 0.125, SampleOffset: 0},
		{ParamID: 71, Value: 0.5, SampleOffset: 4},
		{ParamID: 71, Value: 1, SampleOffset: 4},
		{ParamID: 72, Value: 0, SampleOffset: 3},
	}
	if err := child.ProcessAudioWithParameters(input, output, changes); err != nil {
		t.Fatal(err)
	}
	want := []float32{0.875, 0.375, 0.375, 0.25, 1, 1}
	for i, sample := range output[0] {
		if sample != want[i] {
			t.Fatalf("automated output = %v, want %v", output[0], want)
		}
	}
	if got := testing.AllocsPerRun(25, func() {
		if err := child.ProcessAudioWithParameters(input, output, changes); err != nil {
			t.Fatal(err)
		}
	}); got != 0 {
		t.Errorf("audio with parameter changes allocated %g times per block", got)
	}
	for _, invalid := range []process.ParameterChange{
		{ParamID: 999, Value: 0.25},
		{ParamID: 71, Value: 0.25, SampleOffset: 6},
		{ParamID: 71, Value: 1.1},
	} {
		if err := child.ProcessAudioWithParameters(input, output, []process.ParameterChange{invalid}); err == nil {
			t.Fatalf("accepted invalid change %+v", invalid)
		}
	}
	if err := child.ProcessAudio(input, output); err != nil {
		t.Fatal(err)
	}
	for i, sample := range output[0] {
		if sample != 1 {
			t.Fatalf("processor did not retain the last change at sample %d: %v", i, output[0])
		}
	}
	if err := child.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestVST3MissingModule(t *testing.T) {
	if module, err := OpenVST3(filepath.Join(t.TempDir(), "Missing.vst3")); module != nil || err == nil {
		t.Fatalf("missing module = %v, %v", module, err)
	}
}

func mustCheckParameter(t *testing.T, child *VST3Child, id uint32, want float64) {
	t.Helper()
	got, err := child.Parameter(id)
	if got != want || err != nil {
		t.Fatalf("parameter %d = %g, %v; want %g", id, got, err, want)
	}
}
