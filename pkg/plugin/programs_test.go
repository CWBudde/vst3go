package plugin

import (
	"slices"
	"testing"

	"github.com/cwbudde/vst3go/pkg/framework/param"
	"github.com/cwbudde/vst3go/pkg/framework/process"
)

type programTestProcessor struct {
	*recordingProcessor
	gain    *param.Parameter
	applied int
}

func (*programTestProcessor) FactoryPrograms() FactoryProgramList {
	return FactoryProgramList{ID: 5, Name: "Programs", ParameterID: 9, Names: []string{"Original", "Quiet"}}
}

func (p *programTestProcessor) ApplyFactoryProgram(index int32) {
	p.applied++
	p.gain.SetNormalized([]float64{1, 0.25}[index])
}

func (p *programTestProcessor) ProcessAudio(ctx *process.Context) {
	for i := range ctx.Output[0] {
		ctx.Output[0][i] = float32(p.gain.GetNormalized())
	}
}

func TestFactoryProgramQueueUsesHostOffset(t *testing.T) {
	const programID, frames, switchFrame = 9, 4, 2
	registry := param.NewRegistry()
	gain := param.New(1, "Gain").Default(1).Build()
	if err := registry.Add(gain); err != nil {
		t.Fatal(err)
	}
	processor := &programTestProcessor{recordingProcessor: &recordingProcessor{params: registry}, gain: gain}
	component := newComponent(processor)
	programs, err := newFactoryPrograms(processor, registry)
	if err != nil {
		t.Fatal(err)
	}
	component.programs = programs
	if err := component.SetProcessing(true); err != nil {
		t.Fatal(err)
	}
	if err := component.SetParamNormalized(programID, 1); err != nil {
		t.Fatal(err)
	}
	if processor.applied != 0 {
		t.Fatal("controller applied a program before process() delivered the host's offset")
	}
	ctx := process.NewContext(frames, registry)
	output := make([]float32, frames)
	ctx.Output = [][]float32{output}
	ctx.AddParameterChange(1, 0.75, switchFrame)
	ctx.AddParameterChange(programID, 1, switchFrame)
	programs.applyPending(ctx.GetParameterChanges())
	component.processSampleAccurate(ctx, nil)
	if want := []float32{1, 1, 0.75, 0.75}; !slices.Equal(output, want) {
		t.Fatalf("output = %v, want %v", output, want)
	}
	if processor.applied != 1 || component.GetParamNormalized(programID) != 1 {
		t.Fatalf("program selected %d times, selector value %v", processor.applied, component.GetParamNormalized(programID))
	}

	if err := component.SetParamNormalized(programID, 0); err != nil {
		t.Fatal(err)
	}
	programs.applyPending(ctx.GetParameterChanges())
	if processor.applied != 1 {
		t.Fatal("controller selection disrupted an unrelated host selection in the same block")
	}
	programs.applyPending(nil)
	if processor.applied != 2 || gain.GetNormalized() != 1 {
		t.Fatal("controller selection without a host queue did not apply on the next block")
	}
}

type renamablePrograms struct {
	*programTestProcessor
	names  []string
	notify func()
}

func (p *renamablePrograms) FactoryPrograms() FactoryProgramList {
	return FactoryProgramList{ID: 5, ParameterID: 9, Name: "Programs", Names: p.names}
}

func (p *renamablePrograms) SetProgramListChangeNotifier(notify func()) { p.notify = notify }

func TestFactoryProgramNames(t *testing.T) {
	provider := &renamablePrograms{names: []string{"Original", "Quiet"}}
	p, err := newFactoryPrograms(provider, param.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	p.watchNames(provider, func(id int32) {
		calls++
		if id != 5 || p.name(1) != "Bass" || p.parameter.FormatValue(1) != "Bass" {
			t.Fatal("host saw stale program")
		}
	})
	p.parameter.SetNormalized(1)
	provider.names[1] = "Bass"
	provider.notify()
	provider.notify()
	provider.names[1] = ""
	provider.notify()
	provider.names = []string{"Only"}
	provider.notify()
	if calls != 1 || p.name(1) != "Bass" || p.parameter.GetPlain() != 1 {
		t.Fatal("unstable selector", calls)
	}
	if v, err := p.parameter.ParseValue("bass"); err != nil || v != 1 {
		t.Fatal(v, err)
	}
	if _, err := p.parameter.ParseValue("Quiet"); err == nil {
		t.Fatal("accepted old name")
	}
}

func TestFactoryNamesRefreshAfterStateLoad(t *testing.T) {
	registry := param.NewRegistry()
	provider := &renamablePrograms{
		programTestProcessor: &programTestProcessor{recordingProcessor: &recordingProcessor{params: registry}},
		names:                []string{"Original", "Quiet"},
	}
	component := newComponent(provider)
	programs, err := newFactoryPrograms(provider, registry)
	if err != nil {
		t.Fatal(err)
	}
	component.programs = programs
	calls := 0
	programs.watchNames(provider, func(int32) { calls++ })
	data, err := component.GetState()
	if err != nil {
		t.Fatal(err)
	}
	provider.names[0] = "Restored"
	if err := component.SetState(data); err != nil {
		t.Fatal(err)
	}
	name, err := component.GetParamStringByValue(9, 0)
	if err != nil || name != "Restored" || calls != 1 {
		t.Fatal(name, calls, err)
	}
}
