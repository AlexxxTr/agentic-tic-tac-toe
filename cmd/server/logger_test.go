package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"
)

func TestNewLoggerLevelsAndFormats(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		level, format string
		debug, info   bool
	}{
		{"", "", false, true},           // defaults: info, text
		{"DEBUG", "Text", true, true},   // case-insensitive
		{" warn ", "", false, false},    // trimmed
		{"error", "JSON", false, false}, // json accepted
		{"Info", "json", false, true},
	}
	for _, c := range cases {
		l, err := newLogger(&bytes.Buffer{}, c.level, c.format)
		if err != nil {
			t.Fatalf("newLogger(%q, %q): %v", c.level, c.format, err)
		}
		if got := l.Enabled(ctx, slog.LevelDebug); got != c.debug {
			t.Errorf("%q: debug enabled = %v, want %v", c.level, got, c.debug)
		}
		if got := l.Enabled(ctx, slog.LevelInfo); got != c.info {
			t.Errorf("%q: info enabled = %v, want %v", c.level, got, c.info)
		}
	}
}

func TestNewLoggerRejectsInvalid(t *testing.T) {
	for _, c := range [][2]string{{"trace", ""}, {"", "xml"}, {"info", "logfmt"}} {
		if _, err := newLogger(&bytes.Buffer{}, c[0], c[1]); err == nil {
			t.Errorf("newLogger(%q, %q): want error", c[0], c[1])
		}
	}
}

func TestNewLoggerJSONOutput(t *testing.T) {
	var buf bytes.Buffer
	l, err := newLogger(&buf, "info", "json")
	if err != nil {
		t.Fatal(err)
	}
	l.Info("hello", "game_id", "abc123")
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("not JSON: %q: %v", buf.String(), err)
	}
	if m["msg"] != "hello" || m["game_id"] != "abc123" {
		t.Fatalf("line = %v", m)
	}
}

func TestBuildVersion(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })

	version = "v1.2.3"
	if got := buildVersion(); got != "v1.2.3" {
		t.Fatalf("buildVersion() = %q, want the linker value", got)
	}
	version = ""
	if got := buildVersion(); got == "" {
		t.Fatal("buildVersion() is empty without linker value")
	}
}
