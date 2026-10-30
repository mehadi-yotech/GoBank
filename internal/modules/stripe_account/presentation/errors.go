package presentation

import (
	"errors"
	"net/http"

	"GoBank/internal/modules/stripe_account/domain"
	apperr "GoBank/internal/shared/errors"
	"GoBank/internal/shared/response"
)

// fail renders an error, separating what the caller may see from what only the
// operator may see: the response body stays generic while the cause is always
// logged.
func (h *Handler) fail(w http.ResponseWriter, err error) {
	appErr := h.classify(err)

	// The AppError message is what the caller sees; the wrapped cause is what
	// makes the failure diagnosable.
	if h.log != nil && appErr.Cause() != nil {
		h.log.Error("request failed",
			"code", appErr.Code,
			"status", appErr.HTTPStatus,
			"error", appErr.Cause(),
		)
	}

	response.Failure(w, appErr)
}

// classify maps an error onto the status and message the caller receives.
func (h *Handler) classify(err error) *apperr.AppError {
	// An explicit AppError is already a deliberate decision by the layer that
	// produced it, so it is passed through untouched.
	var appErr *apperr.AppError
	if errors.As(err, &appErr) {
		return appErr
	}

	// A missing connected account is a real 404, not an internal fault.
	if errors.Is(err, domain.ErrNotFound) {
		return apperr.NotFound("stripe account not found").WithCause(err)
	}

	// Upstream failures are translated rather than flattened, so the caller can
	// tell "Stripe rejected this" apart from "this service is broken".
	var stripeErr domain.StripeStatusError
	if errors.As(err, &stripeErr) {
		return stripeErrorToAppError(stripeErr, err)
	}

	return apperr.Internal("Internal Server Error").WithCause(err)
}

// stripeErrorToAppError maps a Stripe failure onto an HTTP response. Other
// Stripe 4xx map to 502: a 401 or 403 from Stripe means our credentials or
// request are wrong, which is our fault, not the caller's.
func stripeErrorToAppError(stripeErr domain.StripeStatusError, cause error) *apperr.AppError {
	status := stripeErr.HTTPStatus()
	code := stripeErr.StripeErrorCode()

	var appErr *apperr.AppError
	switch status {
	case http.StatusNotFound:
		appErr = apperr.NotFound("stripe account not found").WithCause(cause)
	case http.StatusTooManyRequests:
		appErr = apperr.New(apperr.CodeRateLimited, "stripe rate limit reached", http.StatusTooManyRequests).WithCause(cause)
	case http.StatusBadRequest:
		// Stripe rejected the payload. The caller can act on this, but the
		// message stays generic so Stripe's internal wording is not proxied.
		appErr = apperr.New(apperr.CodeBadRequest, "stripe rejected the request", http.StatusBadGateway).WithCause(cause)
	default:
		appErr = apperr.New(apperr.CodeUpstreamError, "stripe request failed", http.StatusBadGateway).WithCause(cause)
	}

	if code != "" {
		appErr = appErr.WithDetails(map[string]any{"stripeCode": code})
	}
	return appErr
}
