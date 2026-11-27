package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogFileRotatesWhileRunning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twitchminer.log")
	l := openLogFile(path)
	if l == nil {
		t.Fatal("log file not opened")
	}
	defer l.Close()
	l.max = 100
	line := strings.Repeat("a", 39) + "\n"
	for range 3 {
		if _, err := l.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	cur, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatal("the full log should have moved to .1:", err)
	}
	if len(old) != 2*len(line) || len(cur) != len(line) {
		t.Fatalf("after rotating: old %d bytes, current %d bytes", len(old), len(cur))
	}
}

func TestLogFileRotatesOversizedLogOnStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twitchminer.log")
	if err := os.WriteFile(path, make([]byte, maxLogSize), 0o600); err != nil {
		t.Fatal(err)
	}
	l := openLogFile(path)
	if l == nil {
		t.Fatal("log file not opened")
	}
	defer l.Close()
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Fatalf("a full log should start fresh: %v %v", info, err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal("the old log should be kept as .1:", err)
	}
}
