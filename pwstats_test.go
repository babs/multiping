package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPWStats_UpFromStartProducesNoSpuriousTransition(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "transitions.jsonl")
	tw, err := NewTransitionWriter(logPath)
	if err != nil {
		t.Fatalf("NewTransitionWriter: %v", err)
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	stats := NewPWStats(tw)
	stats.now = func() time.Time { return now }
	stats.SetIdentity("example.com", "192.0.2.1")

	// Before first reply, within startup timeout: still uninitialized, no transition logged.
	snap := stats.ComputeState(2 * time.Second)
	if !snap.LastRecv.IsZero() {
		t.Fatalf("expected zero LastRecv, got %v", snap.LastRecv)
	}

	// Reply arrives within startup timeout.
	now = now.Add(100 * time.Millisecond)
	stats.RecordReply(now, 5*time.Millisecond, "5ms")

	now = now.Add(50 * time.Millisecond)
	snap = stats.ComputeState(2 * time.Second)
	if !snap.LastLoss.IsZero() {
		t.Fatalf("expected no loss recorded on initial startup, got %v", snap.LastLoss)
	}
	if snap.LastRTTString != "5ms" {
		t.Fatalf("LastRTTString = %q, want %q", snap.LastRTTString, "5ms")
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if len(data) != 0 {
		t.Fatalf("expected no transitions logged on healthy startup, got:\n%s", string(data))
	}
}

func TestPWStats_UpDownUpLogsTransitionsWithExactSchema(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "transitions.jsonl")
	tw, err := NewTransitionWriter(logPath)
	if err != nil {
		t.Fatalf("NewTransitionWriter: %v", err)
	}

	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := base
	stats := NewPWStats(tw)
	stats.now = func() time.Time { return now }
	stats.SetIdentity("unstable-server", "192.0.2.10")

	// Startup reply at t=100ms.
	now = base.Add(100 * time.Millisecond)
	stats.RecordReply(now, 2*time.Millisecond, "2ms")
	stats.ComputeState(2 * time.Second)

	// No reply for 2.1s -> transitions up to down at t=2.2s.
	now = base.Add(2200 * time.Millisecond)
	snap := stats.ComputeState(2 * time.Second)
	if snap.LastSeen != 2100*time.Millisecond {
		t.Fatalf("LastSeen = %v, want 2.1s", snap.LastSeen)
	}

	// Recovery reply at t=6.1s -> transitions down to up at t=6.2s.
	now = base.Add(6100 * time.Millisecond)
	stats.RecordReply(now, 3*time.Millisecond, "3ms")
	now = base.Add(6200 * time.Millisecond)
	snap = stats.ComputeState(2 * time.Second)

	if !snap.LastLoss.Equal(now) {
		t.Fatalf("LastLoss = %v, want %v", snap.LastLoss, now)
	}
	if snap.LastLossDuration != 6*time.Second {
		t.Fatalf("LastLossDuration = %v, want 6s", snap.LastLossDuration)
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 transition lines, got %d:\n%s", len(lines), string(raw))
	}

	var first, second map[string]any
	dec1 := json.NewDecoder(strings.NewReader(lines[0]))
	dec1.UseNumber()
	if err := dec1.Decode(&first); err != nil {
		t.Fatalf("unmarshal line 1: %v", err)
	}
	dec2 := json.NewDecoder(strings.NewReader(lines[1]))
	dec2.UseNumber()
	if err := dec2.Decode(&second); err != nil {
		t.Fatalf("unmarshal line 2: %v", err)
	}

	downAt := base.Add(2200 * time.Millisecond)
	upAt := base.Add(6200 * time.Millisecond)

	assertTransitionJSON := func(label string, obj map[string]any, wantTime time.Time, wantTrans string, wantState bool) {
		t.Helper()
		if len(obj) != 6 {
			t.Fatalf("%s: got %d keys, want 6: %v", label, len(obj), obj)
		}
		if got, ok := obj["Timestamp"].(string); !ok || got != wantTime.String() {
			t.Fatalf("%s: Timestamp = %#v, want %q", label, obj["Timestamp"], wantTime.String())
		}
		num, ok := obj["UnixNano"].(json.Number)
		if !ok {
			t.Fatalf("%s: UnixNano type = %T, want json.Number", label, obj["UnixNano"])
		}
		gotNano, err := num.Int64()
		if err != nil || gotNano != wantTime.UnixNano() {
			t.Fatalf("%s: UnixNano = %v (err=%v), want %d", label, gotNano, err, wantTime.UnixNano())
		}
		if got, ok := obj["Host"].(string); !ok || got != "unstable-server" {
			t.Fatalf("%s: Host = %#v, want %q", label, obj["Host"], "unstable-server")
		}
		if got, ok := obj["Ip"].(string); !ok || got != "192.0.2.10" {
			t.Fatalf("%s: Ip = %#v, want %q", label, obj["Ip"], "192.0.2.10")
		}
		if got, ok := obj["Transition"].(string); !ok || got != wantTrans {
			t.Fatalf("%s: Transition = %#v, want %q", label, obj["Transition"], wantTrans)
		}
		if got, ok := obj["State"].(bool); !ok || got != wantState {
			t.Fatalf("%s: State = %#v, want %v", label, obj["State"], wantState)
		}
	}

	assertTransitionJSON("first", first, downAt, "up to down", false)
	assertTransitionJSON("second", second, upAt, "down to up", true)
}

func TestPWStats_DownFromStartThenRecovers(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "transitions.jsonl")
	tw, err := NewTransitionWriter(logPath)
	if err != nil {
		t.Fatalf("NewTransitionWriter: %v", err)
	}

	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := base
	stats := NewPWStats(tw)
	stats.now = func() time.Time { return now }
	stats.SetIdentity("booting-host", "192.0.2.20")

	stats.ComputeState(2 * time.Second)
	now = base.Add(2500 * time.Millisecond)
	stats.ComputeState(2 * time.Second)

	now = base.Add(5 * time.Second)
	stats.RecordReply(now, 1*time.Millisecond, "1ms")
	now = base.Add(5100 * time.Millisecond)
	snap := stats.ComputeState(2 * time.Second)

	if snap.LastLossDuration != 5*time.Second {
		t.Fatalf("LastLossDuration = %v, want 5s", snap.LastLossDuration)
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"Transition":"down to up"`) {
		t.Fatalf("expected single down-to-up transition, got:\n%s", string(raw))
	}
}

func TestPWStats_ConcurrentAccess(_ *testing.T) {
	stats := NewPWStats(nil)
	stats.SetIdentity("127.0.0.1", "127.0.0.1")

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			stats.RecordReply(time.Now(), time.Millisecond, "1ms")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = stats.ComputeState(2 * time.Second)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			stats.SetError("")
		}
	}()
	wg.Wait()
}
