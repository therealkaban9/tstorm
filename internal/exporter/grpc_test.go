package exporter

import (
	"testing"
	"time"
)

func TestOTLPAck(t *testing.T) {
	ok, err := otlpAck(10, 3, 42)
	if err != nil || ok.Accepted != 7 || ok.Rejected != 3 || ok.Bytes != 42 || ok.Unknown != 0 {
		t.Fatalf("partial success = %+v, %v", ok, err)
	}
	for _, rejected := range []int64{-1, 11} {
		result, err := otlpAck(10, rejected, 42)
		if err == nil || result.Unknown != 10 || result.Accepted != 0 {
			t.Fatalf("invalid partial success = %+v, %v", result, err)
		}
	}
}

func TestGRPCValidation(t *testing.T) {
	options := GRPCOptions{
		Endpoint: "localhost:4317", Timeout: time.Second, MaxInFlight: 1, MaxMessageBytes: 1024,
	}
	h, err := NewGRPC(options)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	options.Insecure, options.BearerToken = true, "secret"
	if _, err := NewGRPC(options); err == nil {
		t.Fatal("plaintext credentials were accepted")
	}
}
