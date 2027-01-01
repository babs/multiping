package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakePinger struct {
	host       string
	startErr   error
	started    bool
	stopped    bool
	calcCalls  int
	snap       StatsSnapshot
}

func (f *fakePinger) Start(_ context.Context) error {
	if f.startErr != nil {
		return f.startErr
	}
	f.started = true
	return nil
}

func (f *fakePinger) Stop() {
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
	if err := run("multiping", []string{"-does-not-exist"}, &stdout, &stderr); err == nil {
		t.Fatal("expected error for unknown flag")
	}
}

func TestWrapperHolder_StartRollbackOnError(t *testing.T) {
	first := &fakePinger{host: "first"}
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
}
