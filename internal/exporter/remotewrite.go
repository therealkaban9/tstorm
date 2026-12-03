package exporter

import (
	"net/http"
	"strings"
)

// NewRemoteWriteHTTP configures the mandatory headers for Remote Write 1.0.
// Callers pass a protobuf payload compressed with Snappy block encoding.
func NewRemoteWriteHTTP(options HTTPOptions) (*HTTP, error) {
	headers := options.Header.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	for name := range headers {
		if strings.EqualFold(name, "Content-Type") || strings.EqualFold(name, "Content-Encoding") ||
			strings.EqualFold(name, "X-Prometheus-Remote-Write-Version") {
			delete(headers, name)
		}
	}
	headers.Set("Content-Type", "application/x-protobuf")
	headers.Set("Content-Encoding", "snappy")
	headers.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
	if headers.Get("User-Agent") == "" {
		headers.Set("User-Agent", "tstorm")
	}
	options.Header = headers
	return NewHTTP(options)
}
