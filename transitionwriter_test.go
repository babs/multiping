package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestTransitionWriter_ConcurrentWritesAndClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.log")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	w, err := NewTransitionWriter(ctx, path)
	if err != nil {
		t.Fatalf("NewTransitionWriter: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := w.WriteString("line\n"); err != nil {
					t.Errorf("WriteString: %v", err)
				}
			}
		}()
	}
	wg.Wait()

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Idempotent close.
	if err := w.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := w.WriteString("after-close\n"); err == nil {
		t.Fatal("expected error writing after Close")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 200 {
		t.Fatalf("got %d lines, want 200", len(lines))
	}
}

func TestTransitionWriter_NilReceiverSafe(t *testing.T) {
	var w *TransitionWriter
	if err := w.WriteString("noop\n"); err != nil {
		t.Fatalf("nil WriteString: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}
