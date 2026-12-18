// Package serveraddress validates and resolves the IPv4 authentication endpoint.
package serveraddress

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"
)

func validIPv4(a netip.Addr) bool { return a.Is4() && !a.IsUnspecified() && !a.IsMulticast() }
func ValidHostname(s string) bool {
	s = strings.TrimSuffix(s, ".")
	if len(s) > 253 || !strings.Contains(s, ".") || strings.Trim(s, "0123456789.") == "" {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

type Lookup func(context.Context, string, string) ([]netip.Addr, error)

func Resolve(ctx context.Context, lookup Lookup, hostname string, address netip.Addr, timeout time.Duration) (netip.Addr, string, error) {
	if err := ctx.Err(); err != nil {
		return netip.Addr{}, "", err
	}
	if hostname == "" {
		return address, "literal", nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addresses, err := lookup(lookupCtx, "ip4", hostname)
	if ctx.Err() != nil {
		return netip.Addr{}, "", ctx.Err()
	}
	if err == nil {
		for _, a := range addresses {
			if a = a.Unmap(); validIPv4(a) {
				return a, "dns", nil
			}
		}
	}
	if address.IsValid() {
		return address, "fallback", nil
	}
	if err == nil {
		err = errors.New("no usable IPv4 address")
	}
	return netip.Addr{}, "", err
}
