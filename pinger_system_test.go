package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestParseSystemPingRTT(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		nonLocal bool
		want     string
		wantOK   bool
	}{
		{name: "linux iputils", line: "64 bytes from 127.0.0.1: icmp_seq=1 ttl=64 time=0.042 ms", want: "0.042ms", wantOK: true},
		{name: "macos ping", line: "64 bytes from 127.0.0.1: icmp_seq=0 ttl=64 time=1.234 ms", want: "1.234ms", wantOK: true},
		{name: "windows english sub-ms", line: "Reply from 127.0.0.1: bytes=32 time<1ms TTL=128", nonLocal: true, want: "1ms", wantOK: true},
		{name: "windows french", line: "Réponse de 127.0.0.1 : octets=32 temps=2 ms TTL=128", nonLocal: true, want: "2ms", wantOK: true},
		{name: "windows german", line: "Antwort von 127.0.0.1: Bytes=32 Zeit<1ms TTL=128", nonLocal: true, want: "1ms", wantOK: true},
		{name: "header line", line: "PING 127.0.0.1 (127.0.0.1) 56(84) bytes of data.", wantOK: false},
		{name: "timeout line", line: "Request timeout for icmp_seq 3", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseSystemPingRTT(tc.line, tc.nonLocal)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("parseSystemPingRTT(%q, %v) = (%q, %v), want (%q, %v)", tc.line, tc.nonLocal, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestSystemPingWrapper_PreservesTransitionWriterAndReapsProcess(t *testing.T) {
	if _, err := exec.LookPath("ping"); err != nil {
		t.Skip("system ping not available")
	}

	dir := t.TempDir()
	logPath := filepath.Join(dir, "sys.jsonl")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tw, err := NewTransitionWriter(logPath)
	if err != nil {
		t.Fatalf("NewTransitionWriter: %v", err)
	}
	defer func() { _ = tw.Close() }()

	w, err := NewPingWrapper("127.0.0.1", Options{system: true}, tw)
	if err != nil {
		t.Fatalf("NewPingWrapper: %v", err)
	}
	sysW := w.(*SystemPingWrapper)

	if err := sysW.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if sysW.stats.transitionWriter != tw {
		sysW.Stop()
		t.Fatal("Start overwrote transitionWriter on SystemPingWrapper")
	}

	deadline := time.Now().Add(3 * time.Second)
	var gotReply bool
	for time.Now().Before(deadline) {
		snap := sysW.CalcStats(2 * time.Second)
		if snap.ErrorMessage != "" {
			sysW.Stop()
			t.Skipf("system ping not permitted in test environment: %s", snap.ErrorMessage)
		}
		if !snap.LastRecv.IsZero() && snap.LastRTTString != "" {
			gotReply = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	sysW.Stop()

	if sysW.cmd.ProcessState == nil {
		t.Fatal("expected ping subprocess to be reaped by cmd.Wait")
	}
	if !gotReply {
		t.Fatal("did not receive a system ping reply from 127.0.0.1 within 3s")
	}
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("transition log missing: %v", err)
	}
}
