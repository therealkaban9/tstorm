//go:build darwin || linux

package report

import (
	"runtime"
	"syscall"
)

func peakRSS() uint64 {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil || usage.Maxrss < 0 {
		return 0
	}
	bytes := uint64(usage.Maxrss)
	if runtime.GOOS == "linux" {
		bytes *= 1024
	}
	return bytes
}
