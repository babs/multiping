package main

import (
	"strings"
	"testing"
	"time"
)

func TestDisplay_RenderAllStates(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC)
	lossAt := now.Add(-30 * time.Second)

	wh := &WrapperHolder{
		wrappers: []Pinger{
			&fakePinger{host: "err-host", snap: StatsSnapshot{ErrorMessage: "ping exited code 2"}},
			&fakePinger{host: "never-host", snap: StatsSnapshot{}},
			&fakePinger{host: "stale-host", snap: StatsSnapshot{LastRecv: now.Add(-5 * time.Second), LastSeen: 5 * time.Second}},
			&fakePinger{host: "ok-host", snap: StatsSnapshot{LastRecv: now, LastSeen: 10 * time.Millisecond, LastRTTString: "1.2ms"}},
			&fakePinger{
				host: "recovered-host",
				snap: StatsSnapshot{
					LastRecv:         now,
					LastSeen:         10 * time.Millisecond,
					LastRTTString:    "2.3ms",
					LastLoss:         lossAt,
					LastLossDuration: 6 * time.Second,
				},
			},
		},
	}

	d := NewDisplay(wh)
	out := d.render(now, 120)

	for _, want := range []string{
		VersionString(),
		"err-host",
		"❌ ping exited code 2",
		"never-host",
		"❌ never had reply",
		"stale-host",
		"❌ last reply 5s ago",
		"ok-host",
		"✅ 1.2ms",
		"recovered-host",
		"✅ 2.3ms",
		"(last loss 2026-01-01 12:09:30: 30s ago for 6s)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("render output missing %q:\n%s", want, out)
		}
	}

	// Narrow terminal wraps last loss details onto a new line.
	narrow := d.render(now, 40)
	if !strings.Contains(narrow, "\n") || !strings.Contains(narrow, "(last loss 2026-01-01 12:09:30: 30s ago for 6s)") {
		t.Fatalf("expected wrapped last loss line on narrow terminal:\n%s", narrow)
	}

	// Wall clock stepping backwards clamps displayed age to 0s instead of negative duration.
	steppedBack := d.render(lossAt.Add(-5*time.Second), 120)
	if !strings.Contains(steppedBack, "0s ago for 6s") {
		t.Fatalf("expected wall-clock step-back clamped to 0s ago:\n%s", steppedBack)
	}
}
