package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTailscaleOnly_BlocksPublicIPAndAllowsTailscale(t *testing.T) {
	trusted := ParseTrustedProxies("127.0.0.1/8,10.240.20.0/24")
	mw := TailscaleOnly(true, true, false, trusted)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	cases := []struct {
		name       string
		remoteAddr string
		xRealIP    string
		xff        string
		wantCode   int
	}{
		{
			name:       "direct tailscale ipv4",
			remoteAddr: "100.124.250.123:44444",
			wantCode:   http.StatusOK,
		},
		{
			name:       "tailscale ipv4 via trusted nginx proxy",
			remoteAddr: "10.240.20.1:51234",
			xRealIP:    "100.90.12.34",
			wantCode:   http.StatusOK,
		},
		{
			name:       "tailscale ipv6 via xff",
			remoteAddr: "10.240.20.1:51234",
			xff:        "fd7a:115c:a1e0::1234",
			wantCode:   http.StatusOK,
		},
		{
			name:       "public wan ip via trusted nginx proxy",
			remoteAddr: "10.240.20.1:51234",
			xRealIP:    "203.0.113.10",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "spoofed x-real-ip from untrusted peer",
			remoteAddr: "198.51.100.7:12345",
			xRealIP:    "100.124.250.123",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "trusted proxy missing forwarded ip fails closed",
			remoteAddr: "10.240.20.1:51234",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "private docker bridge ip without tailscale client",
			remoteAddr: "172.17.0.2:12345",
			wantCode:   http.StatusForbidden,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/platform/projects", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xRealIP != "" {
				req.Header.Set("X-Real-IP", tc.xRealIP)
			}
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			rec := httptest.NewRecorder()
			mw.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("got status %d, want %d (body=%s)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}
