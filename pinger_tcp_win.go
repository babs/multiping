//go:build windows

package main

// inspired from https://github.com/cloverstd/tcping/blob/master/ping/tcp/tcp.go

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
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

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()

		for {
			w.probeOnce(runCtx)
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	return nil
}

func (w *TCPPingWrapper) probeOnce(ctx context.Context) {
	probeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	start := time.Now()
	var dialer net.Dialer
	conn, err := dialer.DialContext(probeCtx, "tcp", w.targetAddr)
	if err == nil {
		rtt := time.Since(start)
		w.stats.RecordReply(time.Now(), rtt, roundDuration(rtt, 2).String())
		_ = conn.Close()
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
