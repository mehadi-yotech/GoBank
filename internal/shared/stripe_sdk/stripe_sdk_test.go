package stripe_sdk

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	apperrors "GoBank/internal/shared/errors"

	"github.com/stripe/stripe-go/v87"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()

	server := httptest.NewServer(handler)

	client, err := New(Config{
		APIKey:  "sk_test_123",
		BaseURL: server.URL,
	})
	if err != nil {
		server.Close()
		t.Fatalf("New() error = %v", err)
	}
	return client, server
}

func TestNewRequiresAPIKey(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("New() with empty API key: want error, got nil")
	}
}

func TestCreateAccount(t *testing.T) {
	var gotMethod, gotPath, gotAuth string

	client, server := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = r.ParseForm()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"acct_123","object":"account"}`))
	})
	defer server.Close()

	account, err := client.CreateAccount(context.Background(), &stripe.AccountCreateParams{
		Type:    stripe.String(string(stripe.AccountTypeCustom)),
		Country: stripe.String("GB"),
	})
	if err != nil {
		t.Fatalf("CreateAccount() error = %v", err)
	}
	if account.ID != "acct_123" {
		t.Fatalf("account.ID = %q, want acct_123", account.ID)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/v1/accounts" {
		t.Errorf("path = %q, want /v1/accounts", gotPath)
	}
	if want := "Bearer sk_test_123"; gotAuth != want {
		t.Errorf("Authorization = %q, want %q", gotAuth, want)
	}
}

func TestCreatePersonInjectsAccountInPath(t *testing.T) {
	var gotPath string

	client, server := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"person_123","object":"person"}`))
	})
	defer server.Close()

	person, err := client.CreatePerson(context.Background(), "acct_123", &stripe.PersonCreateParams{
		FirstName: stripe.String("Ada"),
		LastName:  stripe.String("Lovelace"),
	})
	if err != nil {
		t.Fatalf("CreatePerson() error = %v", err)
	}
	if person.ID != "person_123" {
		t.Fatalf("person.ID = %q, want person_123", person.ID)
	}
	if gotPath != "/v1/accounts/acct_123/persons" {
		t.Errorf("path = %q, want /v1/accounts/acct_123/persons", gotPath)
	}
}

func TestUpdateAccount(t *testing.T) {
	var gotMethod, gotPath string

	client, server := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"acct_123","object":"account"}`))
	})
	defer server.Close()

	account, err := client.UpdateAccount(context.Background(), "acct_123", &stripe.AccountUpdateParams{
		Email: stripe.String("ops@example.com"),
	})
	if err != nil {
		t.Fatalf("UpdateAccount() error = %v", err)
	}
	if account.ID != "acct_123" {
		t.Fatalf("account.ID = %q, want acct_123", account.ID)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/v1/accounts/acct_123" {
		t.Errorf("path = %q, want /v1/accounts/acct_123", gotPath)
	}
}

func TestMapErrorValidation(t *testing.T) {
	client, server := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"parameter_invalid_empty","message":"You must provide a value.","param":"capabilities"}}`))
	})
	defer server.Close()

	_, err := client.CreateAccount(context.Background(), &stripe.AccountCreateParams{})
	if err == nil {
		t.Fatal("CreateAccount() error = nil, want mapped error")
	}

	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("error type = %T, want *apperrors.AppError", err)
	}
	if appErr.Code != apperrors.CodeValidation {
		t.Errorf("code = %q, want %q", appErr.Code, apperrors.CodeValidation)
	}
	if appErr.HTTPStatus != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", appErr.HTTPStatus, http.StatusBadRequest)
	}
	if appErr.Details["stripe_code"] != "parameter_invalid_empty" {
		t.Errorf("stripe_code = %v, want parameter_invalid_empty", appErr.Details["stripe_code"])
	}
	if appErr.Details["param"] != "capabilities" {
		t.Errorf("param = %v, want capabilities", appErr.Details["param"])
	}

	if _, ok := AsStripeError(err); !ok {
		t.Error("AsStripeError() = false, want true")
	}
}

func TestMapErrorNotFound(t *testing.T) {
	client, server := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such account."}}`))
	})
	defer server.Close()

	_, err := client.RetrieveAccount(context.Background(), "acct_missing", nil)
	if err == nil {
		t.Fatal("RetrieveAccount() error = nil, want mapped error")
	}
	if !IsNotFound(err) {
		t.Errorf("IsNotFound(%v) = false, want true", err)
	}

	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("error type = %T, want *apperrors.AppError", err)
	}
	if appErr.HTTPStatus != http.StatusNotFound {
		t.Errorf("status = %d, want %d", appErr.HTTPStatus, http.StatusNotFound)
	}
}
