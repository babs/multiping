package main

import (
	"testing"
)

func TestParseTarget(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    parsedTarget
		wantErr bool
	}{
		{name: "bare hostname", input: "example.com", want: parsedTarget{host: "example.com"}},
		{name: "bare ipv4", input: "127.0.0.1", want: parsedTarget{host: "127.0.0.1"}},
		{name: "bare ipv6", input: "::1", want: parsedTarget{host: "::1"}},
		{name: "bracketed ipv6", input: "[::1]", want: parsedTarget{host: "::1"}},
		{name: "ip default", input: "ip://example.com", want: parsedTarget{proto: "ip", host: "example.com"}},
		{name: "ip4", input: "ip4://example.com", want: parsedTarget{proto: "ip", ipFamily: "4", host: "example.com"}},
		{name: "ip6 bare", input: "ip6://::1", want: parsedTarget{proto: "ip", ipFamily: "6", host: "::1"}},
		{name: "ip6 bracketed", input: "ip6://[::1]", want: parsedTarget{proto: "ip", ipFamily: "6", host: "::1"}},
		{name: "tcp host port", input: "tcp://example.com:80", want: parsedTarget{proto: "tcp", host: "example.com", port: 80}},
		{name: "tcp4 ipv4 port", input: "tcp4://127.0.0.1:443", want: parsedTarget{proto: "tcp", ipFamily: "4", host: "127.0.0.1", port: 443}},
		{name: "tcp6 ipv6 port", input: "tcp6://[::1]:22", want: parsedTarget{proto: "tcp", ipFamily: "6", host: "::1", port: 22}},
		{name: "empty", input: "", wantErr: true},
		{name: "unsupported scheme", input: "http://example.com", wantErr: true},
		{name: "tcp missing port", input: "tcp://example.com", wantErr: true},
		{name: "tcp missing port ipv6", input: "tcp6://[::1]", wantErr: true},
		{name: "tcp port zero", input: "tcp://example.com:0", wantErr: true},
		{name: "tcp port too high", input: "tcp://example.com:65536", wantErr: true},
		{name: "tcp port non-numeric", input: "tcp://example.com:http", wantErr: true},
		{name: "tcp empty host", input: "tcp://:80", wantErr: true},
		{name: "ip4 rejects port", input: "ip4://example.com:80", wantErr: true},
		{name: "ip6 rejects port", input: "ip6://[::1]:80", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseTarget(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseTarget(%q) = %+v, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseTarget(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("parseTarget(%q) = %+v, want %+v", tc.input, got, tc.want)
			}
		})
	}
}

func TestNewPingWrapper_TypesAndValidation(t *testing.T) {
	tw := &TransitionWriter{}

	p, err := NewPingWrapper("tcp4://127.0.0.1:8080", Options{}, tw)
	if err != nil {
		t.Fatalf("tcp wrapper: %v", err)
	}
	tcpW, ok := p.(*TCPPingWrapper)
	if !ok {
		t.Fatalf("got %T, want *TCPPingWrapper", p)
	}
	if tcpW.port != 8080 || tcpW.stats.transitionWriter != tw {
		t.Fatalf("unexpected tcp wrapper state: %+v", tcpW)
	}

	p, err = NewPingWrapper("127.0.0.1", Options{system: true, systemPingOptions: "-c 1"}, tw)
	if err != nil {
		t.Fatalf("system wrapper: %v", err)
	}
	sysW, ok := p.(*SystemPingWrapper)
	if !ok {
		t.Fatalf("got %T, want *SystemPingWrapper", p)
	}
	if sysW.stats.transitionWriter != tw || sysW.pingOptions != "-c 1" {
		t.Fatalf("unexpected system wrapper state: %+v", sysW)
	}

	p, err = NewPingWrapper("127.0.0.1", Options{size: 1472, privileged: true}, tw)
	if err != nil {
		t.Fatalf("probing wrapper: %v", err)
	}
	probW, ok := p.(*ProbingWrapper)
	if !ok {
		t.Fatalf("got %T, want *ProbingWrapper", p)
	}
	if probW.size != 1472 || !probW.privileged || probW.stats.transitionWriter != tw {
		t.Fatalf("unexpected probing wrapper state: %+v", probW)
	}

	if _, err := NewPingWrapper("tcp://127.0.0.1", Options{}, nil); err == nil {
		t.Fatal("expected error for tcp target without port")
	}
}
