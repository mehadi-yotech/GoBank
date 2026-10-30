// Package auth verifies HS256 JWTs. Verification is reimplemented rather than
// pulled in as a dependency, keeping go.mod small and the code auditable.
//
// Token sources, in precedence order: cookie "access-token", then
// Authorization: Bearer, then ?auth=.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	apperr "GoBank/internal/shared/errors"
	"GoBank/internal/shared/response"
)

type ctxKey string

const ctxKeyPrincipal ctxKey = "auth_principal"

// Error messages are kept byte-identical because the frontend branches on some
// of them.
var (
	ErrSessionExpired = apperr.New(apperr.CodeUnauthorized, "Session Expired!", http.StatusUnauthorized)
	ErrInvalidToken   = apperr.New(apperr.CodeUnauthorized, "Invalid Token!", http.StatusUnauthorized)
	ErrUnauthorized   = apperr.New(apperr.CodeUnauthorized, "Unauthorized", http.StatusUnauthorized)
)

// Claims mirrors the token payload shape.
type Claims struct {
	ExpiresAt int64 `json:"exp"`
	IssuedAt  int64 `json:"iat"`
	NotBefore int64 `json:"nbf"`

	User    json.RawMessage `json:"user"`
	Request *RequestClaim   `json:"request"`
	Data    map[string]any  `json:"data"`
	Scopes  []string        `json:"scopes"`
}

// RequestClaim carries the originating document. _id is either a string or an
// object with an inner "id", which is why it is kept raw.
type RequestClaim struct {
	Limited bool            `json:"limited"`
	ID      json.RawMessage `json:"_id"`
}

// Principal is the authenticated caller, flattened for handlers.
type Principal struct {
	UserID     string
	Identifier string
	Scopes     []string
	Token      string
	Limited    bool
}

// UserStatusChecker verifies a user is still active. It reads the User bounded
// context, so it is injected; when nil the check is skipped.
type UserStatusChecker interface {
	CheckActive(ctx context.Context, userID string) error
}

// Config controls verification behaviour.
type Config struct {
	Secret string
	// Leeway tolerates small clock differences between services.
	Leeway time.Duration
	// UserStatus is the optional cross-context status check.
	UserStatus UserStatusChecker
	// AllowScopeBypass lets a token holding an "order", "supplier:read" or
	// "payment_settle:read" scope skip the user status check. That bypasses
	// revocation entirely, so a disabled account keeps working until the token
	// expires; it defaults to false.
	AllowScopeBypass bool
}

// Middleware returns an authenticating handler.
func Middleware(cfg Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Bypass preflight and lookups that never needed a token.
			if r.Method == http.MethodOptions ||
				r.URL.Query().Get("existingUser") == "true" {
				next.ServeHTTP(w, r)
				return
			}

			token := extractToken(r)
			if token == "" {
				if r.URL.Query().Get("couponcode") != "" {
					next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyPrincipal, Principal{})))
					return
				}
				response.Failure(w, ErrInvalidToken)
				return
			}

			principal, err := Verify(token, cfg.Secret, cfg.Leeway)
			if err != nil {
				response.Failure(w, err)
				return
			}

			if principal.UserID == "" {
				response.Failure(w, ErrUnauthorized)
				return
			}

			if !cfg.AllowScopeBypass || !hasBypassScope(principal.Scopes) {
				if cfg.UserStatus != nil && principal.UserID != "" {
					if err := cfg.UserStatus.CheckActive(r.Context(), principal.UserID); err != nil {
						response.Failure(w, err)
						return
					}
				}
			}

			principal.Token = token
			ctx := context.WithValue(r.Context(), ctxKeyPrincipal, principal)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func extractToken(r *http.Request) string {
	// Cookie takes precedence, then the header, then the query param.
	if cookie, err := r.Cookie("access-token"); err == nil && cookie.Value != "" {
		return strings.TrimSpace(cookie.Value)
	}
	if header := r.Header.Get("Authorization"); header != "" && !strings.Contains(header, "undefined") {
		parts := strings.SplitN(header, " ", 2)
		if len(parts) == 2 {
			return strings.TrimSpace(parts[1])
		}
		return strings.TrimSpace(header)
	}
	return strings.TrimSpace(r.URL.Query().Get("auth"))
}

func hasBypassScope(scopes []string) bool {
	for _, s := range scopes {
		for _, needle := range []string{"order", "supplier:read", "payment_settle:read"} {
			if strings.Contains(s, needle) {
				return true
			}
		}
	}
	return false
}

// Verify validates an HS256 JWT and returns the flattened principal.
func Verify(token, secret string, leeway time.Duration) (Principal, error) {
	var principal Principal

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return principal, ErrInvalidToken
	}

	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return principal, ErrInvalidToken
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return principal, ErrInvalidToken
	}
	// Reject "none" and any algorithm substitution.
	if header.Alg != "HS256" {
		return principal, apperr.Unauthorized("Invalid Token Algorithm")
	}

	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return principal, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return principal, ErrInvalidToken
	}

	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return principal, ErrInvalidToken
	}
	var claims Claims
	if err := json.Unmarshal(payloadJSON, &claims); err != nil {
		return principal, ErrInvalidToken
	}

	now := time.Now().Unix()
	if claims.ExpiresAt != 0 && now > claims.ExpiresAt+int64(leeway.Seconds()) {
		return principal, ErrSessionExpired
	}
	if claims.NotBefore != 0 && now+int64(leeway.Seconds()) < claims.NotBefore {
		return principal, ErrInvalidToken
	}

	principal.Limited = claims.Request != nil && claims.Request.Limited

	// _id may be a string or an object with an inner id; resolveID accepts both.
	if claims.Request != nil && len(claims.Request.ID) > 0 {
		principal.UserID = resolveID(claims.Request.ID)
		principal.Identifier = principal.UserID
	}
	if principal.UserID == "" {
		if id, ok := claims.Data["_id"]; ok {
			principal.UserID = resolveID(id)
			principal.Identifier = principal.UserID
		}
	}
	principal.Scopes = claims.Scopes
	if len(principal.Scopes) == 0 {
		if raw, ok := claims.Data["scopes"]; ok {
			_ = json.Unmarshal(rawOr(raw), &principal.Scopes)
		}
	}

	return principal, nil
}

// resolveID accepts either a JSON string or an object carrying an "id" field.
func resolveID(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case json.RawMessage:
		var asString string
		if err := json.Unmarshal(v, &asString); err == nil {
			return asString
		}
		var asObject struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(v, &asObject); err == nil {
			return asObject.ID
		}
	case map[string]any:
		if id, ok := v["id"].(string); ok {
			return id
		}
	}
	return ""
}

func rawOr(v any) []byte {
	if b, ok := v.([]byte); ok {
		return b
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return encoded
}

// FromContext returns the authenticated principal.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKeyPrincipal).(Principal)
	return p, ok
}

// MustUserID returns the caller's user ID, or "" when unauthenticated.
func MustUserID(ctx context.Context) string {
	p, _ := FromContext(ctx)
	return p.UserID
}

// ErrNoPrincipal is returned when a handler needs authentication but none was
// attached by the middleware.
var ErrNoPrincipal = errors.New("auth: no principal on context")

// SignToken issues an HS256 JWT; verification never depends on it. A ttl of
// zero omits "exp", and a negative ttl produces an already-expired token.
func SignToken(claims map[string]any, secret string, ttl time.Duration) (string, error) {
	if secret == "" {
		return "", fmt.Errorf("auth: empty secret")
	}
	now := time.Now()
	payload := make(map[string]any, len(claims)+2)
	for k, v := range claims {
		payload[k] = v
	}
	payload["iat"] = now.Unix()
	if ttl != 0 {
		payload["exp"] = now.Add(ttl).Unix()
	}

	headerJSON, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(payloadJSON)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
