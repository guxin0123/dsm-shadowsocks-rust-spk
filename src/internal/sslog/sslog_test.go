package sslog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotateTailClear(t *testing.T) {
	dir := t.TempDir()
	log, err := Open(dir, "service.log", 1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	for i := 0; i < 200; i++ {
		line := strings.Repeat("x", 30) + " line-" + string(rune('A'+i%26)) + "\n"
		if _, err := log.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "service.log.1")); err != nil {
		t.Fatalf("expected rotated backup: %v", err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "service.log")); info.Size() > 1024 {
		t.Fatalf("current log grew beyond bound: %d", info.Size())
	}
	lines, err := log.Tail(5, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 5 {
		t.Fatalf("tail returned %d lines, want 5", len(lines))
	}
	if err := log.Clear(); err != nil {
		t.Fatal(err)
	}
	lines, err = log.Tail(5, 200)
	if err != nil || len(lines) != 0 {
		t.Fatalf("tail after clear = %v, %v", lines, err)
	}
	if _, err := log.Write([]byte("after-clear\n")); err != nil {
		t.Fatal(err)
	}
	lines, _ = log.Tail(5, 200)
	if len(lines) != 1 || lines[0] != "after-clear" {
		t.Fatalf("unexpected after-clear lines: %v", lines)
	}
}
