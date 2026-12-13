package httputil

import (
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
)

var trustedCIDRCache struct {
	mu       sync.RWMutex
	raw      string
	prefixes []netip.Prefix
}

func cachedTrustedPrefixes() []netip.Prefix {
	cidrs := os.Getenv("TRUSTED_PROXY_CIDRS")
	if cidrs == "" {
		cidrs = os.Getenv("TRUSTED_PROXIES")
	}
	if cidrs == "" {
		cidrs = "127.0.0.0/8,::1/128"
	}
	trustedCIDRCache.mu.RLock()
	if trustedCIDRCache.raw == cidrs && trustedCIDRCache.prefixes != nil {
		prefixes := trustedCIDRCache.prefixes
		trustedCIDRCache.mu.RUnlock()
		return prefixes
	}
	trustedCIDRCache.mu.RUnlock()

	var parsed []netip.Prefix
	for _, raw := range strings.Split(cidrs, ",") {
		if prefix, err := netip.ParsePrefix(strings.TrimSpace(raw)); err == nil {
			parsed = append(parsed, prefix)
		}
	}
	trustedCIDRCache.mu.Lock()
	trustedCIDRCache.raw = cidrs
	trustedCIDRCache.prefixes = parsed
	trustedCIDRCache.mu.Unlock()
	return parsed
}

// ExtractClientIP returns the client IP from the request.
// When trustProxy is true, X-Forwarded-For and X-Real-IP headers are checked first.
// Falls back to r.RemoteAddr with proper IPv6 handling via net.SplitHostPort.
func ExtractClientIP(r *http.Request, trustProxy bool) string {
	ip := r.RemoteAddr
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	prefixes := cachedTrustedPrefixes()
	trusted := func(candidate string) bool {
		addr, err := netip.ParseAddr(candidate)
		if err != nil {
			return false
		}
		unmapped := addr.Unmap()
		for _, prefix := range prefixes {
			if prefix.Contains(unmapped) {
				return true
			}
		}
		return false
	}
	if trustProxy && trusted(ip) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				candidate := strings.TrimSpace(parts[i])
				if _, err := netip.ParseAddr(candidate); err != nil {
					return ip
				}
				if !trusted(candidate) {
					return candidate
				}
			}
			return strings.TrimSpace(parts[0])
		}
		if xri := r.Header.Get("X-Real-IP"); xri != "" {
			candidate := strings.TrimSpace(xri)
			if _, err := netip.ParseAddr(candidate); err == nil {
				return candidate
			}
		}
	}
	return ip
}
