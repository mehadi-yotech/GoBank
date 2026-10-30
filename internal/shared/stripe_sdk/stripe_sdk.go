// Package stripe_sdk is a thin wrapper around the official Stripe Go SDK. It
// owns client construction and normalises SDK errors into the shared
// *errors.AppError so domains depend on one entry point rather than the raw
// SDK. New operations belong here so configuration and error semantics stay
// consistent across domains.
package stripe_sdk

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/stripe/stripe-go/v87"
)

// Config configures the Stripe SDK client.
type Config struct {
	// APIKey is the Stripe secret key: STRIPE_SECRET_KEY in production,
	// TREASURY_SK otherwise. Required.
	APIKey string

	// BaseURL overrides the Stripe API base URL; empty uses the SDK default.
	BaseURL string

	// HTTPClient is optional; when nil the SDK default is used.
	HTTPClient *http.Client

	// MaxNetworkRetries sets how many times the SDK retries network errors.
	// Zero uses the SDK default (2).
	MaxNetworkRetries int64

	// Logger receives SDK logs; nil disables them.
	Logger *slog.Logger
}

// Client is a thin wrapper around stripe.Client.
type Client struct {
	sc *stripe.Client
}

// New builds a Client from cfg. It returns an error when APIKey is empty so
// misconfiguration fails fast at startup.
func New(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fmt.Errorf("stripe_sdk: API key is required")
	}

	backendCfg := &stripe.BackendConfig{
		HTTPClient: cfg.HTTPClient,
		// LevelNull disables the SDK's default stderr logger unless the
		// caller supplies one.
		LeveledLogger: &stripe.LeveledLogger{Level: stripe.LevelNull},
	}
	if cfg.BaseURL != "" {
		backendCfg.URL = stripe.String(cfg.BaseURL)
	}
	if cfg.MaxNetworkRetries > 0 {
		backendCfg.MaxNetworkRetries = stripe.Int64(cfg.MaxNetworkRetries)
	}
	if cfg.Logger != nil {
		backendCfg.LeveledLogger = slogLeveledLogger{logger: cfg.Logger}
	}

	backends := stripe.NewBackendsWithConfig(backendCfg)
	return &Client{sc: stripe.NewClient(cfg.APIKey, stripe.WithBackends(backends))}, nil
}

// SDK returns the underlying Stripe client for operations that are not yet
// wrapped. Prefer adding a typed wrapper method over reaching for this.
func (c *Client) SDK() *stripe.Client {
	return c.sc
}

// slogLeveledLogger adapts *slog.Logger to the SDK's LeveledLoggerInterface.
type slogLeveledLogger struct {
	logger *slog.Logger
}

func (l slogLeveledLogger) Debugf(format string, v ...any) {
	l.logger.Debug(fmt.Sprintf(format, v...))
}

func (l slogLeveledLogger) Infof(format string, v ...any) {
	l.logger.Info(fmt.Sprintf(format, v...))
}

func (l slogLeveledLogger) Warnf(format string, v ...any) {
	l.logger.Warn(fmt.Sprintf(format, v...))
}

func (l slogLeveledLogger) Errorf(format string, v ...any) {
	l.logger.Error(fmt.Sprintf(format, v...))
}
