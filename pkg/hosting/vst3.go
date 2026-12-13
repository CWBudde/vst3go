//go:build cgo && (amd64 || arm64) && (linux || windows || darwin)

// Package hosting loads native VST3 audio effects.
//
// Based on vst3go-plugins/internal/hosting at 508d8953. Keep all control
// operations on a single locked OS thread. Callers must isolate unfamiliar
// plug-ins in a worker process. A faulty native module can crash its host.
package hosting

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/cwbudde/vst3go/pkg/bundle"
)

// ClassID is a VST3 class identifier in platform-independent byte order.
type ClassID [16]byte

func (id ClassID) String() string { return strings.ToUpper(hex.EncodeToString(id[:])) }

// VST3Class describes a component class the module can instantiate.
type VST3Class struct {
	ID   ClassID
	Name string
}

// VST3Module is one lease on a loaded VST3 module. Open it and manage its
// children and parameters from the platform's plug-in control thread. A
// VST3Module must not be copied.
type VST3Module struct {
	module   *loadedVST3
	children int
}

type loadedVST3 struct {
	path    string
	image   moduleImage
	factory *vst3Object
	classes []VST3Class
	refs    int
}

var moduleCache = struct {
	sync.Mutex
	byPath map[string]*loadedVST3
}{byPath: make(map[string]*loadedVST3)}

// OpenVST3 loads a native VST3 bundle, or its module binary on Linux or Windows.
func OpenVST3(path string) (*VST3Module, error) {
	path, err := canonicalModulePath(path)
	if err != nil {
		return nil, err
	}
	moduleCache.Lock()
	defer moduleCache.Unlock()
	if module := moduleCache.byPath[path]; module != nil {
		module.refs++
		return &VST3Module{module: module}, nil
	}

	image, err := openModuleImage(path)
	if err != nil {
		return nil, fmt.Errorf("open VST3 module %q: %w", path, err)
	}
	module := &loadedVST3{path: path, image: image, refs: 1}
	if err := module.discover(); err != nil {
		return nil, errors.Join(err, module.close())
	}
	moduleCache.byPath[path] = module
	return &VST3Module{module: module}, nil
}

func canonicalModulePath(path string) (string, error) {
	if path == "" {
		return "", errors.New("VST3 module path is empty")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		if !info.IsDir() {
			return "", fmt.Errorf("expected a macOS VST3 bundle directory: %q", path)
		}
		return path, nil
	}
	if info.IsDir() {
		layout, err := bundle.For(filepath.Base(path), runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return "", err
		}
		path, err = filepath.EvalSymlinks(layout.BinaryPath(filepath.Dir(path)))
		if err != nil {
			return "", err
		}
	}
	return path, nil
}

// Classes reports audio component classes in factory order.
func (m *VST3Module) Classes() []VST3Class {
	if m.module == nil {
		return nil
	}
	return append([]VST3Class(nil), m.module.classes...)
}

func (m *VST3Module) Close() error {
	if m.children > 0 {
		return errors.New("close VST3 module with live children")
	}
	if m.module == nil {
		return nil
	}
	moduleCache.Lock()
	defer moduleCache.Unlock()
	module := m.module
	m.module = nil
	module.refs--
	if module.refs > 0 {
		return nil
	}
	delete(moduleCache.byPath, module.path)
	return module.close()
}

func (m *loadedVST3) discover() error {
	address, err := m.image.symbol("GetPluginFactory")
	if err != nil {
		return fmt.Errorf("VST3 GetPluginFactory: %w", err)
	}
	getFactory := nativeFunction[func() *vst3Object](address)
	factory := getFactory()
	if factory == nil {
		return errors.New("VST3 GetPluginFactory returned no factory")
	}
	m.factory = factory
	count := method[func(*vst3Object) int32](factory, factoryCountClasses)(factory)
	if count < 0 {
		return fmt.Errorf("VST3 factory returned invalid class count %d", count)
	}
	info := method[func(*vst3Object, int32, *nativeClassInfo) int32](factory, factoryGetClassInfo)
	for index := range count {
		var class nativeClassInfo
		if result := info(factory, index, &class); result != 0 {
			return failedCall("IPluginFactory.getClassInfo", result)
		}
		if asciiString(class.category[:]) == "Audio Module Class" {
			m.classes = append(m.classes, VST3Class{
				ID:   platformID(class.cid),
				Name: asciiString(class.name[:]),
			})
		}
	}
	if len(m.classes) == 0 {
		return errors.New("VST3 module exposes no audio component classes")
	}
	return nil
}

func (m *loadedVST3) close() error {
	release(m.factory)
	return m.image.close()
}

func asciiString(text []byte) string {
	before, _, _ := bytes.Cut(text, []byte{0})
	return string(before)
}
