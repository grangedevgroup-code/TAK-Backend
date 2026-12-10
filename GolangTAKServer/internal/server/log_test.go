package server

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestLogValuesCannotStartANewLine(t *testing.T) {
	var out bytes.Buffer
	l := NewLogger(&out, new(slog.LevelVar))
	for _, forged := range []string{"alice\nERROR", "alice\rERROR", "alice ERROR", "alice\x1b[2K"} {
		out.Reset()
		l.Info("probe", "user", forged)
		line := strings.TrimSuffix(out.String(), "\n")
		if strings.ContainsAny(line, "\n\r\x1b") || strings.Contains(line, " ") {
			t.Errorf("value %q was written raw: %q", forged, line)
		}
	}
}
