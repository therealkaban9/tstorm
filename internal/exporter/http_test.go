package exporter

import (
	"net/http"
	"testing"
	"time"
)

func TestHTTPExporterValidation(t *testing.T) {
	opts := HTTPOptions{
		Endpoint: "http://localhost:9000/ingest", Timeout: time.Second, DialTimeout: time.Second,
		IdleTimeout: time.Second, MaxInFlight: 1, MaxResponseBytes: 1024,
	}
	h, err := NewHTTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	opts.Header = http.Header{"Authorization": {"Bearer secret"}}
	if _, err := NewHTTP(opts); err == nil {
		t.Fatal("plaintext credentials were accepted")
	}
	opts.Endpoint = "https://name:secret@localhost/ingest"
	if _, err := NewHTTP(opts); err == nil {
		t.Fatal("URL user info was accepted")
	}
}
