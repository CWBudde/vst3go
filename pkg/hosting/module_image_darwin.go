//go:build cgo && (amd64 || arm64)

package hosting

import (
	"errors"
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

type coreFoundation struct {
	createURL  func(uintptr, string, int, uint8) uintptr
	create     func(uintptr, uintptr) uintptr
	load       func(uintptr) uint8
	release    func(uintptr)
	makeString func(uintptr, string, uint32) uintptr
	getSymbol  func(uintptr, uintptr) uintptr
}

var loadCoreFoundation = sync.OnceValues(func() (coreFoundation, error) {
	library, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return coreFoundation{}, err
	}
	var cf coreFoundation
	purego.RegisterLibFunc(&cf.createURL, library, "CFURLCreateFromFileSystemRepresentation")
	purego.RegisterLibFunc(&cf.create, library, "CFBundleCreate")
	purego.RegisterLibFunc(&cf.load, library, "CFBundleLoadExecutable")
	purego.RegisterLibFunc(&cf.release, library, "CFRelease")
	purego.RegisterLibFunc(&cf.makeString, library, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&cf.getSymbol, library, "CFBundleGetFunctionPointerForName")
	return cf, nil
})

func openModuleImage(path string) (moduleImage, error) {
	cf, err := loadCoreFoundation()
	if err != nil {
		return moduleImage{}, err
	}
	url := cf.createURL(0, path, len(path), 1)
	if url == 0 {
		return moduleImage{}, errors.New("CFURLCreateFromFileSystemRepresentation failed")
	}
	defer cf.release(url)
	bundle := cf.create(0, url)
	if bundle == 0 {
		return moduleImage{}, errors.New("CFBundleCreate failed")
	}
	if cf.load(bundle) == 0 {
		cf.release(bundle)
		return moduleImage{}, errors.New("CFBundleLoadExecutable failed")
	}
	return startModuleImage(func(name string) (uintptr, error) {
		const utf8 = 0x08000100
		symbol := cf.makeString(0, name, utf8)
		if symbol == 0 {
			return 0, fmt.Errorf("CFStringCreateWithCString failed for %q", name)
		}
		defer cf.release(symbol)
		address := cf.getSymbol(bundle, symbol)
		if address == 0 {
			return 0, fmt.Errorf("bundle symbol %q not found", name)
		}
		return address, nil
	}, func() error {
		// CFBundleCreate can return a shared bundle. Release this host's
		// reference so other clients can keep using the executable.
		cf.release(bundle)
		return nil
	}, "bundleEntry", "bundleExit", bundle, false)
}
