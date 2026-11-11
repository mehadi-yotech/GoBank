package application

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/platform/cdn"
	"GoBank/internal/platform/workers"
	"GoBank/internal/shared/config"
)

type fakeIdentitySessionRepo struct {
	session      *domain.IdentitySession
	companyInfo  *domain.BusinessCompanyInfo
	globalDocs   []domain.GlobalDocument
	trackerCalls []domain.UploadTrackerEntry
	summaryCalls []domain.UploadSummary
	logs         []domain.SessionActivityLog
}

func (s *fakeIdentitySessionRepo) GetSingleIdentitySessionByID(_ context.Context, sessionID string) (*domain.IdentitySession, error) {
	if s.session != nil && s.session.SessionID == sessionID {
		return s.session, nil
	}
	return nil, domain.ErrNotFound
}

func (s *fakeIdentitySessionRepo) GetSingleBusinessCompanyInfo(_ context.Context, bid, sessionID string) (*domain.BusinessCompanyInfo, error) {
	if s.companyInfo != nil && s.companyInfo.Bid == bid && s.companyInfo.SessionID == sessionID {
		return s.companyInfo, nil
	}
	return nil, domain.ErrNotFound
}

func (s *fakeIdentitySessionRepo) GetGlobalDocumentsByFileIDs(_ context.Context, _ []string) ([]domain.GlobalDocument, error) {
	return s.globalDocs, nil
}

func (s *fakeIdentitySessionRepo) UpdateSessionUploadTracker(_ context.Context, _ string, newResults []domain.UploadTrackerEntry, summary domain.UploadSummary) error {
	s.trackerCalls = append(s.trackerCalls, newResults...)
	s.summaryCalls = append(s.summaryCalls, summary)
	return nil
}

func (s *fakeIdentitySessionRepo) InsertActivityLog(_ context.Context, _ string, entry domain.SessionActivityLog) error {
	s.logs = append(s.logs, entry)
	return nil
}

func TestUploadConnectAccountDocumentsFromIdentitySession_Success(t *testing.T) {
	// 1. Mock CDN server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-file-bytes"))
	}))
	defer server.Close()

	cdnDownloader := cdn.NewDownloader(config.CDNConfig{
		PrivateImagePath: server.URL,
		ImageServer:      "test",
	})

	// 2. Mock Session Repository
	sessionRepo := &fakeIdentitySessionRepo{
		session: &domain.IdentitySession{
			SessionID:              "sess_123",
			Bid:                    "bid_456",
			StripeConnectAccountID: "acct_789",
		},
		companyInfo: &domain.BusinessCompanyInfo{
			Bid:       "bid_456",
			SessionID: "sess_123",
			CompanyInfo: &domain.CompanyInfoProof{
				DocumentsOfProof: map[string]ProofDocMock{
					"incorporation": {Document: "company_inc.pdf", ID: "doc_1"},
				},
				UltimateBeneficialOwnership: &domain.ProofDoc{Document: "ubo.pdf", ID: "ubo_1"},
			},
			Owners: []domain.BusinessCompanyOwner{
				{
					TempUserIDFlag: "flag_owner_1",
					Fname:          "Jane",
					Lname:          "Doe",
					PhoneNumber:    "+447000000000",
					Files: []domain.OwnerFile{
						{FileID: "file_doc_1"},
					},
				},
			},
		},
		globalDocs: []domain.GlobalDocument{
			{
				ID: "file_doc_1",
				Metadata: domain.GlobalDocumentMetadata{
					Step: "Photo Id",
				},
				File: domain.GlobalDocumentFile{
					URL:          "id_front.jpg",
					DocumentFace: "front",
				},
			},
		},
	}

	// 3. Mock Account Repo
	accountRepo := &fakeRepo{
		accounts: []*domain.Account{
			{
				AccountID:    "acct_789",
				BusinessType: domain.BusinessTypeCompany,
			},
		},
		owners: []domain.Owner{
			{
				SourceTempUserIDFlag: "flag_owner_1",
				StripePersonID:       "person_xyz",
				FirstName:            "Jane",
				LastName:             "Doe",
			},
		},
	}

	gateway := &fakeGateway{}
	queue := workers.NewDocumentQueue(10, slog.New(slog.NewTextHandler(io.Discard, nil)))
	queue.Start(1)
	defer queue.Stop()

	svc := NewDocumentService(DocumentServiceConfig{
		SessionRepo: sessionRepo,
		AccountRepo: accountRepo,
		Stripe:      gateway,
		Crypto:      fakeCrypto{},
		Downloader:  cdnDownloader,
		Queue:       queue,
		APIVersion:  "2025-12-15.preview",
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	ctx := context.Background()
	summary, err := svc.UploadConnectAccountDocumentsFromIdentitySession(ctx, "sess_123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if summary.Total != 3 {
		t.Errorf("expected 3 total documents (1 owner + 1 company + 1 UBO), got %d", summary.Total)
	}
	if summary.Uploaded != 3 {
		t.Errorf("expected 3 uploaded documents, got %d", summary.Uploaded)
	}
	if summary.Failed != 0 {
		t.Errorf("expected 0 failed documents, got %d", summary.Failed)
	}

	if len(sessionRepo.trackerCalls) != 3 {
		t.Errorf("expected 3 tracker entries, got %d", len(sessionRepo.trackerCalls))
	}
	if sessionRepo.trackerCalls[2].DocumentType != "ultimate_beneficial_ownership_front" || sessionRepo.trackerCalls[2].SourceCompanyDocKey != "ultimate_beneficial_ownership" {
		t.Errorf("expected UBO tracker entry with source key, got %+v", sessionRepo.trackerCalls[2])
	}
	if len(sessionRepo.logs) != 1 {
		t.Errorf("expected 1 activity log, got %d", len(sessionRepo.logs))
	}
}

type ProofDocMock = domain.ProofDoc

// TestUploadConnectAccountDocumentsFromIdentitySession_MissingCompanyInfo verifies the Node-compatible
// failure path: when business_company_info does not exist for the session,
// document gathering aborts with an error and the failure is still written to
// the session's upload tracker (mirroring "Document gathering failed: ...").
func TestUploadConnectAccountDocumentsFromIdentitySession_MissingCompanyInfo(t *testing.T) {
	sessionRepo := &fakeIdentitySessionRepo{
		session: &domain.IdentitySession{
			SessionID:              "sess_missing_ci",
			Bid:                    "bid_456",
			StripeConnectAccountID: "acct_789",
		},
		// companyInfo intentionally left nil so GetSingleBusinessCompanyInfo returns ErrNotFound
	}

	accountRepo := &fakeRepo{
		accounts: []*domain.Account{
			{
				AccountID:    "acct_789",
				BusinessType: domain.BusinessTypeCompany,
			},
		},
	}

	queue := workers.NewDocumentQueue(10, slog.New(slog.NewTextHandler(io.Discard, nil)))
	queue.Start(1)
	defer queue.Stop()

	svc := NewDocumentService(DocumentServiceConfig{
		SessionRepo: sessionRepo,
		AccountRepo: accountRepo,
		Stripe:      &fakeGateway{},
		Crypto:      fakeCrypto{},
		Downloader:  cdn.NewDownloader(config.CDNConfig{ImageServer: "test"}),
		Queue:       queue,
		APIVersion:  "2025-12-15.preview",
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	summary, err := svc.UploadConnectAccountDocumentsFromIdentitySession(context.Background(), "sess_missing_ci")
	if err == nil {
		t.Fatal("expected an error when business_company_info is missing, got nil")
	}
	if summary != nil {
		t.Errorf("expected nil summary on gathering failure, got %+v", summary)
	}

	// The failed run must still be recorded on the session's upload tracker.
	if len(sessionRepo.summaryCalls) != 1 {
		t.Fatalf("expected 1 tracker write for the failed run, got %d", len(sessionRepo.summaryCalls))
	}
	if len(sessionRepo.trackerCalls) != 0 {
		t.Errorf("expected 0 tracker entries for the failed run, got %d", len(sessionRepo.trackerCalls))
	}
	// No activity log is inserted on this early return (matches Node behaviour).
	if len(sessionRepo.logs) != 0 {
		t.Errorf("expected 0 activity logs for the failed run, got %d", len(sessionRepo.logs))
	}
}
