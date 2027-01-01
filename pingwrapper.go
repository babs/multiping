package main

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

type Pinger interface {
	Start(ctx context.Context) error
	Stop()
	Host() string
	CalcStats(timeoutThreshold time.Duration) StatsSnapshot
}

type parsedTarget struct {
	proto    string
	ipFamily string
	host     string
	port     int
}

func parseTarget(raw string) (parsedTarget, error) {
	if raw == "" {
		return parsedTarget{}, fmt.Errorf("empty host")
	}

	if !strings.Contains(raw, "://") {
		host := stripBrackets(raw)
		if host == "" {
			return parsedTarget{}, fmt.Errorf("%s: empty host", raw)
		}
		return parsedTarget{host: host}, nil
	}

	scheme, rest, _ := strings.Cut(raw, "://")
	if rest == "" {
		return parsedTarget{}, fmt.Errorf("%s: empty host", raw)
	}

	var proto, ipFamily string
	switch scheme {
	case "ip":
		proto = "ip"
	case "ip4":
		proto = "ip"
		ipFamily = "4"
	case "ip6":
		proto = "ip"
		ipFamily = "6"
	case "tcp":
		proto = "tcp"
	case "tcp4":
		proto = "tcp"
		ipFamily = "4"
	case "tcp6":
		proto = "tcp"
		ipFamily = "6"
	default:
		return parsedTarget{}, fmt.Errorf("%s: unsupported scheme %q", raw, scheme)
	}

	if proto == "tcp" {
		host, portStr, err := net.SplitHostPort(rest)
		if err != nil {
			return parsedTarget{}, fmt.Errorf("%s: tcp probing requires host:port: %w", raw, err)
		}
		if host == "" {
			return parsedTarget{}, fmt.Errorf("%s: empty host", raw)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			return parsedTarget{}, fmt.Errorf("%s: tcp probing port invalid: %q", raw, portStr)
		}
		return parsedTarget{
			proto:    proto,
			ipFamily: ipFamily,
			host:     host,
			port:     port,
		}, nil
	}

	// Reject explicit host:port or [ipv6]:port on ip:// schemes without breaking bare IPv6 literals.
	if strings.Contains(rest, "]:") || strings.Count(rest, ":") == 1 {
		return parsedTarget{}, fmt.Errorf("%s: port is not supported for %s targets", raw, scheme)
	}
	host := stripBrackets(rest)
	if host == "" {
		return parsedTarget{}, fmt.Errorf("%s: empty host", raw)
	}
	return parsedTarget{
		proto:    proto,
		ipFamily: ipFamily,
		host:     host,
	}, nil
}

func stripBrackets(host string) string {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host[1 : len(host)-1]
	}
	return host
}

func NewPingWrapper(host string, options Options, transitionWriter *TransitionWriter) (Pinger, error) {
	target, err := parseTarget(host)
	if err != nil {
		return nil, err
	}

	ipAddr, err := resolveHost(target.host, target.ipFamily)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", host, err)
	}

	stats := NewPWStats(transitionWriter)

	if target.proto == "tcp" {
		return &TCPPingWrapper{
			host:  target.host,
			ip:    ipAddr,
			port:  target.port,
			stats: stats,
		}, nil
	}

	if options.system {
		return &SystemPingWrapper{
			host:        host,
			ip:          ipAddr,
			stats:       stats,
			pingOptions: options.systemPingOptions,
		}, nil
	}

	return &ProbingWrapper{
		host:       host,
		ip:         ipAddr,
		privileged: options.privileged,
		size:       options.size,
		stats:      stats,
	}, nil
}

func resolveHost(host, ipFamily string) (*net.IPAddr, error) {
	return net.ResolveIPAddr("ip"+ipFamily, host)
}
