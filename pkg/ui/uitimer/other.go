//go:build !windows && !darwin

package uitimer

import "time"

func start(time.Duration, func()) (func(), error) { return nil, ErrUnsupported }
