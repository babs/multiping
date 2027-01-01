package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func buildTestBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "multiping")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.CommandContext(context.Background(), "go", "build", "-mod=vendor", "-o", bin, ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build test binary: %v\n%s", err, out)
	}
	return bin
}

func TestE2E_CLIExitCodesAndDiagnostics(t *testing.T) {
	bin := buildTestBinary(t)

	t.Run("help exits 0", func(t *testing.T) {
		cmd := exec.CommandContext(context.Background(), bin, "-h")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("-h failed: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "Usage of ") {
			t.Fatalf("expected usage text, got:\n%s", out)
		}
	})

	t.Run("unknown flag exits 2 with single error line", func(t *testing.T) {
		cmd := exec.CommandContext(context.Background(), bin, "-does-not-exist")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("expected exit code 2, got err=%v stderr=%q", err, stderr.String())
		}
		if count := strings.Count(stderr.String(), "flag provided but not defined: -does-not-exist"); count != 1 {
			t.Fatalf("expected flag error printed once, got %d:\n%s", count, stderr.String())
		}
	})

	t.Run("quiet fatal ICMP error prints once and exits 1", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "-q", "-size", "0", "127.0.0.1", "127.0.0.2")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			t.Fatalf("expected exit code 1, got err=%v stderr=%q", err, stderr.String())
		}
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		if len(lines) != 1 || !strings.Contains(lines[0], "size 0 is less than minimum required size") {
			t.Fatalf("expected single fatal diagnostic line, got %d lines:\n%s", len(lines), stderr.String())
		}
	})

	t.Run("invalid target preserves existing transition log", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "keep.jsonl")
		original := []byte("preserve-me\n")
		if err := os.WriteFile(logPath, original, 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		cmd := exec.CommandContext(context.Background(), bin, "-q", "-log", logPath, "tcp://example.net:bad")
		if err := cmd.Run(); err == nil {
			t.Fatal("expected non-zero exit for invalid port")
		}
		got, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		if !bytes.Equal(got, original) {
			t.Fatalf("log file modified: got %q, want %q", got, original)
		}
	})

	t.Run("quiet TCP transition logging and clean SIGINT shutdown", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("os.Interrupt signal delivery differs on Windows")
		}

		var lc net.ListenConfig
		ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()

		port := ln.Addr().(*net.TCPAddr).Port
		logPath := filepath.Join(t.TempDir(), "tcp.jsonl")
		target := fmt.Sprintf("tcp4://127.0.0.1:%d", port)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "-q", "-log", logPath, target)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			_ = ln.Close()
			t.Fatalf("Start: %v", err)
		}

		// Allow at least one successful probe so initial state becomes up, then stop listener.
		time.Sleep(1200 * time.Millisecond)
		_ = ln.Close()

		// Wait up to 4s for the 2s timeout + 500ms flush to write the up-to-down transition.
		deadline := time.Now().Add(4 * time.Second)
		var raw []byte
		for time.Now().Before(deadline) {
			raw, _ = os.ReadFile(logPath)
			if len(raw) > 0 {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}

		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatalf("Signal: %v", err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatalf("expected clean exit 0 on SIGINT, got %v (stderr=%q)", err, stderr.String())
		}

		raw, err = os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) < 1 || lines[0] == "" {
			t.Fatalf("expected at least 1 transition logged after listener close, got empty log (stderr=%q)", stderr.String())
		}

		var entry map[string]any
		if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
			t.Fatalf("unmarshal transition line: %v (%q)", err, lines[0])
		}
		wantHost := fmt.Sprintf("tcp://127.0.0.1:%d", port)
		if entry["Host"] != wantHost || entry["Ip"] != "127.0.0.1" || entry["Transition"] != "up to down" || entry["State"] != false {
			t.Fatalf("unexpected E2E transition entry: %v", entry)
		}
	})
}
