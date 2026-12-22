// Package middleware provides HTTP middleware for trusted proxy handling.
package middleware

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

const (
	xForwardedFor = "X-Forwarded-For"
	xRealIP       = "X-Real-IP"
)

// ParseTrustedProxies parses a list of trusted proxy IP addresses or CIDR
// blocks. Each entry must be a valid IP address or an IP address with a prefix
// length, such as "127.0.0.1" or "10.0.0.0/8".
func ParseTrustedProxies(entries []string) ([]*net.IPNet, error) {
	networks := make([]*net.IPNet, 0, len(entries))
	for _, entry := range entries {
		value := strings.TrimSpace(entry)
		if value == "" {
			return nil, fmt.Errorf("empty trusted proxy address")
		}

		if strings.Contains(value, "/") {
			_, network, err := net.ParseCIDR(value)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", value, err)
			}
			networks = append(networks, network)
			continue
		}

		ip := net.ParseIP(value)
		if ip == nil {
			return nil, fmt.Errorf("invalid trusted proxy address %q", value)
		}
		if ip4 := ip.To4(); ip4 != nil {
			networks = append(networks, &net.IPNet{IP: ip4, Mask: net.CIDRMask(32, 32)})
		} else {
			networks = append(networks, &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)})
		}
	}
	return networks, nil
}

// TrustedProxyRealIP returns middleware that replaces the request's RemoteAddr
// with the client address from forwarding headers only when the direct peer is
// in the trusted proxy list. Requests from any other peer keep their original
// RemoteAddr even if forwarding headers are present.
func TrustedProxyRealIP(trustedProxies []*net.IPNet) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if client := clientIP(r, trustedProxies); client != nil {
				r.RemoteAddr = client.String()
			}
			next.ServeHTTP(w, r)
		})
	}
}

// clientIP returns the forwarded client address when the direct peer is a
// trusted proxy, or nil when forwarding headers must not be trusted.
func clientIP(r *http.Request, trustedProxies []*net.IPNet) net.IP {
	peer := parseRemoteIP(r.RemoteAddr)
	if !isTrustedProxy(peer, trustedProxies) {
		return nil
	}

	if value := r.Header.Get(xForwardedFor); value != "" {
		if ip := forwardedForClient(value, trustedProxies); ip != nil {
			return ip
		}
	}
	if value := strings.TrimSpace(r.Header.Get(xRealIP)); value != "" {
		if ip := parseIP(value); ip != nil {
			return ip
		}
	}
	return nil
}

// forwardedForClient walks an X-Forwarded-For chain from right to left, skipping
// trusted proxies, and returns the first untrusted address. A malformed hop
// makes the whole chain unusable.
func forwardedForClient(header string, trustedProxies []*net.IPNet) net.IP {
	parts := strings.Split(header, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := parseIP(strings.TrimSpace(parts[i]))
		if ip == nil {
			return nil
		}
		if !isTrustedProxy(ip, trustedProxies) {
			return ip
		}
	}
	return parseIP(strings.TrimSpace(parts[0]))
}

func parseRemoteIP(remoteAddr string) net.IP {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	return parseIP(host)
}

func parseIP(value string) net.IP {
	if value == "" {
		return nil
	}
	if ip := net.ParseIP(value); ip != nil {
		return ip
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		return net.ParseIP(host)
	}
	return nil
}

func isTrustedProxy(ip net.IP, trustedProxies []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, network := range trustedProxies {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}
