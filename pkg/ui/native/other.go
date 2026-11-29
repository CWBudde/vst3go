//go:build !linux && !windows && !darwin

package native

func openBackend(*Window, Platform, uintptr, Options) (backend, error) { return nil, ErrUnsupported }
