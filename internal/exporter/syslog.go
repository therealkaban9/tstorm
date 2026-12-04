package exporter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"tstorm/internal/engine"
)

type syslogConnection struct{ net.Conn }

// SyslogTCP sends pre-framed records over a bounded pool of TCP connections.
type SyslogTCP struct {
	address string
	timeout time.Duration
	dialer  net.Dialer
	slots   chan *syslogConnection
	owners  []syslogConnection
}

func NewSyslogTCP(address string, timeout, keepalive time.Duration, concurrency int) (*SyslogTCP, error) {
	if _, _, err := net.SplitHostPort(address); err != nil || timeout <= 0 || concurrency <= 0 {
		return nil, fmt.Errorf("invalid syslog TCP endpoint or limits")
	}
	sink := &SyslogTCP{
		address: address, timeout: timeout,
		dialer: net.Dialer{Timeout: timeout, KeepAlive: keepalive},
		slots:  make(chan *syslogConnection, concurrency), owners: make([]syslogConnection, concurrency),
	}
	for i := range sink.owners {
		sink.slots <- &sink.owners[i]
	}
	return sink, nil
}

func (s *SyslogTCP) Send(ctx context.Context, payload []byte, count int) (engine.ExportResult, error) {
	if count <= 0 || len(payload) == 0 {
		return engine.ExportResult{}, fmt.Errorf("syslog export requires a nonempty frame batch")
	}
	deadline := time.Now().Add(s.timeout)
	if callerDeadline, ok := ctx.Deadline(); ok && callerDeadline.Before(deadline) {
		deadline = callerDeadline
	}
	var slot *syslogConnection
	select {
	case slot = <-s.slots:
	default:
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case slot = <-s.slots:
		case <-ctx.Done():
			return engine.ExportResult{}, ctx.Err()
		case <-timer.C:
			return engine.ExportResult{}, context.DeadlineExceeded
		}
	}
	defer func() { s.slots <- slot }()
	if err := ctx.Err(); err != nil {
		return engine.ExportResult{}, err
	}
	if !time.Now().Before(deadline) {
		return engine.ExportResult{}, context.DeadlineExceeded
	}
	if slot.Conn == nil {
		dialContext, cancel := context.WithDeadline(ctx, deadline)
		conn, err := s.dialer.DialContext(dialContext, "tcp", s.address)
		cancel()
		if err != nil {
			return engine.ExportResult{}, fmt.Errorf("dial syslog TCP receiver: %w", err)
		}
		slot.Conn = conn
	}
	if err := slot.SetWriteDeadline(deadline); err != nil {
		closeErr := slot.Close()
		slot.Conn = nil
		return engine.ExportResult{}, errors.Join(err, closeErr)
	}
	var stop func() bool
	var deadlineApplied chan struct{}
	if ctx.Done() != nil {
		deadlineApplied = make(chan struct{})
		stop = context.AfterFunc(ctx, func() {
			_ = slot.SetWriteDeadline(time.Now()) // The original bounded deadline remains in effect on error.
			close(deadlineApplied)
		})
	}
	n, err := slot.Write(payload)
	if stop != nil && !stop() {
		<-deadlineApplied
	}
	if err == nil && n != len(payload) {
		err = io.ErrShortWrite
	}
	result := engine.ExportResult{Unknown: count, Bytes: int64(n)}
	if err != nil {
		closeErr := slot.Close()
		slot.Conn = nil
		return result, errors.Join(fmt.Errorf("write syslog TCP batch: %w", err), ctx.Err(), closeErr)
	}
	return result, nil
}

// Close releases every connection after the owning workers have drained.
func (s *SyslogTCP) Close(context.Context) error {
	var failures []error
	for i := range s.owners {
		slot := &s.owners[i]
		if slot.Conn != nil {
			failures = append(failures, slot.Close())
			slot.Conn = nil
		}
	}
	return errors.Join(failures...)
}
