package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakePinger struct {
	host       string
	startErr   error
	started    bool
	stopped    bool
	ctx        context.Context
	waitCancel bool
	calcCalls  int
	snap       StatsSnapshot
}

func (f *fakePinger) Start(ctx context.Context) error {
	if f.startErr != nil {
		return f.startErr
	}
	f.ctx = ctx
	f.started = true
	return nil
}

func (f *fakePinger) Stop() {
	if f.waitCancel && f.ctx != nil {
		<-f.ctx.Done()
	}
	f.stopped = true
}

func (f *fakePinger) Host() string {
	return f.host
}

func (f *fakePinger) CalcStats(_ time.Duration) StatsSnapshot {
	f.calcCalls++
	return f.snap
}

func TestRun_FlagErrorsAndHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer

	if err := run("multiping", []string{"-h"}, &stdout, &stderr); err != nil {
		t.Fatalf("-h returned error: %v", err)
	}
	if !strings.Contains(stderr.String(), "Usage of multiping:") {
		t.Fatalf("expected usage in stderr, got %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := run("multiping", nil, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "no host provided") {
		t.Fatalf("expected no host provided error, got %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	err := run("multiping", []string{"-does-not-exist"}, &stdout, &stderr)
	if err == nil {
		t.Fatal("expected error for unknown flag")
	}
	var uerr usageError
	if !errors.As(err, &uerr) {
		t.Fatalf("expected usageError for unknown flag, got %T (%v)", err, err)
	}
	if count := strings.Count(stderr.String(), "flag provided but not defined: -does-not-exist"); count != 1 {
		t.Fatalf("expected flag error printed once to stderr, got %d occurrences:\n%s", count, stderr.String())
	}
}

func TestRun_QuietModePropagatesFatalPingerError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- run("multiping", []string{"-q", "-size", "0", "127.0.0.1", "tcp://127.0.0.1:1"}, &stdout, &stderr)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected fatal pinger error in quiet mode for -size 0")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run hung in quiet mode instead of propagating fatal pinger error")
	}
}

func TestRun_QuietModeSystemPingFailureReportsAndExits(t *testing.T) {
	if _, err := exec.LookPath("ping"); err != nil {
		t.Skip("system ping not available")
	}

	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- run("multiping", []string{"-q", "-s", "-ping-options", "-not-a-ping-option", "127.0.0.1"}, &stdout, &stderr)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected non-nil error when all system ping targets fail in quiet mode")
		}
		if !strings.Contains(stderr.String(), "exited code") {
			t.Fatalf("expected system ping exit diagnostic on stderr, got %q", stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run hung in quiet mode after system ping exited with error")
	}
}

func TestPollQuietStats_PartialFailureLogsOnceAndContinues(t *testing.T) {
	healthy := &fakePinger{host: "healthy"}
	failed := &fakePinger{host: "broken", snap: StatsSnapshot{ErrorMessage: "ping exited code 2"}}
	wh := &WrapperHolder{wrappers: []Pinger{healthy, failed}}

	var stderr bytes.Buffer
	reported := make([]string, len(wh.wrappers))

	if err := pollQuietStats(wh, defaultTimeoutThreshold, &stderr, reported); err != nil {
		t.Fatalf("partial failure must not abort quiet monitoring: %v", err)
	}
	if err := pollQuietStats(wh, defaultTimeoutThreshold, &stderr, reported); err != nil {
		t.Fatalf("second poll failed: %v", err)
	}
	if count := strings.Count(stderr.String(), "broken: ping exited code 2"); count != 1 {
		t.Fatalf("expected error reported once, got %d:\n%s", count, stderr.String())
	}
}

func TestWrapperHolder_StartRollbackAndStopCancelSharedContext(t *testing.T) {
	first := &fakePinger{host: "first", waitCancel: true}
	second := &fakePinger{host: "second", startErr: errors.New("boom")}
	third := &fakePinger{host: "third"}

	wh := &WrapperHolder{wrappers: []Pinger{first, second, third}}
	err := wh.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected boom error, got %v", err)
	}
	if !first.started || !first.stopped {
		t.Fatalf("expected first pinger to be started then rolled back, got started=%v stopped=%v", first.started, first.stopped)
	}
	if third.started {
		t.Fatal("third pinger must not start after second fails")
	}

	p1 := &fakePinger{host: "p1", waitCancel: true}
	p2 := &fakePinger{host: "p2", waitCancel: true}
	wh2 := &WrapperHolder{wrappers: []Pinger{p1, p2}}
	if err := wh2.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	done := make(chan struct{})
	go func() {
		wh2.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Stop did not cancel shared context before waiting on wrappers")
	}
}

func TestRun_InvalidTargetDoesNotTruncateExistingLog(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "existing.log")
	original := []byte("keep-existing-transitions\n")
	if err := os.WriteFile(logPath, original, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if err := run("multiping", []string{"-q", "-log", logPath, "tcp://example.net:bad"}, &stdout, &stderr); err == nil {
		t.Fatal("expected error for invalid tcp port")
	}

	got, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("existing log file was modified: got %q, want %q", got, original)
	}
}

func TestWrapperHolder_SetTransitionWriterCoversAllWrapperTypes(t *testing.T) {
	tw := &TransitionWriter{}

	prob, err := NewPingWrapper("127.0.0.1", Options{}, nil)
	if err != nil {
		t.Fatalf("probing wrapper: %v", err)
	}
	sys, err := NewPingWrapper("127.0.0.1", Options{system: true}, nil)
	if err != nil {
		t.Fatalf("system wrapper: %v", err)
	}
	tcp, err := NewPingWrapper("tcp4://127.0.0.1:8080", Options{}, nil)
	if err != nil {
		t.Fatalf("tcp wrapper: %v", err)
	}

	wh := &WrapperHolder{wrappers: []Pinger{prob, sys, tcp}}
	wh.SetTransitionWriter(tw)

	if prob.(*ProbingWrapper).stats.transitionWriter != tw {
		t.Fatal("ProbingWrapper did not receive transition writer")
	}
	if sys.(*SystemPingWrapper).stats.transitionWriter != tw {
		t.Fatal("SystemPingWrapper did not receive transition writer")
	}
	if tcp.(*TCPPingWrapper).stats.transitionWriter != tw {
		t.Fatal("TCPPingWrapper did not receive transition writer")
	}
}
