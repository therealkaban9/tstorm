//go:build e2e && (darwin || linux)

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSIGTERMDrainsLocalLogs(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	binary := filepath.Join(dir, "tstorm")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	input, err := os.ReadFile("../../configs/examples/logs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	input = bytes.Replace(input, []byte("discard: {type: discard}"), []byte("discard: {type: stdout}"), 1)
	reportPath := filepath.Join(dir, "report.json")
	input = fmt.Appendf(input, "report: {enabled: true, interval: 20ms, output: %q}\n", reportPath)
	config := filepath.Join(dir, "logs.yaml")
	if err := os.WriteFile(config, input, 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := os.Create(filepath.Join(dir, "output.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = output.Close() }()

	var stderr bytes.Buffer
	run := exec.CommandContext(ctx, binary, "run", "logs", "--config", config, "--duration", "20s", "--rate", "1000")
	run.Stdout, run.Stderr = output, &stderr
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- run.Wait()
	}()
	defer func() {
		cancel()
		for range done {
		}
	}()

	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	ready := time.NewTimer(5 * time.Second)
	defer ready.Stop()
	for {
		select {
		case err := <-done:
			t.Fatalf("run exited before producing logs: %v\n%s", err, &stderr)
		case <-ready.C:
			t.Fatal("run did not produce logs")
		case <-ticker.C:
			info, err := output.Stat()
			if err != nil {
				t.Fatal(err)
			}
			if info.Size() == 0 {
				continue
			}
		}
		break
	}

	if err := run.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 130 {
			t.Fatalf("SIGTERM result = %v; stderr = %s", err, &stderr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SIGTERM did not finish within the drain budget")
	}
	var report struct {
		Accepted   int    `json:"accepted"`
		Remaining  int    `json:"remaining"`
		ExitReason string `json:"exit_reason"`
	}
	if err := json.NewDecoder(&stderr).Decode(&report); err != nil || report.Accepted == 0 || report.Remaining != 0 || report.ExitReason != "interrupted" {
		t.Fatalf("final report = %+v, error = %v", report, err)
	}
	data, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &report); err != nil || report.Accepted == 0 || report.ExitReason != "interrupted" {
		t.Fatalf("persisted report = %+v, error = %v", report, err)
	}

}
