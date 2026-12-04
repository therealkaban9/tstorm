package logs

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

var styles = []string{
	"java.log4j", "java.logback", "java.stacktrace", "json", "logfmt",
	"nginx.access.combined", "nginx.access.common", "nginx.access.json", "nginx.error",
	"python.celery", "python.traceback", "python.worker", "syslog",
}

// StyleNames returns the implemented synthetic body formats.
func StyleNames() []string { return slices.Clone(styles) }

type StyleWeight struct {
	Name   string
	Weight float64
}

// Styles selects a format deterministically by sequence, independent of workers.
type Styles struct {
	weights []StyleWeight
	total   float64
}

func NewStyles(weights []StyleWeight) (Styles, error) {
	if len(weights) == 0 {
		weights = []StyleWeight{{"json", 1}}
	}
	return newWeights(weights, styles)
}

// NewSeverities compiles a deterministic severity distribution.
func NewSeverities(weights map[string]float64) (Styles, error) {
	if len(weights) == 0 {
		return Styles{weights: []StyleWeight{{"INFO", 1}}, total: 1}, nil
	}
	names := []string{"DEBUG", "ERROR", "FATAL", "INFO", "TRACE", "WARN"}
	ordered := make([]StyleWeight, 0, len(weights))
	seen := 0
	for _, name := range names {
		weight, ok := weights[strings.ToLower(name)]
		if !ok {
			continue
		}
		seen++
		if weight != 0 {
			ordered = append(ordered, StyleWeight{name, weight})
		}
	}
	if seen != len(weights) {
		return Styles{}, fmt.Errorf("unknown log severity")
	}
	return newWeights(ordered, names)
}

func newWeights(weights []StyleWeight, names []string) (Styles, error) {
	var s Styles
	seen := make(map[string]bool, len(weights))
	for _, entry := range weights {
		if _, ok := slices.BinarySearch(names, entry.Name); !ok || seen[entry.Name] || !(entry.Weight > 0) || math.IsInf(entry.Weight, 0) {
			return Styles{}, fmt.Errorf("invalid log name or weight for %q", entry.Name)
		}
		seen[entry.Name] = true
		s.total += entry.Weight
		s.weights = append(s.weights, StyleWeight{entry.Name, s.total})
	}
	if s.total <= 0 || math.IsInf(s.total, 0) {
		return Styles{}, fmt.Errorf("combined log weight must be positive and finite")
	}
	return s, nil
}

func (s Styles) Select(seed, sequence uint64) string {
	if len(s.weights) == 0 {
		return "INFO"
	}
	if len(s.weights) == 1 {
		return s.weights[0].Name
	}
	unit := sequenceUnit(seed, sequence)
	index := sort.Search(len(s.weights), func(i int) bool { return s.weights[i].Weight > unit*s.total })
	return s.weights[min(index, len(s.weights)-1)].Name
}

func sequenceUnit(seed, sequence uint64) float64 {
	z := seed + (sequence+1)*0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return float64((z^(z>>31))>>11) / (1 << 53)
}

// AppendBody appends one synthetic log body. Multiline output is a single record.
func AppendBody(dst []byte, style string, record Record) []byte {
	stamp := record.Timestamp.UTC()
	switch style {
	case "nginx.access.common", "nginx.access.combined":
		dst = append(dst, "192.0.2.1 - - ["...)
		dst = stamp.AppendFormat(dst, "02/Jan/2006:15:04:05 -0700")
		dst = append(dst, `] "GET /items/`...)
		dst = strconv.AppendUint(dst, record.Sequence%1024, 10)
		dst = append(dst, ` HTTP/1.1" 200 512`...)
		if style == "nginx.access.combined" {
			dst = append(dst, ` "-" "tstorm"`...)
		}
	case "nginx.access.json":
		dst = append(dst, `{"remote_addr":"192.0.2.1","method":"GET","status":200,"request_id":`...)
		dst = strconv.AppendUint(dst, record.Sequence, 10)
		dst = append(dst, '}')
	case "nginx.error":
		dst = stamp.AppendFormat(dst, "2006/01/02 15:04:05")
		dst = append(dst, " [error] 42#42: *1 upstream timed out, client: 192.0.2.1"...)
	case "python.worker", "python.celery":
		dst = stamp.AppendFormat(dst, "2006-01-02 15:04:05,000")
		if style == "python.celery" {
			dst = append(dst, " [INFO/ForkPoolWorker-1] Task jobs.sync["...)
			dst = strconv.AppendUint(dst, record.Sequence, 10)
			return append(dst, "] succeeded in 0.003s"...)
		}
		dst = append(dst, " INFO worker "...)
		dst = append(dst, record.Message...)
	case "python.traceback":
		dst = append(dst, "Traceback (most recent call last):\n  File \"worker.py\", line 41, in handle\n    process(item)\nRuntimeError: synthetic failure"...)
	case "java.logback", "java.log4j":
		dst = stamp.AppendFormat(dst, "2006-01-02 15:04:05.000")
		if style == "java.logback" {
			dst = append(dst, " [worker-1] INFO app.Worker - "...)
		} else {
			dst = append(dst, " INFO [worker-1] app.Worker - "...)
		}
		dst = append(dst, record.Message...)
	case "java.stacktrace":
		dst = append(dst, "java.lang.IllegalStateException: synthetic failure\n\tat app.Worker.handle(Worker.java:41)\nCaused by: java.io.IOException: synthetic timeout\n\tat app.Client.call(Client.java:19)"...)
	case "logfmt":
		dst = append(dst, "level=info msg="...)
		dst = strconv.AppendQuote(dst, record.Message)
		dst = append(dst, " sequence="...)
		dst = strconv.AppendUint(dst, record.Sequence, 10)
	case "syslog":
		priority := 14
		switch record.Level {
		case "TRACE", "DEBUG":
			priority = 15
		case "WARN":
			priority = 12
		case "ERROR":
			priority = 11
		case "FATAL":
			priority = 10
		}
		dst = append(dst, '<')
		dst = strconv.AppendInt(dst, int64(priority), 10)
		dst = append(dst, ">1 "...)
		dst = stamp.AppendFormat(dst, time.RFC3339)
		dst = append(dst, " tstorm app - - - "...)
		dst = append(dst, record.Message...)
	default:
		dst = append(dst, record.Message...)
	}
	return dst
}
