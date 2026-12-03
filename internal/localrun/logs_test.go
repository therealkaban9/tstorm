package localrun

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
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

	seen := map[uint64]bool{}
	scanner := bufio.NewScanner(&output)
	for scanner.Scan() {
		var record struct {
			Sequence uint64 `json:"sequence"`
			Message  string `json:"message"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil || record.Message == "" {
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
	cfg.Exporters["discard"] = config.Exporter{Type: "otlp_http", Endpoint: "http://127.0.0.1:1/"}
	if err := CheckLogs(cfg); err == nil {
		t.Fatal("local run accepted a network exporter")
	}
}
