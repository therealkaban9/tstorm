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

// SyslogMaxDatagram is the interoperable IPv4 message size from RFC 5426.
const SyslogMaxDatagram = 480

type syslogConnection struct{ net.Conn }

// Syslog sends messages over a bounded pool of sockets.
type Syslog struct {
	address string
	network string
	timeout time.Duration
	dialer  net.Dialer
	slots   chan *syslogConnection
	owners  []syslogConnection
}

func NewSyslogTCP(address string, timeout, keepalive time.Duration, concurrency int) (*Syslog, error) {
	return newSyslog("tcp", address, timeout, keepalive, concurrency)
}

func NewSyslogUDP(address string, timeout time.Duration, concurrency int) (*Syslog, error) {
	return newSyslog("udp", address, timeout, 0, concurrency)
}

func newSyslog(network, address string, timeout, keepalive time.Duration, concurrency int) (*Syslog, error) {
	if _, _, err := net.SplitHostPort(address); err != nil || timeout <= 0 || concurrency <= 0 {
		return nil, fmt.Errorf("invalid syslog socket endpoint or limits")
	}
	sink := &Syslog{
		address: address, network: network, timeout: timeout,
		dialer: net.Dialer{Timeout: timeout, KeepAlive: keepalive},
		slots:  make(chan *syslogConnection, concurrency), owners: make([]syslogConnection, concurrency),
	}
	for i := range sink.owners {
		sink.slots <- &sink.owners[i]
	}
	return sink, nil
}

func (s *Syslog) Send(ctx context.Context, payload []byte, count int) (engine.ExportResult, error) {
	if count <= 0 || len(payload) == 0 {
		return engine.ExportResult{}, fmt.Errorf("syslog export requires a nonempty frame batch")
	}
	if s.network == "udp" && (count != 1 || len(payload) > SyslogMaxDatagram) {
		return engine.ExportResult{Rejected: count}, fmt.Errorf("syslog UDP requires one message of at most %d bytes", SyslogMaxDatagram)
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
		conn, err := s.dialer.DialContext(dialContext, s.network, s.address)
		cancel()
		if err != nil {
			return engine.ExportResult{}, fmt.Errorf("dial syslog receiver: %w", err)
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
		return result, errors.Join(fmt.Errorf("write syslog batch: %w", err), ctx.Err(), closeErr)
	}
	return result, nil
}

// Close releases every connection after the owning workers have drained.
func (s *Syslog) Close(context.Context) error {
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
