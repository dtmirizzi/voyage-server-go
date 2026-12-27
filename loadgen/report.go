package loadgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// FormatText formats a Summary as a human-readable table suitable for stdout
// or test logs.
func FormatText(s Summary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== Voyage Load Generator Report ===\n")
	if s.Target != "" {
		fmt.Fprintf(&b, "Target:      %s\n", s.Target)
	}
	fmt.Fprintf(&b, "Clients:     %d (failed: %d)\n", s.Clients, s.ClientErrors)
	fmt.Fprintf(&b, "Duration:    %.2fs\n", s.DurationMs/1000.0)
	fmt.Fprintf(&b, "Total Ops:   %d (errors: %d, error rate: %.2f%%)\n",
		s.TotalOps, s.TotalErrors, s.ErrorRate*100.0)
	fmt.Fprintf(&b, "Throughput:  %.1f ops/s\n", s.ThroughputOpsPerS)
	fmt.Fprintf(&b, "Broadcasts:  moves=%d chats=%d\n\n", s.MovesReceived, s.ChatsReceived)

	fmt.Fprintf(&b, "%-10s %7s %7s %7s %9s %9s %9s %9s %9s\n",
		"OP", "COUNT", "ERRORS", "ERR%", "P50(ms)", "P95(ms)", "P99(ms)", "MAX(ms)", "OPS/S")
	fmt.Fprintf(&b, "%s\n", strings.Repeat("-", 84))
	for _, op := range s.Operations {
		fmt.Fprintf(&b, "%-10s %7d %7d %6.2f%% %9.2f %9.2f %9.2f %9.2f %9.1f\n",
			string(op.Op),
			op.Count,
			op.Errors,
			op.ErrorRate*100.0,
			op.P50Ms,
			op.P95Ms,
			op.P99Ms,
			op.MaxMs,
			op.OpsPerSec,
		)
	}
	return b.String()
}

// WriteText writes the formatted text report to w.
func WriteText(w io.Writer, s Summary) error {
	_, err := io.WriteString(w, FormatText(s))
	return err
}

// MarshalJSON encodes a Summary as indented JSON.
func MarshalJSON(s Summary) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("loadgen: marshal report: %w", err)
	}
	return buf.Bytes(), nil
}

// WriteJSON writes a Summary as indented JSON to path, creating parent
// directories if needed.
func WriteJSON(path string, s Summary) error {
	raw, err := MarshalJSON(s)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("loadgen: create report dir %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("loadgen: write JSON report %s: %w", path, err)
	}
	return nil
}
