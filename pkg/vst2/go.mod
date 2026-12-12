module github.com/cwbudde/vst3go/pkg/vst2

go 1.26.0

require (
	github.com/cwbudde/vst2 v0.0.0
	github.com/cwbudde/vst3go v0.2.1-0.20261212005136-ba048319f7a9
)

require (
	github.com/ebitengine/purego v0.11.3 // indirect
	golang.org/x/sys v0.50.0 // indirect
	pipelined.dev/pipe v0.10.0 // indirect
	pipelined.dev/signal v0.10.0 // indirect
)

replace github.com/cwbudde/vst2 => ../../../vst2
