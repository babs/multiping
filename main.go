// Package main implements the multiping CLI for monitoring ICMP and TCP targets.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var (
	Version        = "v0.0.0"
	CommitHash     = "dev"
	BuildTimestamp = "1970-01-01T00:00:00"
	Builder        = "go version go1.xx.y os/platform"
)

const (
	defaultTimeoutThreshold = 2 * time.Second
	refreshInterval         = 100 * time.Millisecond
)

type Options struct {
	quiet             bool
	privileged        bool
	size              int
	system            bool
	logFile           string
	update            bool
	systemPingOptions string
}

type usageError struct {
	err error
}

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

func main() {
	if err := run(os.Args[0], os.Args[1:], os.Stdout, os.Stderr); err != nil {
		var uerr usageError
		if errors.As(err, &uerr) {
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(prog string, args []string, stdout, stderr io.Writer) (retErr error) {
	var opts Options
	fs := flag.NewFlagSet(prog, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&opts.privileged, "privileged", false, "switch to privileged mode (default if run as root or on windows; ineffective with '-s')")
	fs.IntVar(&opts.size, "size", 24, "pure-go ICMP packet size (without IP+ICMP headers: 28 Bytes IPv4 / 48 Bytes IPv6; e.g. 1472/8972 IPv4 or 1452/8952 IPv6)\nnot relevant for system's ping, refer to system's ping man page and ping-options option")
	fs.BoolVar(&opts.system, "s", false, "uses system's ping")
	fs.StringVar(&opts.systemPingOptions, "ping-options", "", "quoted options to provide to system's ping (ex: \"-Q 2\"), implies '-s', refer to system's ping man page")
	fs.BoolVar(&opts.quiet, "q", false, "quiet mode, disable live update")
	fs.StringVar(&opts.logFile, "log", "", "transition log `filename`")
	fs.BoolVar(&opts.update, "update", false, "check and update to latest version (source github)")
	fs.Usage = func() {
		printUsage(fs, prog, stderr)
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return usageError{err: err}
	}

	// Run self-update and DNS resolution before intercepting signals so Ctrl-C exits immediately on blocking stdin/DNS.
	if opts.update {
		return selfUpdate(context.Background())
	}

	hosts := fs.Args()
	if len(hosts) == 0 {
		return errors.New("no host provided")
	}

	if opts.systemPingOptions != "" {
		opts.system = true
	}

	// Validate and resolve targets before creating the transition log so invalid targets never truncate an existing file.
	wh, err := NewWrapperHolder(hosts, opts, nil)
	if err != nil {
		return err
	}

	var tw *TransitionWriter
	if opts.logFile != "" {
		tw, err = NewTransitionWriter(opts.logFile)
		if err != nil {
			return err
		}
		wh.SetTransitionWriter(tw)
		defer func() {
			if closeErr := tw.Close(); closeErr != nil && retErr == nil {
				retErr = fmt.Errorf("close transition log: %w", closeErr)
			}
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := wh.Start(ctx); err != nil {
		return err
	}
	defer wh.Stop()

	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()

	if !opts.quiet {
		display := NewDisplay(wh)
		if err := display.Start(); err != nil {
			return fmt.Errorf("start display: %w", err)
		}
		defer func() {
			_ = display.Stop()
		}()

		display.Update()
		for {
			select {
			case err := <-wh.Errors():
				return err
			case err := <-tw.Errors():
				return fmt.Errorf("write transition log: %w", err)
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				display.Update()
			}
		}
	}

	if _, err := fmt.Fprint(stdout, VersionString()); err != nil {
		return err
	}
	reportedErrors := make([]string, len(wh.wrappers))
	if err := pollQuietStats(wh, defaultTimeoutThreshold, stderr, reportedErrors); err != nil {
		return err
	}
	for {
		select {
		case err := <-wh.Errors():
			return err
		case err := <-tw.Errors():
			return fmt.Errorf("write transition log: %w", err)
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := pollQuietStats(wh, defaultTimeoutThreshold, stderr, reportedErrors); err != nil {
				return err
			}
		}
	}
}

func pollQuietStats(wh *WrapperHolder, timeoutThreshold time.Duration, stderr io.Writer, reportedErrors []string) error {
	snaps := wh.CalcStats(timeoutThreshold)
	failed := 0
	for i, snap := range snaps {
		if snap.ErrorMessage == "" {
			continue
		}
		failed++
		if reportedErrors[i] != snap.ErrorMessage {
			reportedErrors[i] = snap.ErrorMessage
			_, _ = fmt.Fprintf(stderr, "%s: %s\n", wh.wrappers[i].Host(), snap.ErrorMessage)
		}
	}
	if len(snaps) > 0 && failed == len(snaps) {
		return errors.New("all targets failed")
	}
	return nil
}

func VersionString() string {
	return fmt.Sprintf("multiping %s-%s\n", Version, CommitHash)
}

func VersionStringLong() string {
	return fmt.Sprintf("multiping %s-%s (build on %s using %s)\nhttps://github.com/babs/multiping\n\n", Version, CommitHash, BuildTimestamp, Builder)
}

func printUsage(fs *flag.FlagSet, prog string, out io.Writer) {
	_, _ = fmt.Fprint(out, VersionStringLong())
	_, _ = fmt.Fprintf(out, "Usage of %s:\n", prog)
	fs.PrintDefaults()
	_, _ = fmt.Fprintln(out, `  host [hosts...]

Hosts can have the following form:
- hostname or ip or ip://hostname => ping (implementation used depends on '-s' flag)
- tcp://hostname:port or tcp://[ipv6]:port => tcp probing
    While using ip addresses, tcp:// can take IPv4 or IPv6 (w/ brackets), tcp4:// can only take IPv4 and tcp6:// only IPv6 (w/ brackets)

Hint on address family can be provided with the following form:
- ip://hostname and tcp://hostname resolves as default
- ip4://hostname and tcp4://hostname resolves as IPv4
- ip6://hostname and tcp6://hostname resolves as IPv6

Notes about implementation: tcp implementation between probing (S/SA/R) and full handshake depends on the platform`)
}
