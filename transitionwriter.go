package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

const transitionFlushInterval = 500 * time.Millisecond

type TransitionWriter struct {
	fh     *os.File
	writer *bufio.Writer
	mu     sync.Mutex
	closed bool
	done   chan struct{}
	wg     sync.WaitGroup
}

func NewTransitionWriter(ctx context.Context, filename string) (*TransitionWriter, error) {
	//nolint:gosec // user-provided transition log path from -log flag
	fh, err := os.Create(filename)
	if err != nil {
		return nil, fmt.Errorf("create transition log %q: %w", filename, err)
	}

	w := &TransitionWriter{
		fh:     fh,
		writer: bufio.NewWriter(fh),
		done:   make(chan struct{}),
	}

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(transitionFlushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.done:
				return
			case <-ticker.C:
				w.mu.Lock()
				if !w.closed {
					_ = w.writer.Flush()
				}
				w.mu.Unlock()
			}
		}
	}()

	return w, nil
}

func (w *TransitionWriter) WriteString(st string) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errors.New("transition writer closed")
	}
	_, err := w.writer.WriteString(st)
	return err
}

func (w *TransitionWriter) Close() error {
	if w == nil {
		return nil
	}

	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	close(w.done)
	w.mu.Unlock()

	w.wg.Wait()

	w.mu.Lock()
	defer w.mu.Unlock()
	flushErr := w.writer.Flush()
	closeErr := w.fh.Close()
	return errors.Join(flushErr, closeErr)
}
