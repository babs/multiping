package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/shlex"
)

type SystemPingWrapper struct {
	host        string
	ip          *net.IPAddr
	hstring     string
	stats       *PWStats
	cmd         *exec.Cmd
	pingOptions string
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

var (
	timeExtractor         = regexp.MustCompile(`time[=<]([\d.]+) *(.?s)`)
	timeExtractorNonLocal = regexp.MustCompile(`[=<]([\d.]+) *(.?s)`)
)

func parseSystemPingRTT(line string, nonLocal bool) (string, bool) {
	extractor := timeExtractor
	if nonLocal {
		extractor = timeExtractorNonLocal
	}
	match := extractor.FindStringSubmatch(line)
	if len(match) < 3 {
		return "", false
	}
	return match[1] + match[2], true
}

func (w *SystemPingWrapper) Start(ctx context.Context) error {
	w.hstring = fmt.Sprintf("%s (%s)", w.host, w.ip.String())
	w.stats.SetIdentity(w.host, w.ip.String())

	var path string
	// Prefer ping6 for IPv6 when present; fall back to dual-stack ping.
	if strings.Contains(w.ip.String(), ":") {
		path, _ = exec.LookPath("ping6")
	}

	if path == "" {
		var err error
		path, err = exec.LookPath("ping")
		if err != nil {
			return fmt.Errorf("locate system ping: %w", err)
		}
	}

	args, err := shlex.Split(w.pingOptions)
	if err != nil {
		return fmt.Errorf("parse ping-options %q: %w", w.pingOptions, err)
	}

	nonLocal := runtime.GOOS == "windows"
	if nonLocal {
		args = append(args, "-t")
	}
	args = append(args, w.ip.String())

	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel

	//nolint:gosec // intentional execution of system ping with user-supplied -ping-options
	cmd := exec.CommandContext(runCtx, path, args...)
	cmd.Env = append(cmd.Environ(), "LANG=C")
	if runtime.GOOS != "windows" {
		cmd.Cancel = func() error {
			return cmd.Process.Signal(os.Interrupt)
		}
		cmd.WaitDelay = 2 * time.Second
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return fmt.Errorf("pipe system ping stdout for %s: %w", w.host, err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Errorf("start system ping for %s: %w", w.host, err)
	}
	w.cmd = cmd

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if rtt, ok := parseSystemPingRTT(scanner.Text(), nonLocal); ok {
				w.stats.RecordReply(time.Now(), 0, rtt)
			}
		}
		waitErr := cmd.Wait()
		if runCtx.Err() != nil {
			return
		}
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
		w.stats.SetError(fmt.Sprintf("%s exited code %d", cmd.String(), exitCode))
	}()

	return nil
}

func (w *SystemPingWrapper) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
}

func (w *SystemPingWrapper) Host() string {
	return w.hstring
}

func (w *SystemPingWrapper) CalcStats(timeoutThreshold time.Duration) StatsSnapshot {
	return w.stats.ComputeState(timeoutThreshold)
}
