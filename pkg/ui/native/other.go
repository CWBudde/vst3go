//go:build !linux && !windows && !darwin

package native

const backendPlatform Platform = ""

func openBackend(*Window, Platform, uintptr, Options) (backend, error) { return nil, ErrUnsupported }
