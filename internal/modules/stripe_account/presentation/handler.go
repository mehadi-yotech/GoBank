// Package presentation adapts HTTP to the stripe_account application layer.
//
// It owns only transport concerns: routing, JSON binding, and rendering the
// response envelopes the existing frontend already consumes. No business rule
// lives here.
package presentation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"GoBank/internal/modules/stripe_account/application"
	"GoBank/internal/modules/stripe_account/domain"
	apperr "GoBank/internal/shared/errors"
	"GoBank/internal/shared/response"
)

// maxBodyBytes caps request bodies. An unbounded read would let a caller
// allocate arbitrary memory.
const maxBodyBytes = 1 << 20 // 1 MiB

// AccountService is the application surface this package depends on. It is an
// interface so handlers can be tested without a database or Stripe.
type AccountService interface {
	CreateConnectAccount(ctx context.Context, in application.CreateInput) (*domain.CreateAccountResult, error)
}

// DocumentService is the application surface for document uploads.
type DocumentService interface {
	UploadSessionFilesToConnectAccount(sessionID string) error
}

// Handler serves the Stripe Connect Account HTTP API.
type Handler struct {
	accounts  AccountService
	documents DocumentService
	health    func(context.Context) error
	log       *slog.Logger
}

// HandlerOptions carries the handler's collaborators.
type HandlerOptions struct {
	Accounts  AccountService
	Documents DocumentService
	// Health reports dependency readiness. A nil value reports healthy, which
	// keeps liveness usable when no probes are configured.
	Health func(context.Context) error
	Log    *slog.Logger
}

// NewHandler builds the HTTP handler.
func NewHandler(opts HandlerOptions) *Handler {
	return &Handler{
		accounts:  opts.Accounts,
		documents: opts.Documents,
		health:    opts.Health,
		log:       opts.Log,
	}
}

// CreateNewStripeAccount handles POST /stripe-account/create.
func (h *Handler) CreateNewStripeAccount(w http.ResponseWriter, r *http.Request) {
	log := h.requestLogger(r)
	log.Info("create account request received", slog.String("method", r.Method), slog.String("path", r.URL.Path))
	if r.Method != http.MethodPost {
		response.FailureMsg(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	req, err := decodeCreateRequest(r)
	if err != nil {
		h.fail(w, err)
		return
	}

	// The JWT middleware has already put the authenticated user in the context;
	// IP and user agent are recorded in the Stripe declaration object.
	result, err := h.accounts.CreateConnectAccount(r.Context(), application.CreateInput{
		Request:   req,
		Rid:       req.Rid,
		UserID:    userIDFromContext(r),
		RequestIP: clientIP(r),
		UserAgent: r.UserAgent(),
	})
	if err != nil {
		// A validation failure carries the full error array, so it is rendered
		// in detail rather than flattened to a message.
		var vErr *application.ValidationError
		if errors.As(err, &vErr) {
			log.Warn("create account validation failed", slog.Int("error_count", vErr.Result.ErrorCount))
			writeValidationFailure(w, vErr)
			return
		}
		h.fail(w, err)
		return
	}
	log.Info("create account request succeeded", slog.String("account_id", result.AccountID), slog.Int("person_count", len(result.PersonIDs)))

	// Deliberately no "alreadyExists" flag: no existence check is performed, so
	// advertising one would imply a guarantee that does not exist.
	body := map[string]any{
		"accountId": result.AccountID,
		"personIds": result.PersonIDs,
	}
	// Present only when the request attached a bank, so clients that never send
	// one keep reading the exact response they always did.
	if result.BankDetail != nil {
		body["bankAccountId"] = result.BankDetail.StripeBankAccountID
	}

	response.Created(w, "Stripe account created", body)
}

// Health handles GET /healthz.
func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	if h.health != nil {
		if err := h.health(r.Context()); err != nil {
			h.requestLogger(r).Error("health check degraded", slog.Any("error", err))
			response.OK(w, "degraded", map[string]any{"database": "unavailable"})
			return
		}
	}
	h.requestLogger(r).Debug("health check passed")
	response.OKData(w, map[string]any{"status": "ok"})
}

// clientIP resolves the caller's address: the first X-Forwarded-For entry, then
// X-Real-IP, then the transport remote address.
func clientIP(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		if first := strings.TrimSpace(strings.Split(forwarded, ",")[0]); first != "" {
			return first
		}
	}
	if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
		return realIP
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// decodeCreateRequest binds and normalises the create payload. Unknown fields
// are ignored so callers that send extra keys keep working.
func decodeCreateRequest(r *http.Request) (*application.CreateAccountRequest, error) {
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	if err != nil {
		return nil, apperr.Validation("could not read request body", nil)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, apperr.Validation("request body is required", nil)
	}

	var req application.CreateAccountRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, apperr.Validation("malformed JSON body", nil)
	}
	return &req, nil
}

// writeValidationFailure renders the legacy validation envelope, which puts the
// full error array in `body` rather than a single message.
func writeValidationFailure(w http.ResponseWriter, vErr *application.ValidationError) {
	response.Validation(w, map[string]any{
		"valid":       false,
		"error_count": vErr.Result.ErrorCount,
		"errors":      vErr.Result.Errors,
	})
}

// UploadSessionFilesToConnectAccount handles POST /stripe-account/upload-files-for-session/{session_id}.
func (h *Handler) UploadSessionFilesToConnectAccount(w http.ResponseWriter, r *http.Request) {
	log := h.requestLogger(r)
	if r.Method != http.MethodPost {
		response.FailureMsg(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	sessionID := r.PathValue("session_id")
	if sessionID == "" {
		log.Warn("upload request missing session id")
		// Fallback for sub-routes or non-standard router extraction
		trimmed := strings.TrimPrefix(r.URL.Path, "/stripe-account/upload-files-for-session/")
		sessionID = strings.Trim(trimmed, "/")
	}

	if sessionID == "" {
		response.FailureMsg(w, http.StatusBadRequest, "session_id parameter is required")
		return
	}

	if h.documents == nil {
		log.Error("upload service is not configured")
		response.FailureMsg(w, http.StatusInternalServerError, "document service not configured")
		return
	}

	if err := h.documents.UploadSessionFilesToConnectAccount(sessionID); err != nil {
		log.Error("could not enqueue document upload", slog.String("session_id", sessionID), slog.Any("error", err))
		h.fail(w, err)
		return
	}
	log.Info("document upload enqueued", slog.String("session_id", sessionID))

	msg := fmt.Sprintf("File upload task added to queue : uploadFileForConnectAccount-%s", sessionID)
	response.Accepted(w, msg)
}

func (h *Handler) requestLogger(r *http.Request) *slog.Logger {
	if h.log == nil {
		return slog.Default()
	}
	return h.log
}
