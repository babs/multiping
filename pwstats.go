package main

import (
	"encoding/json"
	"sync"
	"time"
)

type StatsSnapshot struct {
	LastRecv         time.Time
	LastRTT          time.Duration
	LastRTTString    string
	LastLoss         time.Time
	LastLossDuration time.Duration
	LastSeen         time.Duration
	ErrorMessage     string
}

type transitionLogEntry struct {
	Timestamp  string `json:"Timestamp"`
	UnixNano   int64  `json:"UnixNano"`
	Host       string `json:"Host"`
	IP         string `json:"Ip"`
	Transition string `json:"Transition"`
	State      bool   `json:"State"`
}

type PWStats struct {
	mu               sync.Mutex
	lastRecv         time.Time
	lastRTT          time.Duration
	lastRTTString    string
	lastLoss         time.Time
	lastLossDuration time.Duration
	lastSeen         time.Duration
	downSince        time.Time
	state            bool
	initialized      bool
	startupTime      time.Time
	transitionWriter *TransitionWriter
	errorMessage     string
	hostRepr         string
	ipRepr           string
	now              func() time.Time
}

func NewPWStats(transitionWriter *TransitionWriter) *PWStats {
	return &PWStats{
		transitionWriter: transitionWriter,
		now:              time.Now,
	}
}

func (p *PWStats) SetTransitionWriter(tw *TransitionWriter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.transitionWriter = tw
}

func (p *PWStats) SetIdentity(hostRepr, ipRepr string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hostRepr = hostRepr
	p.ipRepr = ipRepr
}

func (p *PWStats) RecordReply(at time.Time, rtt time.Duration, rttString string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastRecv = at
	p.lastRTT = rtt
	p.lastRTTString = rttString
}

func (p *PWStats) SetError(msg string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.errorMessage = msg
}

func (p *PWStats) currentTime() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *PWStats) ComputeState(timeoutThreshold time.Duration) StatsSnapshot {
	p.mu.Lock()

	now := p.currentTime()
	if p.startupTime.IsZero() {
		p.startupTime = now
	}

	hasRecv := !p.lastRecv.IsZero()
	var lastSeen time.Duration
	var newState bool
	if hasRecv {
		lastSeen = now.Sub(p.lastRecv)
		if lastSeen < 0 {
			lastSeen = 0
		}
		newState = lastSeen < timeoutThreshold
	} else {
		lastSeen = now.Sub(p.startupTime)
		newState = false
	}
	p.lastSeen = lastSeen

	var logLine string
	if !p.initialized {
		if newState {
			p.state = true
			p.initialized = true
		} else if now.Sub(p.startupTime) >= timeoutThreshold {
			p.state = false
			p.downSince = p.startupTime
			p.initialized = true
		}
	} else if p.state != newState {
		if newState {
			p.lastLoss = now
			if !p.downSince.IsZero() {
				if p.lastRecv.After(p.downSince) {
					p.lastLossDuration = p.lastRecv.Sub(p.downSince)
				} else {
					p.lastLossDuration = now.Sub(p.downSince)
				}
			}
			p.downSince = time.Time{}
		} else {
			if hasRecv {
				p.downSince = p.lastRecv
			} else {
				p.downSince = now
			}
		}
		p.state = newState
		logLine = formatTransitionLine(now, p.hostRepr, p.ipRepr, newState)
	}

	snap := StatsSnapshot{
		LastRecv:         p.lastRecv,
		LastRTT:          p.lastRTT,
		LastRTTString:    p.lastRTTString,
		LastLoss:         p.lastLoss,
		LastLossDuration: p.lastLossDuration,
		LastSeen:         p.lastSeen,
		ErrorMessage:     p.errorMessage,
	}
	tw := p.transitionWriter
	p.mu.Unlock()

	if logLine != "" && tw != nil {
		_ = tw.WriteString(logLine)
	}

	return snap
}

func formatTransitionLine(now time.Time, hostRepr, ipRepr string, up bool) string {
	transition := "up to down"
	if up {
		transition = "down to up"
	}

	payload, err := json.Marshal(transitionLogEntry{
		Timestamp:  now.String(),
		UnixNano:   now.UnixNano(),
		Host:       hostRepr,
		IP:         ipRepr,
		Transition: transition,
		State:      up,
	})
	if err != nil {
		return ""
	}
	return string(payload) + "\n"
}
