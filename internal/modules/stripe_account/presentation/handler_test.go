package presentation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"GoBank/internal/modules/stripe_account/application"
	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/shared/auth"
)

type mockAccountService struct{}

func (m *mockAccountService) CreateConnectAccount(_ context.Context, _ application.CreateInput) (*domain.CreateAccountResult, error) {
	return nil, nil
}

type mockDocService struct {
	enqueued []string
}

func (m *mockDocService) UploadSessionFilesToConnectAccount(sessionID string) error {
	m.enqueued = append(m.enqueued, sessionID)
	return nil
}

func TestUploadSessionFiles_HTTP202(t *testing.T) {
	docSvc := &mockDocService{}
	h := NewHandler(HandlerOptions{
		Accounts:  &mockAccountService{},
		Documents: docSvc,
	})

	router := NewRouter(RouterOptions{
		Handler: h,
		Auth:    auth.Config{}, // empty secret disables auth for testing
	})

	req := httptest.NewRequest(http.MethodPost, "/stripe-account/upload-files-for-session/session_abc123", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status 202 Accepted, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		StatusCode int    `json:"statusCode"`
		Msg        string `json:"msg"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("expected statusCode 202, got %d", resp.StatusCode)
	}
	expectedMsg := "File upload task added to queue : uploadFileForConnectAccount-session_abc123"
	if resp.Msg != expectedMsg {
		t.Errorf("expected msg %q, got %q", expectedMsg, resp.Msg)
	}

	if len(docSvc.enqueued) != 1 || docSvc.enqueued[0] != "session_abc123" {
		t.Errorf("expected session_abc123 to be enqueued, got %v", docSvc.enqueued)
	}
}

func TestUploadSessionFiles_MethodNotAllowed(t *testing.T) {
	docSvc := &mockDocService{}
	h := NewHandler(HandlerOptions{
		Accounts:  &mockAccountService{},
		Documents: docSvc,
	})

	router := NewRouter(RouterOptions{
		Handler: h,
		Auth:    auth.Config{},
	})

	req := httptest.NewRequest(http.MethodGet, "/stripe-account/upload-files-for-session/session_abc123", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status 405 Method Not Allowed, got %d: %s", rec.Code, rec.Body.String())
	}
}
