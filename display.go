package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/pterm/pterm"
)

type Display struct {
	holder         *WrapperHolder
	area           *pterm.AreaPrinter
	longestHostLen int
	now            func() time.Time
}

func NewDisplay(holder *WrapperHolder) *Display {
	return &Display{
		holder: holder,
		now:    time.Now,
	}
}

func (d *Display) Start() error {
	area, err := pterm.DefaultArea.Start()
	if err != nil {
		return err
	}
	d.area = area
	d.longestHostLen = 0
	for _, wrapper := range d.holder.wrappers {
		if len(wrapper.Host()) > d.longestHostLen {
			d.longestHostLen = len(wrapper.Host())
		}
	}
	return nil
}

func (d *Display) Stop() error {
	if d.area == nil {
		return nil
	}
	return d.area.Stop()
}

func (d *Display) Update() {
	if d.area == nil {
		return
	}
	var sb strings.Builder
	sb.WriteString(VersionString())

	now := d.now()
	width := pterm.GetTerminalWidth()

	for _, wrapper := range d.holder.wrappers {
		_, _ = fmt.Fprintf(&sb, "%-*s", d.longestHostLen+2, wrapper.Host())
		stats := wrapper.CalcStats(defaultTimeoutThreshold)
		switch {
		case stats.ErrorMessage != "":
			sb.WriteString(boldRed.Sprintf("❌ %s", stats.ErrorMessage))
		case stats.LastRecv.IsZero():
			sb.WriteString(boldRed.Sprint("❌ never had reply"))
		case stats.LastSeen >= defaultTimeoutThreshold:
			sb.WriteString(boldRed.Sprintf("❌ last reply %s ago", stats.LastSeen.Round(time.Second)))
		default:
			sb.WriteString(boldGreen.Sprintf("✅ %-8s", stats.LastRTTString))
			if !stats.LastLoss.IsZero() {
				lastLog := fmt.Sprintf(
					" (last loss %s: %s ago for %s)",
					stats.LastLoss.Format("2006-01-02 15:04:05"),
					now.Sub(stats.LastLoss).Round(time.Second),
					stats.LastLossDuration.Round(time.Second/10),
				)
				if width > 0 && d.longestHostLen+12+len(lastLog) >= width {
					_, _ = fmt.Fprintf(&sb, "\n%*s", width, lastLog)
				} else {
					sb.WriteString(lastLog)
				}
			}
		}
		sb.WriteString("\n")
	}

	d.area.Update(sb.String())
}

var (
	boldRed   = pterm.NewStyle(pterm.FgRed, pterm.Bold)
	boldGreen = pterm.NewStyle(pterm.FgGreen, pterm.Bold)
)
