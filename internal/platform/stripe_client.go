// Package platform hosts cross-cutting outbound integrations that are not owned
// by any single bounded context. The Stripe HTTP client lives here because
// several modules call it.
package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/shared/config"
)

// StripeClient is a dependency-light Stripe v2 REST client. The official SDK
// is avoided because the v2 endpoints used here are preview-versioned and need
// an explicit Stripe-Version header, so raw HTTP is simpler.
type StripeClient struct {
	baseURL    string
	apiKey     string
	apiVersion string
	// closeAPIVersion is pinned separately: closing accounts uses a newer
	// preview version than creating them.
	closeAPIVersion string
	http            *http.Client
	log             *slog.Logger
	sleep           func(ctx context.Context, d time.Duration) error
	rand            *rand.Rand

	maxAttempts int
	maxBackoff  time.Duration
}

// Compile-time check that the client satisfies the domain port.
var _ domain.StripeGateway = (*StripeClient)(nil)

// StripeClientOptions configures the client.
type StripeClientOptions struct {
	Config config.StripeConfig
	Logger *slog.Logger
	// HTTPClient overrides the default, which exists for test injection.
	HTTPClient *http.Client
}

// NewStripeClient builds a client from validated configuration.
func NewStripeClient(opts StripeClientOptions) (*StripeClient, error) {
	apiKey := opts.Config.Secret("production")
	// Secret already handles environment selection; fall back for local runs.
	if apiKey == "" {
		apiKey = opts.Config.TreasuryKey
	}
	if apiKey == "" {
		return nil, errors.New("platform: no Stripe API key configured")
	}

	baseURL := opts.Config.BaseURL
	if baseURL == "" {
		baseURL = "https://api.stripe.com"
	}
	baseURL = strings.TrimSuffix(baseURL, "/")

	apiVersion := opts.Config.APIVersion
	if apiVersion == "" {
		apiVersion = DefaultAPIVersion
	}
	closeVersion := opts.Config.CloseAPIVersion
	if closeVersion == "" {
		closeVersion = DefaultCloseAPIVersion
	}

	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}

	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}

	return &StripeClient{
		baseURL:         baseURL,
		apiKey:          apiKey,
		apiVersion:      apiVersion,
		closeAPIVersion: closeVersion,
		http:            httpClient,
		log:             log,
		sleep:           sleepCtx,
		rand:            rand.New(rand.NewSource(time.Now().UnixNano())),
		maxAttempts:     MaxAttempts,
		maxBackoff:      MaxBackoff,
	}, nil
}

// API version defaults for the v2 endpoints.
const (
	DefaultAPIVersion      = "2025-12-15.preview"
	DefaultCloseAPIVersion = "2026-03-25.preview"

	// MaxAttempts counts the initial try plus retries.
	MaxAttempts = 4
	// MaxBackoff caps the exponential growth.
	MaxBackoff = 30 * time.Second
)

// retryableStatuses are the statuses worth retrying.
var retryableStatuses = map[int]bool{
	http.StatusTooManyRequests:     true, // 429
	http.StatusInternalServerError: true, // 500
	http.StatusBadGateway:          true, // 502
	http.StatusServiceUnavailable:  true, // 503
	http.StatusGatewayTimeout:      true, // 504
}

// StripeError is a structured API failure.
type StripeError struct {
	StatusCode int
	Type       string
	Code       string
	Message    string
	Param      string
	RequestID  string
	Body       string

	// retryAfterDur holds the raw Retry-After header, which may be either a
	// number of seconds or an HTTP date.
	retryAfterDur string
}

// HTTPStatus implements domain.StripeStatusError.
func (e *StripeError) HTTPStatus() int { return e.StatusCode }

// StripeErrorCode implements domain.StripeStatusError.
func (e *StripeError) StripeErrorCode() string { return e.Code }

func (e *StripeError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = e.Body
	}
	if e.Code != "" {
		return fmt.Sprintf("stripe: %s (status %d, code %s, request %s)",
			msg, e.StatusCode, e.Code, e.RequestID)
	}
	return fmt.Sprintf("stripe: %s (status %d, request %s)", msg, e.StatusCode, e.RequestID)
}

// IsNotFound reports a 404, which callers treat as "no such connected account".
func (e *StripeError) IsNotFound() bool { return e.StatusCode == http.StatusNotFound }

// IsRetryable reports whether another attempt could succeed. Status 0 means the
// request never reached Stripe, which is transient.
func (e *StripeError) IsRetryable() bool {
	return e.StatusCode == 0 || retryableStatuses[e.StatusCode]
}

// retryWithBackoff retries fn while the error is transient. Retry-After takes
// precedence over the computed delay because it is the server's explicit
// instruction.
func (c *StripeClient) retryWithBackoff(ctx context.Context, op string, fn func() error) error {
	var lastErr error

	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		// Cancellation is checked before every attempt, not just the first.
		if err := ctx.Err(); err != nil {
			return err
		}

		lastErr = fn()
		if lastErr == nil {
			return nil
		}

		var stripeErr *StripeError
		if !errors.As(lastErr, &stripeErr) || !stripeErr.IsRetryable() {
			return lastErr
		}

		if attempt == c.maxAttempts {
			break
		}

		delay := c.backoffDelay(attempt, stripeErr)
		c.log.Warn("stripe call failed, retrying",
			slog.String("op", op),
			slog.Int("attempt", attempt),
			slog.Int("status", stripeErr.StatusCode),
			slog.String("code", stripeErr.Code),
			slog.Duration("delay", delay),
		)

		if err := c.sleep(ctx, delay); err != nil {
			return err
		}
	}

	return fmt.Errorf("platform: %s failed after %d attempts: %w", op, c.maxAttempts, lastErr)
}

// backoffDelay computes exponential backoff with full jitter, which avoids a
// thundering herd when many requests hit Stripe at once.
func (c *StripeClient) backoffDelay(attempt int, stripeErr *StripeError) time.Duration {
	if stripeErr != nil && stripeErr.retryAfter() > 0 {
		if d := stripeErr.retryAfter(); d <= c.maxBackoff {
			return d
		}
		return c.maxBackoff
	}

	// 2^attempt seconds: 2s, 4s, 8s, ...
	backoff := time.Duration(math.Pow(2, float64(attempt))) * time.Second
	if backoff > c.maxBackoff {
		backoff = c.maxBackoff
	}

	jitter := time.Duration(c.rand.Int63n(int64(500 * time.Millisecond)))
	if total := backoff + jitter; total < c.maxBackoff {
		return total
	}
	return c.maxBackoff
}

// RetryAfter reports how long Stripe asked the caller to wait, or 0 when
// absent or unparseable. It is exported so an HTTP layer can pass the
// instruction through to its own client.
func (e *StripeError) RetryAfter() time.Duration {
	return e.retryAfter()
}

// retryAfter pulls the Retry-After header, which is stored on StripeError.
func (e *StripeError) retryAfter() time.Duration {
	if e.retryAfterDur == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(e.retryAfterDur); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(e.retryAfterDur); err == nil {
		if d := time.Until(when); d > 0 {
			return d
		}
	}
	return 0
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// doRequest performs one Stripe call with retries, decoding the JSON response.
func (c *StripeClient) doRequest(ctx context.Context, op, method, path string, body any, headers map[string]string, out any) error {
	return c.retryWithBackoff(ctx, op, func() error {
		var reader io.Reader
		if body != nil {
			encoded, err := json.Marshal(body)
			if err != nil {
				return fmt.Errorf("platform: encode %s request: %w", op, err)
			}
			reader = bytes.NewReader(encoded)
		}

		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
		if err != nil {
			return fmt.Errorf("platform: build %s request: %w", op, err)
		}

		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		req.Header.Set("Stripe-Version", c.apiVersion)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := c.http.Do(req)
		if err != nil {
			// Transport failures are transient by nature; wrap them so the retry
			// loop treats them as retryable.
			return &StripeError{StatusCode: 0, Message: err.Error()}
		}
		defer resp.Body.Close()

		respBody, err := io.ReadAll(resp.Body)
		if err != nil {
			return &StripeError{StatusCode: resp.StatusCode, Message: err.Error(),
				RequestID: resp.Header.Get("Request-Id")}
		}

		if resp.StatusCode >= 400 {
			return parseStripeError(resp, respBody)
		}

		if out == nil || len(respBody) == 0 {
			return nil
		}
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("platform: decode %s response: %w", op, err)
		}
		return nil
	})
}

func parseStripeError(resp *http.Response, body []byte) *StripeError {
	stripeErr := &StripeError{
		StatusCode:    resp.StatusCode,
		RequestID:     resp.Header.Get("Request-Id"),
		retryAfterDur: resp.Header.Get("Retry-After"),
		Body:          string(body),
	}

	var envelope struct {
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
			Param   string `json:"param"`
		} `json:"error"`
		// v2 sometimes returns a flat error object.
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil {
		stripeErr.Type = envelope.Error.Type
		stripeErr.Code = envelope.Error.Code
		stripeErr.Message = envelope.Error.Message
		stripeErr.Param = envelope.Error.Param
		if stripeErr.Message == "" {
			stripeErr.Message = envelope.Message
		}
		if stripeErr.Code == "" {
			stripeErr.Code = envelope.Code
		}
	}
	return stripeErr
}
