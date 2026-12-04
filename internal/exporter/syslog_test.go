package exporter

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestSyslogTCPCancelsBlockedWrite(t *testing.T) {
	sink, err := NewSyslogTCP("127.0.0.1:1514", time.Second, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	sender, receiver := net.Pipe()
	defer func() { _ = receiver.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	sink.owners[0].Conn = &notifyingWriter{Conn: sender, started: started}
	finished := make(chan error, 1)
	go func() {
		_, err := sink.Send(ctx, []byte("frame"), 1)
		finished <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("sender did not enter Write")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("write error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked write did not cancel")
	}
}

type notifyingWriter struct {
	net.Conn
	started chan struct{}
}

func (w *notifyingWriter) Write(payload []byte) (int, error) {
	close(w.started)
	return w.Conn.Write(payload)
}

func TestSyslogUDPRejectsInvalidDatagrams(t *testing.T) {
	sink, err := NewSyslogUDP("127.0.0.1:1514", time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range []struct{ size, records int }{{1, 2}, {SyslogMaxDatagram + 1, 1}} {
		result, err := sink.Send(t.Context(), make([]byte, spec.size), spec.records)
		if err == nil || result.Rejected != spec.records || result.Bytes != 0 {
			t.Fatalf("invalid datagram result=%+v err=%v", result, err)
		}
	}
}
