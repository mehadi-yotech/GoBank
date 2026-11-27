package presentation

import (
	"log/slog"
	"net/http"
	"strings"

	"GoBank/internal/modules/stripe_account/application"
	"GoBank/internal/shared/auth"
	"GoBank/internal/shared/middleware"
	"GoBank/internal/shared/response"
)

// RouterOptions configures the HTTP surface.
type RouterOptions struct {
	Handler *Handler
	Log     *slog.Logger
	// Auth guards the JWT-protected routes only. When Auth.Secret is empty the
	// middleware is skipped entirely so the service can boot in a test
	// environment without signing tokens.
	Auth auth.Config
	// BodyLimit caps request bodies. Zero uses maxBodyBytes.
	BodyLimit int64
}

// knownRoutes lists the registered paths, used only to tell a wrong method
// apart from a genuinely unknown path.
var knownRoutes = map[string]struct{}{
	"/healthz":                                  {},
	"/stripe-account/create":                    {},
	"/stripe-account/webhook":                   {},
	"/stripe-account/webhook/external-accounts": {},
}

func isKnownRoute(path string) bool {
	if strings.HasPrefix(path, "/stripe-account/upload-files-for-session/") {
		return true
	}
	if strings.HasPrefix(path, "/stripe-account/") && strings.HasSuffix(path, "/info-backfill") {
		return true
	}
	if strings.HasPrefix(path, "/stripe-account/") && strings.HasSuffix(path, "/info-backfill/run") {
		return true
	}
	_, ok := knownRoutes[path]
	return ok
}

// NewRouter wires routes and middleware. The liveness probe is mounted outside
// the protected mux because it cannot present a token.
func NewRouter(opts RouterOptions) http.Handler {
	h := opts.Handler
	limit := opts.BodyLimit
	if limit <= 0 {
		limit = maxBodyBytes
	}

	protected := http.NewServeMux()
	protected.HandleFunc("POST /stripe-account/create", h.CreateNewStripeAccount)
	protected.HandleFunc("POST /stripe-account/upload-files-for-session/{session_id}", h.UploadSessionFilesToConnectAccount)
	protected.HandleFunc("GET /stripe-account/{id}/info-backfill", h.GetAccountInfoBackfillState)
	protected.HandleFunc("POST /stripe-account/{id}/info-backfill/run", h.RunAccountInfoBackfill)

	var guarded http.Handler = protected
	if secret := strings.TrimSpace(opts.Auth.Secret); secret != "" {
		guarded = auth.Middleware(auth.Config{
			Secret:           secret,
			Leeway:           opts.Auth.Leeway,
			UserStatus:       opts.Auth.UserStatus,
			AllowScopeBypass: opts.Auth.AllowScopeBypass,
		})(guarded)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.Health)
	mux.HandleFunc("POST /stripe-account/webhook", h.ReceiveWebhookEvents)
	mux.HandleFunc("POST /stripe-account/webhook/external-accounts", h.ReceiveExternalAccountsWebhookEvents)
	mux.Handle("POST /stripe-account/create", guarded)
	mux.Handle("POST /stripe-account/upload-files-for-session/{session_id}", guarded)
	mux.Handle("GET /stripe-account/{id}/info-backfill", guarded)
	mux.Handle("POST /stripe-account/{id}/info-backfill/run", guarded)

	// ServeMux answers unknown paths with plain text, so this fallback produces
	// JSON 404/405 itself to keep both codes correct.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if isKnownRoute(r.URL.Path) {
			response.FailureMsg(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		response.FailureMsg(w, http.StatusNotFound, "route not found")
	})

	var handler http.Handler = mux
	handler = middleware.LimitBody(limit)(handler)

	if opts.Log != nil {
		handler = middleware.Recover(opts.Log)(handler)
		handler = middleware.Logging(opts.Log)(handler)
		handler = middleware.RequestID(handler)
		handler = middleware.CORS(handler)
	}

	return handler
}

// userIDFromContext returns the authenticated subject, or "" on public routes.
func userIDFromContext(r *http.Request) string {
	if principal, ok := auth.FromContext(r.Context()); ok {
		return principal.UserID
	}
	return ""
}

// compile-time assertion that the application services satisfy the handler's
// narrow interfaces.
var _ AccountService = (*application.AccountService)(nil)
var _ DocumentService = (*application.DocumentService)(nil)
