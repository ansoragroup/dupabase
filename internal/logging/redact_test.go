package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRedactString_ScrubsSensitivePatterns(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJyb2xlIjoiYW5vbiIsInN1YiI6IjEyMyJ9.signaturepart12345"
	cases := []struct {
		name     string
		input    string
		absent   []string
		expected string
	}{
		{
			name:     "jwt",
			input:    "failed verifying " + jwt,
			absent:   []string{"eyJhbGciOiJIUzI1NiIs", "signaturepart12345"},
			expected: "[REDACTED_JWT]",
		},
		{
			name:     "postgres dsn",
			input:    "dial tcp: postgresql://dupabase_app:SuperSecretPass123@127.0.0.1:5432/dupabase",
			absent:   []string{"SuperSecretPass123", "dupabase_app:SuperSecretPass123"},
			expected: "postgresql://[REDACTED]@127.0.0.1:5432/dupabase",
		},
		{
			name:     "bearer header",
			input:    "Authorization: Bearer abcDEF1234567890_xyz",
			absent:   []string{"abcDEF1234567890_xyz"},
			expected: "Bearer [REDACTED]",
		},
		{
			name:     "openbao token",
			input:    "bao login failed with hvs.CAESIJ1234567890abcdef",
			absent:   []string{"hvs.CAESIJ1234567890abcdef"},
			expected: "[REDACTED_BAO_TOKEN]",
		},
		{
			name:     "email address",
			input:    "user alice.smith@example.com failed login",
			absent:   []string{"alice.smith@example.com"},
			expected: "[REDACTED_EMAIL]",
		},
		{
			name:     "phone number",
			input:    "sms failed for +998901234567",
			absent:   []string{"+998901234567"},
			expected: "[REDACTED_PHONE]",
		},
		{
			name:     "key value secret",
			input:    "pg_dump error password=my_top_secret_pw",
			absent:   []string{"my_top_secret_pw"},
			expected: "password=[REDACTED]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := RedactString(tc.input)
			for _, a := range tc.absent {
				if strings.Contains(out, a) {
					t.Fatalf("expected %q to be scrubbed from %q", a, out)
				}
			}
			if !strings.Contains(out, tc.expected) {
				t.Fatalf("expected %q in %q", tc.expected, out)
			}
		})
	}
}

func TestJSONLogger_RedactsKeysAndErrorStrings(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{
		Level:       slog.LevelInfo,
		ReplaceAttr: RedactAttr,
	}))

	logger.Error("auth_failure",
		"email", "admin@dupabase.com",
		"password", "hunter2!",
		"jwt_token", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sig123456789",
		"error", errors.New("connect postgresql://dupabase:secretpw@db:5432/dupabase failed for bob@example.com"),
	)

	line := buf.String()
	for _, secret := range []string{"admin@dupabase.com", "hunter2!", "sig123456789", "secretpw", "bob@example.com"} {
		if strings.Contains(line, secret) {
			t.Fatalf("secret/PII %q leaked into JSON log: %s", secret, line)
		}
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("log line is not valid JSON: %v (%s)", err, line)
	}
	if parsed["password"] != "[REDACTED]" {
		t.Fatalf("expected redacted password field, got %v", parsed["password"])
	}
	if parsed["email"] != "[REDACTED]" {
		t.Fatalf("expected redacted email field, got %v", parsed["email"])
	}
}

func TestRequestLogger_StripsNewlinesAndRedactsPath(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{
		Level:       slog.LevelInfo,
		ReplaceAttr: RedactAttr,
	})))
	defer slog.SetDefault(prev)

	h := RequestLogger(func(*http.Request) string { return "100.64.0.1\r\n" })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("GET", "/platform/users", nil)
	req.URL.Path = "/platform/user@example.com\nfake=1"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	out := strings.TrimSpace(buf.String())
	if strings.Contains(out, "\n") || strings.Contains(out, "\r") {
		t.Fatalf("expected single-line JSON log without injected newlines, got %q", out)
	}
	if strings.Contains(out, "user@example.com") {
		t.Fatalf("expected email redacted in path, got %q", out)
	}
}
