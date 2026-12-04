package localrun

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tstorm/internal/config"
)

func TestRunLogsWritesBoundedNDJSON(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/logs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Duration = 20 * time.Millisecond
	cfg.Runtime.Workers = 2
	generator := cfg.Generators["logs"]
	generator.MessageSize = config.MessageSize{Distribution: "constant", MinBytes: 128, MaxBytes: 128}
	generator.Severity = map[string]float64{"warn": 1}
	cfg.Generators["logs"] = generator
	cfg.Report.Enabled = true
	cfg.Report.Output = filepath.Join(t.TempDir(), "report.json")
	cfg.Profiles["local"] = config.Profile{Type: "constant", Rate: 1000}
	cfg.Exporters["discard"] = config.Exporter{Type: "stdout"}
	cfg.Pipelines[0].Batch.MaxItems = 3

	var output bytes.Buffer
	got, err := RunLogs(t.Context(), cfg, &output)
	if err != nil {
		t.Fatal(err)
	}
	if got.Accepted < 19 || got.Accepted != got.Generated || got.Accepted != got.Scheduled ||
		got.Unknown != 0 || got.Missed != 0 || got.Evicted != 0 || got.Remaining != 0 || got.Bytes != uint64(output.Len()) {
		t.Fatalf("report=%+v output bytes=%d", got, output.Len())
	}

	contents, err := os.ReadFile(cfg.Report.Output)
	if err != nil {
		t.Fatal(err)
	}
	var saved Result
	if err := json.Unmarshal(contents, &saved); err != nil || saved.ExitReason != "completed" ||
		saved.Accepted != got.Accepted || saved.TargetRate == nil || *saved.TargetRate != 1000 ||
		saved.Resources.PeakGoroutines == 0 || saved.ExportP99NS == 0 || saved.ExportAttempts == 0 {
		t.Fatalf("invalid saved report: %+v, %v", saved, err)
	}

	seen := map[uint64]bool{}
	scanner := bufio.NewScanner(&output)
	for scanner.Scan() {
		var record struct {
			Sequence uint64 `json:"sequence"`
			Message  string `json:"message"`
			Level    string `json:"level"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil || len(record.Message) != 128 || record.Level != "WARN" {
			t.Fatalf("record=%+v err=%v line=%s", record, err, scanner.Bytes())
		}
		if seen[record.Sequence] {
			t.Fatalf("duplicate sequence %d", record.Sequence)
		}
		seen[record.Sequence] = true
	}
	if err := scanner.Err(); err != nil || len(seen) != int(got.Accepted) {
		t.Fatalf("records=%d accepted=%d err=%v", len(seen), got.Accepted, err)
	}
}

func TestCheckLogsRefusesNetworkExporter(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/logs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Exporters["discard"] = config.Exporter{Type: "loki", Endpoint: "http://127.0.0.1:1/"}
	if err := CheckLogs(cfg); err == nil {
		t.Fatal("local run accepted a network exporter")
	}
}
