package stripe_sdk

import (
	stderrors "errors"
	"net/http"

	apperrors "GoBank/internal/shared/errors"

	"github.com/stripe/stripe-go/v87"
)

// mapError translates a Stripe SDK error into the shared *apperrors.AppError
// so callers never depend on the SDK error type. Non-Stripe errors pass through
// untouched, and the original *stripe.Error is kept as the cause (recoverable
// with AsStripeError) for logging.
func mapError(err error) error {
	if err == nil {
		return nil
	}

	var stripeErr *stripe.Error
	if !stderrors.As(err, &stripeErr) {
		return err
	}

	appErr := stripeToAppError(stripeErr)

	details := make(map[string]any, 4)
	if stripeErr.Code != "" {
		details["stripe_code"] = string(stripeErr.Code)
	}
	if stripeErr.Type != "" {
		details["type"] = string(stripeErr.Type)
	}
	if stripeErr.Param != "" {
		details["param"] = stripeErr.Param
	}
	if stripeErr.RequestID != "" {
		details["request_id"] = stripeErr.RequestID
	}
	if len(details) > 0 {
		appErr = appErr.WithDetails(details)
	}

	return appErr.WithCause(stripeErr)
}

// stripeToAppError classifies by HTTP status first, then by error type/code
// when the SDK surfaced no status.
func stripeToAppError(se *stripe.Error) *apperrors.AppError {
	switch se.HTTPStatusCode {
	case http.StatusUnauthorized:
		return apperrors.New(apperrors.CodeUnauthorized, message(se), http.StatusUnauthorized)
	case http.StatusNotFound:
		return apperrors.New(apperrors.CodeNotFound, message(se), http.StatusNotFound)
	case http.StatusTooManyRequests:
		return apperrors.New(apperrors.CodeRateLimited, message(se), http.StatusTooManyRequests)
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return apperrors.New(apperrors.CodeValidation, message(se), http.StatusBadRequest)
	}

	switch se.Type {
	case stripe.ErrorTypeInvalidRequest:
		return apperrors.New(apperrors.CodeValidation, message(se), http.StatusBadRequest)
	case stripe.ErrorTypeRateLimit:
		return apperrors.New(apperrors.CodeRateLimited, message(se), http.StatusTooManyRequests)
	case stripe.ErrorTypeAPI:
		return apperrors.New(apperrors.CodeUpstreamError, message(se), http.StatusBadGateway)
	}

	if se.Code == stripe.ErrorCodeResourceMissing {
		return apperrors.New(apperrors.CodeNotFound, message(se), http.StatusNotFound)
	}

	status := se.HTTPStatusCode
	if status == 0 {
		status = http.StatusBadGateway
	}
	return apperrors.New(apperrors.CodeUpstreamError, message(se), status)
}

func message(se *stripe.Error) string {
	if se.Msg != "" {
		return se.Msg
	}
	if se.DeveloperMsg != "" {
		return se.DeveloperMsg
	}
	return "stripe: request failed"
}

// IsNotFound reports whether err is a mapped Stripe resource_missing (or 404)
// error.
func IsNotFound(err error) bool {
	var appErr *apperrors.AppError
	if stderrors.As(err, &appErr) {
		return appErr.Code == apperrors.CodeNotFound
	}
	return false
}

// AsStripeError extracts the underlying *stripe.Error, which mapError keeps as
// the cause of every mapped *apperrors.AppError.
func AsStripeError(err error) (*stripe.Error, bool) {
	var se *stripe.Error
	if stderrors.As(err, &se) {
		return se, true
	}
	return nil, false
}
