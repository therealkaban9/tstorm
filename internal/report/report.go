package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Metadata records run parameters without retaining configuration secrets.
type Metadata struct {
	Scenario     string    `json:"scenario"`
	Seed         int64     `json:"seed"`
	ConfigSHA256 string    `json:"config_sha256"`
	StartedAt    time.Time `json:"started_at"`
	FinishedAt   time.Time `json:"finished_at"`
	ElapsedMS    int64     `json:"elapsed_ms"`
	ExitReason   string    `json:"exit_reason"`
}

func NewMetadata(scenario string, seed int64, effectiveConfig []byte, start time.Time) Metadata {
	hash := sha256.Sum256(effectiveConfig)
	return Metadata{Scenario: scenario, Seed: seed, ConfigSHA256: hex.EncodeToString(hash[:]), StartedAt: start}
}

func (m *Metadata) Finish(at time.Time, err error, drainTimedOut bool) {
	m.FinishedAt = at
	m.ElapsedMS = at.Sub(m.StartedAt).Milliseconds()
	switch {
	case drainTimedOut:
		m.ExitReason = "shutdown_timeout"
	case errors.Is(err, context.Canceled):
		m.ExitReason = "interrupted"
	case err != nil:
		m.ExitReason = "failed"
	default:
		m.ExitReason = "completed"
	}
}

// WriteFile writes JSON atomically so a failed run cannot leave a partial report.
func WriteFile(path string, value any) (err error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".tstorm-report-*")
	if err != nil {
		return fmt.Errorf("create report: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }() // The temporary path is owned by this invocation.
	if err := json.NewEncoder(file).Encode(value); err != nil {
		return errors.Join(fmt.Errorf("encode report: %w", err), file.Close())
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close report: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("publish report: %w", err)
	}
	return nil
}
