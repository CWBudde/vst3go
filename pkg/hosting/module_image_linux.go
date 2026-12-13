//go:build cgo && (amd64 || arm64)

package hosting

import "github.com/ebitengine/purego"

func openModuleImage(path string) (moduleImage, error) {
	handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return moduleImage{}, err
	}
	return startModuleImage(func(name string) (uintptr, error) {
		return purego.Dlsym(handle, name)
	}, func() error {
		return purego.Dlclose(handle)
	}, "ModuleEntry", "ModuleExit", handle, false)
}
