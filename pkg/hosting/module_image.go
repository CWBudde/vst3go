//go:build cgo && (amd64 || arm64) && (linux || windows || darwin)

package hosting

import (
	"errors"
	"fmt"
	"os"
)

type moduleImage struct {
	symbol func(string) (uintptr, error)
	unload func() error
	depart func() bool
}

func startModuleImage(lookup func(string) (uintptr, error), unload func() error, enter, exit string, context uintptr, optionalEntry bool) (moduleImage, error) {
	image := moduleImage{symbol: lookup, unload: unload}
	entry, err := lookup(enter)
	if err != nil && !(optionalEntry && errors.Is(err, os.ErrNotExist)) {
		return moduleImage{}, errors.Join(fmt.Errorf("VST3 %s: %w", enter, err), unload())
	}
	exitAddress, err := lookup(exit)
	if err != nil && !(optionalEntry && errors.Is(err, os.ErrNotExist)) {
		return moduleImage{}, errors.Join(fmt.Errorf("VST3 %s: %w", exit, err), unload())
	}
	var accepted bool
	if entry == 0 {
		accepted = true
	} else if context == 0 {
		accepted = nativeFunction[func() bool](entry)()
	} else {
		accepted = nativeFunction[func(uintptr) bool](entry)(context)
	}
	if !accepted {
		return moduleImage{}, errors.Join(fmt.Errorf("VST3 %s rejected module initialization", enter), unload())
	}
	if exitAddress != 0 {
		image.depart = nativeFunction[func() bool](exitAddress)
	}
	return image, nil
}

func (image moduleImage) close() error {
	var err error
	if image.depart != nil && !image.depart() {
		err = errors.New("VST3 module rejected shutdown")
	}
	return errors.Join(err, image.unload())
}
