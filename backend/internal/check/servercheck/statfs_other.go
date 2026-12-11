//go:build !linux

package servercheck

import (
	"errors"
	"runtime"
)

// statfs is Linux only: the server type reads Linux's /proc, so on other
// systems no mount is ever read.
func statfs(string) (fsStats, error) {
	return fsStats{}, errors.New("statfs is not supported on " + runtime.GOOS)
}
