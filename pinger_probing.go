package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"runtime"
	"sync"
	"time"

	probing "github.com/prometheus-community/pro-bing"
)

type ProbingWrapper struct {
	host       string
	ip         *net.IPAddr
	hstring    string
	size       int
	stats      *PWStats
	privileged bool
	onFatal    func(error)
	cancel     context.CancelFunc
	wg         sync.WaitGroup
}

func (w *ProbingWrapper) Start(ctx context.Context) error {
	pinger, err := probing.NewPinger(w.ip.String())
	if err != nil {
		return fmt.Errorf("pinger initialization failed for %s: %w", w.host, err)
	}

	pinger.SetLogger(probing.NoopLogger{})
	pinger.RecordRtts = false
	pinger.OnRecv = w.onRecv
	pinger.Size = w.size
	if runtime.GOOS == "linux" {
		pinger.SetDoNotFragment(true)
	}

	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		pinger.SetPrivileged(true)
	} else {
		pinger.SetPrivileged(w.privileged)
	}

	w.hstring = fmt.Sprintf("%s (%s)", w.host, w.ip.String())
	w.stats.SetIdentity(w.host, w.ip.IP.String())

	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		if runErr := pinger.RunWithContext(runCtx); runErr != nil && runCtx.Err() == nil {
			if w.onFatal != nil {
				w.onFatal(fmt.Errorf("%s: %w", w.host, runErr))
			} else {
				w.stats.SetError(runErr.Error())
			}
		}
	}()

	return nil
}

func (w *ProbingWrapper) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
}

func (w *ProbingWrapper) onRecv(pkt *probing.Packet) {
	w.stats.RecordReply(time.Now(), pkt.Rtt, roundDuration(pkt.Rtt, 2).String())
}

func (w *ProbingWrapper) Host() string {
	return w.hstring
}

func (w *ProbingWrapper) CalcStats(timeoutThreshold time.Duration) StatsSnapshot {
	return w.stats.ComputeState(timeoutThreshold)
}

var durationDivs = []time.Duration{
	1,
	10,
	100,
	1000,
}

func roundDuration(d time.Duration, digits int) time.Duration {
	if digits < 0 {
		digits = 0
	}
	if digits >= len(durationDivs) {
		digits = len(durationDivs) - 1
	}
	switch {
	case d > time.Second:
		return d.Round(time.Second / durationDivs[digits])
	case d > time.Millisecond:
		return d.Round(time.Millisecond / durationDivs[digits])
	case d > time.Microsecond:
		return d.Round(time.Microsecond / durationDivs[digits])
	default:
		return d
	}
}
