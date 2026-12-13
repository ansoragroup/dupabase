package middleware

import (
	"net"
	"net/http"
	"strings"

	dupaHTTP "github.com/ansoraGROUP/dupabase/internal/httputil"
)

var (
	tailscaleV4Net = mustParseCIDR("100.64.0.0/10")
	tailscaleV6Net = mustParseCIDR("fd7a:115c:a1e0::/48")
)

func mustParseCIDR(cidr string) *net.IPNet {
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		panic(err)
	}
	return ipNet
}

// ParseTrustedProxies parses a comma-separated list of CIDRs or IP addresses.
func ParseTrustedProxies(raw string) []*net.IPNet {
	if strings.TrimSpace(raw) == "" {
		return []*net.IPNet{
			mustParseCIDR("127.0.0.0/8"),
			mustParseCIDR("::1/128"),
			mustParseCIDR("10.240.0.0/16"),
			mustParseCIDR("172.16.0.0/12"),
			mustParseCIDR("192.168.0.0/16"),
		}
	}
	var nets []*net.IPNet
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			if ip := net.ParseIP(item); ip != nil {
				if ip.To4() != nil {
					item += "/32"
				} else {
					item += "/128"
				}
			}
		}
		if _, ipNet, err := net.ParseCIDR(item); err == nil {
			nets = append(nets, ipNet)
		}
	}
	return nets
}

// ClientIP extracts the effective client IP, trusting proxy headers only when
// RemoteAddr belongs to trustedProxies and trustProxy is true.
func ClientIP(r *http.Request, trustProxy bool, trustedProxies []*net.IPNet) net.IP {
	remoteIP := parseRemoteIP(r.RemoteAddr)
	if !trustProxy || remoteIP == nil || !ipInNets(remoteIP, trustedProxies) {
		return remoteIP
	}

	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		if ip := net.ParseIP(xri); ip != nil {
			return ip
		}
	}

	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		// Walk right-to-left to find the first untrusted hop appended by the proxy chain.
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := net.ParseIP(strings.TrimSpace(parts[i]))
			if candidate == nil {
				continue
			}
			if !ipInNets(candidate, trustedProxies) {
				return candidate
			}
		}
		if first := net.ParseIP(strings.TrimSpace(parts[0])); first != nil {
			return first
		}
	}

	// Behind a trusted proxy without forwarded headers: fail closed for Tailscale gate.
	return nil
}

func parseRemoteIP(remoteAddr string) net.IP {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	return net.ParseIP(strings.Trim(host, "[]"))
}

func ipInNets(ip net.IP, nets []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// IsTailscaleIP reports whether ip falls inside Tailscale's CGNAT (100.64.0.0/10)
// or Tailscale IPv6 ULA (fd7a:115c:a1e0::/48) ranges.
func IsTailscaleIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return tailscaleV4Net.Contains(ip) || tailscaleV6Net.Contains(ip)
}

// TailscaleOnly restricts access to clients connecting over Tailscale VPN
// (100.64.0.0/10 or fd7a:115c:a1e0::/48). When allowLoopback is true and the
// direct peer is loopback without proxy headers, local health/SSR calls pass.
func TailscaleOnly(enabled, trustProxy, allowLoopback bool, trustedProxies []*net.IPNet) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if !enabled {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if allowLoopback {
				remoteIP := parseRemoteIP(r.RemoteAddr)
				if remoteIP != nil && remoteIP.IsLoopback() && r.Header.Get("X-Real-IP") == "" && r.Header.Get("X-Forwarded-For") == "" {
					next.ServeHTTP(w, r)
					return
				}
			}

			clientIP := ClientIP(r, trustProxy, trustedProxies)
			if !IsTailscaleIP(clientIP) {
				dupaHTTP.WriteJSON(w, http.StatusForbidden, map[string]string{
					"error": "platform management requires Tailscale VPN access",
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
