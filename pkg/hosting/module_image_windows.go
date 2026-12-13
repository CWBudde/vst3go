//go:build cgo && (amd64 || arm64)

package hosting

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func openModuleImage(path string) (moduleImage, error) {
	handle, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	if err != nil {
		return moduleImage{}, err
	}
	return startModuleImage(func(name string) (uintptr, error) {
		address, err := windows.GetProcAddress(handle, name)
		if errors.Is(err, windows.ERROR_PROC_NOT_FOUND) {
			return 0, os.ErrNotExist
		}
		return address, err
	}, func() error {
		return windows.FreeLibrary(handle)
	}, "InitDll", "ExitDll", 0, true)
}
