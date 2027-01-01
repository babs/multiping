//go:build !windows

package main

// inspired from https://github.com/cloverstd/tcping/blob/master/ping/tcp/tcp.go

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	tcpshaker "github.com/tevino/tcp-shaker"
)

type TCPPingWrapper struct {
	host       string
	ip         *net.IPAddr
	hstring    string
	port       int
	targetAddr string
	stats      *PWStats
	onFatal    func(error)
	cancel     context.CancelFunc
	wg         sync.WaitGroup
}

func (w *TCPPingWrapper) Start(ctx context.Context) error {
	portStr := strconv.Itoa(w.port)
	hostRepr := "tcp://" + net.JoinHostPort(w.host, portStr)
	w.targetAddr = net.JoinHostPort(w.ip.String(), portStr)
	w.hstring = fmt.Sprintf("%s (%s)", hostRepr, w.targetAddr)
	w.stats.SetIdentity(hostRepr, w.ip.IP.String())

	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel

	checker := tcpshaker.NewChecker()
	// Capture ready channel before starting CheckingLoop because its defer resets c.isReady without a lock.
	readyCh := checker.WaitReady()

	w.wg.Add(2)
	go func() {
		defer w.wg.Done()
		if err := checker.CheckingLoop(runCtx); err != nil && runCtx.Err() == nil {
			if w.onFatal != nil {
				w.onFatal(fmt.Errorf("%s: tcp checker error: %w", hostRepr, err))
			} else {
				w.stats.SetError(fmt.Sprintf("tcp checker error: %v", err))
			}
			cancel()
		}
	}()

	go func() {
		defer w.wg.Done()
		select {
		case <-readyCh:
		case <-runCtx.Done():
			return
		}

		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()

		for {
			w.probeOnce(runCtx, checker)
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	return nil
}

func (w *TCPPingWrapper) probeOnce(ctx context.Context, checker *tcpshaker.Checker) {
	if ctx.Err() != nil {
		return
	}
	start := time.Now()
	if err := checker.CheckAddr(w.targetAddr, time.Second); err == nil {
		rtt := time.Since(start)
		w.stats.RecordReply(time.Now(), rtt, roundDuration(rtt, 2).String())
	}
}

func (w *TCPPingWrapper) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
}

func (w *TCPPingWrapper) Host() string {
	return w.hstring
}

func (w *TCPPingWrapper) CalcStats(timeoutThreshold time.Duration) StatsSnapshot {
	return w.stats.ComputeState(timeoutThreshold)
}
