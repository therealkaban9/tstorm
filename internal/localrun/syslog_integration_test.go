//go:build integration

package localrun

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"tstorm/internal/config"
)

func TestSyslogTCPFramesAndConnectionReuse(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	input, err := os.ReadFile("../../configs/examples/logs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(input), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Duration = 100 * time.Millisecond
	cfg.Runtime.Workers = 1
	cfg.Exporters["discard"] = config.Exporter{Type: "syslog_tcp", Encoding: "syslog", Endpoint: listener.Addr().String()}
	generator := cfg.Generators["logs"]
	generator.Styles = []config.Style{{Name: "syslog", Weight: 1}}
	generator.Severity = map[string]float64{"warn": 1}
	cfg.Generators["logs"] = generator

	type reception struct {
		count int
		err   error
	}
	read := func() (int, error) {
		conn, err := listener.Accept()
		if err != nil {
			return 0, err
		}
		defer func() { _ = conn.Close() }()
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			return 0, err
		}
		reader := bufio.NewReader(conn)
		for count := 0; ; count++ {
			prefix, err := reader.ReadString(' ')
			if errors.Is(err, io.EOF) && prefix == "" {
				return count, nil
			}
			if err != nil {
				return count, err
			}
			size, err := strconv.Atoi(strings.TrimSuffix(prefix, " "))
			if err != nil || size > 1024 || size <= 0 {
				return count, fmt.Errorf("invalid length %q", prefix)
			}
			frame := make([]byte, size)
			if _, err := io.ReadFull(reader, frame); err != nil {
				return count, err
			}
			if !bytes.HasPrefix(frame, []byte("<12>1 ")) {
				return count, fmt.Errorf("invalid frame %q", frame)
			}
		}
	}
	received := make(chan reception, 1)
	go func() {
		count, err := read()
		received <- reception{count, err}
	}()
	report, err := RunLogs(t.Context(), cfg, io.Discard)
	if err != nil || report.Scheduled < 2 || report.Unknown != report.Scheduled || report.Accepted != 0 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	select {
	case got := <-received:
		if got.err != nil || uint64(got.count) != report.Scheduled {
			t.Fatalf("received=%+v, scheduled=%d", got, report.Scheduled)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("receiver did not finish")
	}
}
