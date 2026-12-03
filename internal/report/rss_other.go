//go:build !darwin && !linux

package report

func peakRSS() uint64 { return 0 }
