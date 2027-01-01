package main

import (
	"context"
	"time"
)

type WrapperHolder struct {
	wrappers []Pinger
}

func NewWrapperHolder(hosts []string, options Options, transitionWriter *TransitionWriter) (*WrapperHolder, error) {
	wrappers := make([]Pinger, len(hosts))
	for i, host := range hosts {
		wrapper, err := NewPingWrapper(host, options, transitionWriter)
		if err != nil {
			return nil, err
		}
		wrappers[i] = wrapper
	}
	return &WrapperHolder{wrappers: wrappers}, nil
}

func (w *WrapperHolder) CalcStats(timeoutThreshold time.Duration) {
	for _, wrapper := range w.wrappers {
		wrapper.CalcStats(timeoutThreshold)
	}
}

func (w *WrapperHolder) Start(ctx context.Context) error {
	for i, wrapper := range w.wrappers {
		if err := wrapper.Start(ctx); err != nil {
			for j := i - 1; j >= 0; j-- {
				w.wrappers[j].Stop()
			}
			return err
		}
	}
	return nil
}

func (w *WrapperHolder) Stop() {
	for _, wrapper := range w.wrappers {
		wrapper.Stop()
	}
}
