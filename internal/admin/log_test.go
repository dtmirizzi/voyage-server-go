package admin

import (
	"encoding/json"
	"io"
	"log"
	"testing"
)

// What the process logs is what the Log tab reads, as a bare list of lines.
func TestLogTabShowsTheServersLog(t *testing.T) {
	a := signedInAPI(t, Config{}, nil, nil)
	logger := log.New(io.MultiWriter(io.Discard, a.s.LogWriter()), "", log.LstdFlags)
	logger.Print("INFO channel server listening world=0")
	logger.Print("WARN accept failed")
	logger.Print("ERROR could not save the character\n\n  at somewhere")

	var lines []logLine
	if err := json.Unmarshal(a.raw("GET", "/api/log", "").Body.Bytes(), &lines); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range lines {
		got = append(got, l.Level+"|"+l.Text)
	}
	want := []string{
		"log|INFO channel server listening world=0",
		"warn|WARN accept failed",
		"error|ERROR could not save the character",
		"error|  at somewhere",
	}
	if len(got) < len(want) {
		t.Fatalf("lines: %q", got)
	}
	got = got[len(got)-len(want):]
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: %q, want %q", i, got[i], want[i])
		}
	}
}
