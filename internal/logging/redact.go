package logging

import (
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const redactedValue = "[REDACTED]"

var sensitiveKeys = map[string]bool{
	"password":              true,
	"platform_password":     true,
	"current_password":      true,
	"new_password":          true,
	"pg_password":           true,
	"pg_password_encrypted": true,
	"token":                 true,
	"access_token":          true,
	"refresh_token":         true,
	"secret":                true,
	"jwt":                   true,
	"jwt_secret":            true,
	"platform_jwt_secret":   true,
	"apikey":                true,
	"api_key":               true,
	"anon_key":              true,
	"service_role_key":      true,
	"authorization":         true,
	"cookie":                true,
	"set-cookie":            true,
	"set_cookie":            true,
	"access_key":            true,
	"secret_key":            true,
	"s3_access_key":         true,
	"s3_secret_key":         true,
	"database_url":          true,
	"migration_database_url": true,
	"dsn":                   true,
	"email":                 true,
	"phone":                 true,
	"backup_encryption_key": true,
	"invite_code":           true,
	"role_id":               true,
	"secret_id":             true,
}

var (
	jwtPattern       = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)
	dsnPattern       = regexp.MustCompile(`(?i)(postgres(?:ql)?://)([^:\s/@]+):([^@\s]+)@`)
	bearerPattern    = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/-]{8,}=*`)
	baoTokenPattern  = regexp.MustCompile(`\b(?:hvs|hvb|hvr)\.[A-Za-z0-9_-]{10,}\b|\bs\.[A-Za-z0-9]{16,}\b`)
	emailPattern     = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	phonePattern     = regexp.MustCompile(`\+(?:998|1|[2-9][0-9]{0,2})[\s\-]?[0-9]{2,4}[\s\-]?[0-9]{3}[\s\-]?[0-9]{2,4}`)
	kvSecretPattern  = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|apikey|api_key|secret_key|access_key)\s*[:=]\s*[^\s,;]+`)
)

// Init configures the default slog logger to emit structured JSON with automatic
// PII, credential, and token redaction.
func Init(level slog.Level) *slog.Logger {
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redactAttr,
	})
	logger := slog.New(handler)
	slog.SetDefault(logger)
	return logger
}

// NewJSONLogger returns a structured JSON logger writing to os.Stdout (or custom handler)
// with the shared redaction ReplaceAttr hook.
func NewJSONLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redactAttr,
	}))
}

// RedactAttr is exported for tests and custom slog handlers.
func RedactAttr(groups []string, a slog.Attr) slog.Attr {
	return redactAttr(groups, a)
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	key := strings.ToLower(strings.TrimSpace(a.Key))
	if isSensitiveKey(key) {
		return slog.String(a.Key, redactedValue)
	}

	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, RedactString(a.Value.String()))
	case slog.KindAny:
		if err, ok := a.Value.Any().(error); ok && err != nil {
			return slog.String(a.Key, RedactString(err.Error()))
		}
	}
	return a
}

func isSensitiveKey(key string) bool {
	if sensitiveKeys[key] {
		return true
	}
	for _, needle := range []string{"password", "secret", "token", "apikey", "api_key", "authorization", "cookie", "dsn"} {
		if strings.Contains(key, needle) {
			return true
		}
	}
	return false
}

// RedactString scrubs JWTs, DB passwords, Bearer tokens, OpenBao tokens, emails, and phones.
func RedactString(s string) string {
	if s == "" {
		return s
	}
	if strings.Contains(s, "://") {
		s = dsnPattern.ReplaceAllString(s, "${1}[REDACTED]@")
	}
	if strings.Contains(s, "eyJ") {
		s = jwtPattern.ReplaceAllString(s, "[REDACTED_JWT]")
	}
	if strings.Contains(s, "earer") || strings.Contains(s, "EARER") {
		s = bearerPattern.ReplaceAllString(s, "Bearer [REDACTED]")
	}
	if strings.Contains(s, "hvs.") || strings.Contains(s, "hvb.") || strings.Contains(s, "hvr.") || strings.Contains(s, "s.") {
		s = baoTokenPattern.ReplaceAllString(s, "[REDACTED_BAO_TOKEN]")
	}
	if strings.Contains(s, "@") {
		s = emailPattern.ReplaceAllString(s, "[REDACTED_EMAIL]")
	}
	if strings.Contains(s, "+") {
		s = phonePattern.ReplaceAllString(s, "[REDACTED_PHONE]")
	}
	if strings.ContainsAny(s, ":=") {
		s = kvSecretPattern.ReplaceAllString(s, "${1}=[REDACTED]")
	}
	return s
}

// SanitizeError returns a redacted string representation of an error.
func SanitizeError(err error) string {
	if err == nil {
		return ""
	}
	return RedactString(err.Error())
}

// statusRecorder captures the HTTP status code written by a downstream handler.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

// RequestLogger emits structured JSON access logs while keeping hot-path
// 2xx/3xx /rest/v1/* and health checks at Debug level unless slow or errored.
func RequestLogger(clientIPFn func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)

			dur := time.Since(start)
			path := r.URL.Path
			level := slog.LevelInfo
			if rec.status < http.StatusBadRequest && dur < 100*time.Millisecond &&
				(strings.HasPrefix(path, "/rest/v1/") || path == "/health" || path == "/healthz") {
				level = slog.LevelDebug
			}
			if !slog.Default().Enabled(r.Context(), level) {
				return
			}

			clientIP := r.RemoteAddr
			if clientIPFn != nil {
				clientIP = clientIPFn(r)
			}
			method := strings.ReplaceAll(strings.ReplaceAll(r.Method, "\n", ""), "\r", "")
			safePath := strings.ReplaceAll(strings.ReplaceAll(RedactString(path), "\n", ""), "\r", "")
			safeIP := strings.ReplaceAll(strings.ReplaceAll(clientIP, "\n", ""), "\r", "")
			slog.Log(r.Context(), level, "http_request",
				"method", method,
				"path", safePath,
				"status", rec.status,
				"duration_ms", dur.Milliseconds(),
				"client_ip", safeIP,
			)
		})
	}
}
