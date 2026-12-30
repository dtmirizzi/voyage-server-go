package admin

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The server's log as the Log tab shows it. Port of net/server/admin/AdminLog.java.

const (
	logKeep    = 5000
	logLineMax = 4000
)

var (
	logError = regexp.MustCompile(`\bERROR\b|Exception|^\s+at |^panic: `)
	logWarn  = regexp.MustCompile(`\bWARN\b`)
	// logStamp is the time the standard logger starts a line with; the page shows its own.
	logStamp = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d(\.\d+)? `)
)

// appendLog adds a line to the ring, keeping at most 5000.
func (s *Server) appendLog(level, text string) logLine {
	if len(text) > logLineMax {
		text = text[:logLineMax]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := uint64(1)
	if n := len(s.logs); n > 0 {
		next = s.logs[n-1].N + 1
	}
	l := logLine{N: next, T: time.Now().UnixMilli(), Level: level, Text: text}
	s.logs = append(s.logs, l)
	if len(s.logs) > logKeep {
		s.logs = s.logs[len(s.logs)-logKeep:]
	}
	return l
}

// LogWriter keeps the lines written to it for the Log tab. Give the process's log output
// to it as well as to where it goes.
func (s *Server) LogWriter() io.Writer { return &logWriter{s: s} }

type logWriter struct {
	s       *Server
	mu      sync.Mutex
	partial []byte
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	rest := append(w.partial, p...)
	for {
		line, after, found := bytes.Cut(rest, []byte("\n"))
		if !found {
			break
		}
		rest = after
		text := strings.TrimRight(logStamp.ReplaceAllString(string(line), ""), " \t\r")
		if text == "" {
			continue
		}
		level := "log"
		switch {
		case logError.MatchString(text):
			level = "error"
		case logWarn.MatchString(text):
			level = "warn"
		}
		w.s.appendLog(level, text)
	}
	w.partial = append(w.partial[:0], rest[:min(len(rest), 2*logLineMax)]...)
	return len(p), nil
}
