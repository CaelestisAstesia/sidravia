package serveraddress

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestResolve(t *testing.T) {
	fallback := netip.MustParseAddr("192.0.2.1")
	resolved := netip.MustParseAddr("192.0.2.2")
	for _, tc := range []struct {
		name, host string
		addr       netip.Addr
		answer     []netip.Addr
		failure    error
		source     string
		want       netip.Addr
	}{
		{"literal", "", fallback, nil, nil, "literal", fallback},
		{"dns", "auth.example", fallback, []netip.Addr{resolved}, nil, "dns", resolved},
		{"no A", "auth.example", fallback, []netip.Addr{netip.IPv6Loopback()}, nil, "fallback", fallback},
		{"failed lookup", "auth.example", fallback, nil, errors.New("DNS unavailable"), "fallback", fallback},
		{"no fallback", "auth.example", netip.Addr{}, nil, nil, "", netip.Addr{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				if host == "" || host != tc.host || network != "ip4" {
					t.Fatal("unexpected lookup")
				}
				return tc.answer, tc.failure
			}
			got, src, err := Resolve(t.Context(), lookup, tc.host, tc.addr, time.Second)
			if src != tc.source || got != tc.want || (err == nil) != tc.want.IsValid() {
				t.Fatalf("address %v source %q error %v", got, src, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	lookup := func(context.Context, string, string) ([]netip.Addr, error) { cancel(); return nil, context.Canceled }
	if _, _, err := Resolve(ctx, lookup, "auth.example", fallback, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation must preempt fallback")
	}
}
