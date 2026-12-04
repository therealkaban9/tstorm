//go:build integration

package exporter

import (
	"bytes"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func BenchmarkSyslogTCP(b *testing.B) {
	listener, err := (&net.ListenConfig{}).Listen(b.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	sink, err := NewSyslogTCP(listener.Addr().String(), 2*time.Second, time.Second, 4)
	if err != nil {
		_ = listener.Close()
		b.Fatal(err)
	}
	done := make(chan struct{})
	var receivers sync.WaitGroup
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			receivers.Go(func() {
				_, _ = io.Copy(io.Discard, conn)
				_ = conn.Close()
			})
		}
	}()
	defer func() {
		if err := sink.Close(b.Context()); err != nil {
			b.Error(err)
		}
		if err := listener.Close(); err != nil {
			b.Error(err)
		}
		<-done
		receivers.Wait()
	}()
	const records = 128
	payload := bytes.Repeat([]byte("63 <14>1 2026-01-01T00:00:00Z tstorm app - - - synthetic heartbeat"), records)
	if _, err := sink.Send(b.Context(), payload, records); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := sink.Send(b.Context(), payload, records); err != nil {
				b.Error(err)
				return
			}
		}
	})
	b.StopTimer()
	b.ReportMetric(float64(b.N*records)/b.Elapsed().Seconds(), "records/s")
}
