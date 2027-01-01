package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pterm/pterm"
)

func TestDisplay_RenderAllStates(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC)
	lossAt := now.Add(-30 * time.Second)
	wantLastLog := " (last loss 2026-01-01 12:09:30: 30s ago for 6s)"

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

	// Wide terminal: recovered-host and last-loss details stay on the same line.
	wide := pterm.RemoveColorFromString(d.render(now, 120))
	wideLines := strings.Split(strings.TrimSuffix(wide, "\n"), "\n")
	if len(wideLines) != 6 {
		t.Fatalf("wide render expected 6 lines (header + 5 hosts), got %d:\n%s", len(wideLines), wide)
	}
	for _, want := range []string{
		strings.TrimSuffix(VersionString(), "\n"),
		"err-host",
		"❌ ping exited code 2",
		"never-host",
		"❌ never had reply",
		"stale-host",
		"❌ last reply 5s ago",
		"ok-host",
		"✅ 1.2ms",
	} {
		if !strings.Contains(wide, want) {
			t.Fatalf("wide render missing %q:\n%s", want, wide)
		}
	}
	recoveredWide := wideLines[5]
	if !strings.Contains(recoveredWide, "recovered-host") || !strings.Contains(recoveredWide, wantLastLog) {
		t.Fatalf("expected recovered-host and last loss on the same line at width=120, got %q", recoveredWide)
	}

	// Narrow terminal (width=60): longestHostLen(14)+12+len(wantLastLog)(48) = 74 >= 60 -> wraps onto next line, right-aligned.
	narrow := pterm.RemoveColorFromString(d.render(now, 60))
	narrowLines := strings.Split(strings.TrimSuffix(narrow, "\n"), "\n")
	if len(narrowLines) != 7 {
		t.Fatalf("narrow render expected 7 lines (header + 5 hosts + wrapped last-loss line), got %d:\n%s", len(narrowLines), narrow)
	}
	if !strings.Contains(narrowLines[5], "recovered-host") || strings.Contains(narrowLines[5], "last loss") {
		t.Fatalf("expected recovered-host line without last-loss suffix when wrapped, got %q", narrowLines[5])
	}
	wantWrappedLine := fmt.Sprintf("%*s", 60, wantLastLog)
	if narrowLines[6] != wantWrappedLine {
		t.Fatalf("wrapped line = %q, want %q", narrowLines[6], wantWrappedLine)
	}

	// Wall clock stepping backwards clamps displayed age to 0s instead of negative duration.
	steppedBack := pterm.RemoveColorFromString(d.render(lossAt.Add(-5*time.Second), 120))
	if !strings.Contains(steppedBack, "0s ago for 6s") {
		t.Fatalf("expected wall-clock step-back clamped to 0s ago:\n%s", steppedBack)
	}
}
