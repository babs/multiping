package main

import (
	"testing"
	"time"
)

func TestRoundDuration(t *testing.T) {
	tests := []struct {
		name   string
		d      time.Duration
		digits int
		want   time.Duration
	}{
		{name: "seconds 2 digits", d: 1234 * time.Millisecond, digits: 2, want: 1230 * time.Millisecond},
		{name: "milliseconds 2 digits", d: 12345 * time.Microsecond, digits: 2, want: 12350 * time.Microsecond},
		{name: "microseconds 2 digits", d: 12345 * time.Nanosecond, digits: 2, want: 12350 * time.Nanosecond},
		{name: "nanoseconds unchanged", d: 456 * time.Nanosecond, digits: 2, want: 456 * time.Nanosecond},
		{name: "negative digits clamped", d: 1600 * time.Millisecond, digits: -1, want: 2 * time.Second},
		{name: "large digits clamped", d: 1234567 * time.Microsecond, digits: 99, want: 1235 * time.Millisecond},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := roundDuration(tc.d, tc.digits); got != tc.want {
				t.Fatalf("roundDuration(%v, %d) = %v, want %v", tc.d, tc.digits, got, tc.want)
			}
		})
	}
}
