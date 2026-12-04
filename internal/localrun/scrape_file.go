package localrun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"tstorm/internal/telemetry/metrics"
)

type snapshotFile struct {
	path    string
	format  metrics.TextFormat
	payload []byte
}

func (s *snapshotFile) PublishBounded(families []metrics.FamilySnapshot, maxBytes int64) error {
	data, err := metrics.AppendText(s.payload[:0], families, s.format)
	if err != nil {
		return err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return fmt.Errorf("file snapshot exceeds configured payload limit")
	}
	s.payload = data
	file, err := os.CreateTemp(filepath.Dir(s.path), ".tstorm-metrics-*")
	if err != nil {
		return fmt.Errorf("create metrics snapshot: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }() // Only the writer owns the temporary file.
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write metrics snapshot: %w", err)
	}
	if err := os.Rename(file.Name(), s.path); err != nil {
		return fmt.Errorf("publish metrics snapshot: %w", err)
	}
	return nil
}
