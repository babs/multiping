package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTransitionWriter_ConcurrentWritesAndClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.log")

	w, err := NewTransitionWriter(path)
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
	if w.Errors() != nil {
		t.Fatal("expected nil error channel on nil receiver")
	}
	if err := w.WriteString("noop\n"); err != nil {
		t.Fatalf("nil WriteString: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func TestTransitionWriter_ReportsFlushError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.log")
	w, err := NewTransitionWriter(path)
	if err != nil {
		t.Fatalf("NewTransitionWriter: %v", err)
	}

	// Close the underlying file handle to force the background flush to fail.
	w.mu.Lock()
	_ = w.fh.Close()
	w.mu.Unlock()

	if err := w.WriteString("lost-transition\n"); err != nil {
		t.Fatalf("buffered WriteString: %v", err)
	}

	select {
	case err := <-w.Errors():
		if err == nil {
			t.Fatal("expected non-nil flush error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for TransitionWriter flush error")
	}

	if err := w.Close(); err == nil {
		t.Fatal("expected Close to return error on closed underlying file")
	}
}
