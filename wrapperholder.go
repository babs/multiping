package main

import (
	"context"
	"time"
)

type WrapperHolder struct {
	wrappers []Pinger
	errCh    chan error
	cancel   context.CancelFunc
}

func NewWrapperHolder(hosts []string, options Options, transitionWriter *TransitionWriter) (*WrapperHolder, error) {
	errCh := make(chan error, len(hosts))
	reportFatal := func(err error) {
		select {
		case errCh <- err:
		default:
		}
	}

	wrappers := make([]Pinger, len(hosts))
	for i, host := range hosts {
		wrapper, err := NewPingWrapper(host, options, transitionWriter)
		if err != nil {
			return nil, err
		}
		switch w := wrapper.(type) {
		case *ProbingWrapper:
			w.onFatal = reportFatal
		case *TCPPingWrapper:
			w.onFatal = reportFatal
		}
		wrappers[i] = wrapper
	}
	return &WrapperHolder{wrappers: wrappers, errCh: errCh}, nil
}

func (w *WrapperHolder) Errors() <-chan error {
	return w.errCh
}

func (w *WrapperHolder) SetTransitionWriter(tw *TransitionWriter) {
	for _, wrapper := range w.wrappers {
		switch p := wrapper.(type) {
		case *ProbingWrapper:
			p.stats.SetTransitionWriter(tw)
		case *SystemPingWrapper:
			p.stats.SetTransitionWriter(tw)
		case *TCPPingWrapper:
			p.stats.SetTransitionWriter(tw)
		}
	}
}

func (w *WrapperHolder) CalcStats(timeoutThreshold time.Duration) []StatsSnapshot {
	snaps := make([]StatsSnapshot, len(w.wrappers))
	for i, wrapper := range w.wrappers {
		snaps[i] = wrapper.CalcStats(timeoutThreshold)
	}
	return snaps
}

func (w *WrapperHolder) Start(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel

	for i, wrapper := range w.wrappers {
		if err := wrapper.Start(runCtx); err != nil {
			cancel()
			for j := i - 1; j >= 0; j-- {
				w.wrappers[j].Stop()
			}
			return err
		}
	}
	return nil
}

func (w *WrapperHolder) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	for _, wrapper := range w.wrappers {
		wrapper.Stop()
	}
}
