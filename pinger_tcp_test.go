package main

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestTCPPingWrapper_LoopbackProbeAndCleanStop(t *testing.T) {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	target := fmt.Sprintf("tcp4://127.0.0.1:%d", tcpAddr.Port)

	w, err := NewPingWrapper(target, Options{}, nil)
	if err != nil {
		t.Fatalf("NewPingWrapper: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := w.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	wantHost := fmt.Sprintf("tcp://127.0.0.1:%d (127.0.0.1:%d)", tcpAddr.Port, tcpAddr.Port)
	if got := w.Host(); got != wantHost {
		w.Stop()
		t.Fatalf("Host() = %q, want %q", got, wantHost)
	}

	deadline := time.Now().Add(3 * time.Second)
	var gotReply bool
	for time.Now().Before(deadline) {
		snap := w.CalcStats(2 * time.Second)
		if snap.ErrorMessage != "" {
			w.Stop()
			t.Fatalf("unexpected TCP checker error: %s", snap.ErrorMessage)
		}
		if !snap.LastRecv.IsZero() && snap.LastRTTString != "" {
			gotReply = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	w.Stop()

	if !gotReply {
		t.Fatal("expected TCP probe reply against local listener")
	}
}
