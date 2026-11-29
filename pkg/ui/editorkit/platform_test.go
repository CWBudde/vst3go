package editorkit

import (
	"runtime"
	"testing"

	"github.com/cwbudde/vst3go/pkg/plugin"
	"github.com/cwbudde/vst3go/pkg/ui/native"
)

type blank struct{}

func (blank) LogicalSize() plugin.EditorSize { return plugin.EditorSize{Width: 10, Height: 10} }
func (blank) Paint(*Frame)                   {}
func (blank) Event(*Kit, native.Event) bool  { return false }

// TestSupportsPlatform: a host must only be offered the parent type this OS
// can open, never all three.
func TestSupportsPlatform(t *testing.T) {
	own := map[string]plugin.EditorPlatform{"linux": plugin.EditorX11EmbedWindowID,
		"windows": plugin.EditorHWND, "darwin": plugin.EditorNSView}[runtime.GOOS]
	all := []plugin.EditorPlatform{plugin.EditorX11EmbedWindowID, plugin.EditorHWND, plugin.EditorNSView}
	v := New(plugin.EditorContext{}, blank{}, Options{})
	only := New(plugin.EditorContext{}, blank{}, Options{Platforms: []plugin.EditorPlatform{plugin.EditorHWND}})
	for _, p := range all {
		if got := v.SupportsPlatform(p); got != (p == own) {
			t.Errorf("SupportsPlatform(%s) = %v on %s", p, got, runtime.GOOS)
		}
		restricted := p == plugin.EditorHWND && own == plugin.EditorHWND
		if got := only.SupportsPlatform(p); got != restricted {
			t.Errorf("restricted SupportsPlatform(%s) = %v on %s", p, got, runtime.GOOS)
		}
	}
}
