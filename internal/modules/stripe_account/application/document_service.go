package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/platform/cdn"
	"GoBank/internal/platform/workers"
)

// DocumentServiceConfig supplies collaborators for document upload orchestration.
type DocumentServiceConfig struct {
	SessionRepo domain.IdentityVerificationSessionRepository
	AccountRepo domain.AccountRepository
	Stripe      domain.StripeGateway
	Crypto      domain.CryptoPort
	Downloader  *cdn.Downloader
	Queue       *workers.DocumentQueue
	APIVersion  string
	Logger      *slog.Logger
}

// DocumentService coordinates document collection, CDN download, Stripe file upload,
// and session tracking.
type DocumentService struct {
	sessionRepo domain.IdentityVerificationSessionRepository
	accountRepo domain.AccountRepository
	stripe      domain.StripeGateway
	crypto      domain.CryptoPort
	downloader  *cdn.Downloader
	queue       *workers.DocumentQueue
	apiVersion  string
	log         *slog.Logger
}

// NewDocumentService creates a new DocumentService instance.
func NewDocumentService(cfg DocumentServiceConfig) *DocumentService {
	apiVersion := cfg.APIVersion
	if apiVersion == "" {
		apiVersion = "2025-12-15.preview"
	}

	return &DocumentService{
		sessionRepo: cfg.SessionRepo,
		accountRepo: cfg.AccountRepo,
		stripe:      cfg.Stripe,
		crypto:      cfg.Crypto,
		downloader:  cfg.Downloader,
		queue:       cfg.Queue,
		apiVersion:  apiVersion,
		log:         cfg.Logger,
	}
}

// UploadSessionFilesToConnectAccount — Node.js equivalent:
// StripeAccountController.uploadSessionFilesToConnectAccount
// (route POST /stripe-account/upload-files-for-session/:session_id).
// It schedules document processing for a session in the background queue.
func (s *DocumentService) UploadSessionFilesToConnectAccount(sessionID string) error {
	if sessionID == "" {
		return errors.New("session_id cannot be empty")
	}

	task := func(ctx context.Context) error {
		s.log.Info("processing queued session document upload", slog.String("session_id", sessionID))
		_, err := s.UploadConnectAccountDocumentsFromIdentitySession(ctx, sessionID)
		if err != nil {
			s.log.Error("session document upload failed",
				slog.String("session_id", sessionID),
				slog.Any("error", err),
			)
			return err
		}
		s.log.Info("session document upload completed successfully", slog.String("session_id", sessionID))
		return nil
	}

	if ok := s.queue.Enqueue(task); !ok {
		return errors.New("background task queue is shutting down")
	}
	return nil
}

// UploadConnectAccountDocumentsFromIdentitySession — Node.js equivalent:
// StripeAccountServices.uploadConnectAccountDocumentsFromIdentitySession_v2.
// Runs the end-to-end document synchronization for an identity
// verification session.
func (s *DocumentService) UploadConnectAccountDocumentsFromIdentitySession(ctx context.Context, sessionID string) (*domain.UploadSummary, error) {
	// 1. Fetch identity verification session from MongoDB
	session, err := s.sessionRepo.GetSingleIdentitySessionByID(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("lookup session %s: %w", sessionID, err)
	}

	accountID := session.StripeConnectAccountID
	bid := session.Bid
	if accountID == "" || bid == "" || session.SessionID == "" {
		return nil, errors.New("missing required session fields (stripe_connect_account_id, bid, or session_id)")
	}

	// 2. Resolve company proof documents from MongoDB (business_company_info).
	// The Node source aborts document gathering with a "Document gathering
	// failed" tracker write when business_company_info is missing; replicating
	// that here instead of silently uploading an empty payload.
	companyInfo, err := s.sessionRepo.GetSingleBusinessCompanyInfo(ctx, bid, sessionID)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			return nil, fmt.Errorf("lookup business_company_info (bid=%s session=%s): %w", bid, sessionID, err)
		}

		gatherSummary := domain.UploadSummary{
			LastRunAt: time.Now(),
			AccountID: accountID,
		}
		if updateErr := s.sessionRepo.UpdateSessionUploadTracker(ctx, sessionID, nil, gatherSummary); updateErr != nil {
			s.log.Error("failed to update session upload tracker in mongo", slog.Any("error", updateErr))
		}

		return nil, fmt.Errorf("document gathering failed: Business company info document not found in database (bid=%s session=%s)", bid, sessionID)
	}
	var companyDoc *domain.DocumentToUpload
	if companyInfo != nil && companyInfo.CompanyInfo != nil && len(companyInfo.CompanyInfo.DocumentsOfProof) > 0 {
		for key, doc := range companyInfo.CompanyInfo.DocumentsOfProof {
			if doc.Document != "" {
				companyDoc = &domain.DocumentToUpload{
					Type:     "company_document_front",
					FilePath: doc.Document,
					Source: domain.DocumentSource{
						CompanyDocKey: key,
						CompanyDocID:  doc.ID,
					},
				}
				break
			}
		}
	}
	var uboDoc *domain.DocumentToUpload
	if companyInfo != nil && companyInfo.CompanyInfo != nil {
		proof := companyInfo.CompanyInfo.UltimateBeneficialOwnership
		if proof != nil && proof.Document != "" {
			uboDoc = &domain.DocumentToUpload{
				Type:     "ultimate_beneficial_ownership_front",
				FilePath: proof.Document,
				Source: domain.DocumentSource{
					CompanyDocKey: "ultimate_beneficial_ownership",
					CompanyDocID:  proof.ID,
				},
			}
		}
	}

	// 3. Fetch Stripe Connect Account & Owners from PostgreSQL
	account, dbOwners, err := s.accountRepo.FindAccountWithOwners(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("lookup account %s with owners: %w", accountID, err)
	}

	businessType := account.BusinessType
	if businessType == "" {
		businessType = domain.BusinessTypeIndividual
	}

	// 4. Gather document list from owner files
	documentsPayload := make([]domain.DocumentToUpload, 0)
	if companyInfo != nil && len(companyInfo.Owners) > 0 {
		// Collect all file IDs across owners
		var allFileIDs []string
		for _, owner := range companyInfo.Owners {
			for _, f := range owner.Files {
				if f.FileID != "" {
					allFileIDs = append(allFileIDs, f.FileID)
				}
			}
		}

		globalDocs, err := s.sessionRepo.GetGlobalDocumentsByFileIDs(ctx, allFileIDs)
		if err != nil {
			s.log.Warn("failed to fetch global documents", slog.Any("error", err))
		}

		globalDocMap := make(map[string]domain.GlobalDocument)
		for _, gd := range globalDocs {
			globalDocMap[gd.ID] = gd
		}
		s.log.Info("resolved owner document references",
			slog.String("session_id", sessionID),
			slog.Int("owner_count", len(companyInfo.Owners)),
			slog.Int("referenced_file_count", len(allFileIDs)),
			slog.Int("global_document_count", len(globalDocs)),
		)

		for _, bciOwner := range companyInfo.Owners {
			stripePersonID := s.resolvePersonID(bciOwner, dbOwners, account.StripeConnectPersons)

			for _, f := range bciOwner.Files {
				gd, ok := globalDocMap[f.FileID]
				if !ok {
					s.log.Warn("owner file reference missing from global_documents",
						slog.String("session_id", sessionID),
						slog.String("file_id", f.FileID),
					)
					continue
				}

				docType := domain.ResolveDocType(businessType, gd.Metadata.Step, gd.File.DocumentFace)
				if docType == "" || gd.File.URL == "" {
					s.log.Warn("owner document skipped during gathering",
						slog.String("session_id", sessionID),
						slog.String("file_id", f.FileID),
						slog.String("business_type", string(businessType)),
						slog.String("step", gd.Metadata.Step),
						slog.String("document_face", gd.File.DocumentFace),
						slog.Bool("has_file_url", gd.File.URL != ""),
					)
					continue
				}

				documentsPayload = append(documentsPayload, domain.DocumentToUpload{
					Type:     docType,
					FilePath: gd.File.URL,
					Source: domain.DocumentSource{
						OwnerTempUserID: bciOwner.TempUserIDFlag,
						FileID:          f.FileID,
						OwnerPhone:      bciOwner.PhoneNumber,
						StripePersonID:  stripePersonID,
						OwnerName:       strings.TrimSpace(bciOwner.Fname + " " + bciOwner.Lname),
					},
				})
			}
		}
	}

	if companyDoc != nil {
		documentsPayload = append(documentsPayload, *companyDoc)
	}
	if uboDoc != nil {
		documentsPayload = append(documentsPayload, *uboDoc)
	}

	// 5. Upload each document
	results := make([]domain.UploadTrackerEntry, 0, len(documentsPayload))
	summary := domain.UploadSummary{
		Total:     len(documentsPayload),
		LastRunAt: time.Now(),
		AccountID: accountID,
	}

	for _, doc := range documentsPayload {
		now := time.Now()
		tracker := domain.UploadTrackerEntry{
			DocumentType:              doc.Type,
			FilePath:                  doc.FilePath,
			FileURL:                   doc.FileURL,
			Status:                    "pending",
			AttemptedAt:               now,
			SourceOwnerTempUserID:     doc.Source.OwnerTempUserID,
			SourceOwnerFileID:         doc.Source.FileID,
			SourceOwnerPhone:          doc.Source.OwnerPhone,
			SourceOwnerStripePersonID: doc.Source.StripePersonID,
			SourceCompanyDocKey:       doc.Source.CompanyDocKey,
			SourceCompanyDocID:        doc.Source.CompanyDocID,
		}

		if doc.Type == "" {
			tracker.Status = "skipped"
			tracker.SkippedReason = "Missing document type"
			cTime := time.Now()
			tracker.CompletedAt = &cTime
			results = append(results, tracker)
			summary.Skipped++
			continue
		}

		mappings, ok := domain.DocTypeMappings[businessType]
		if !ok {
			tracker.Status = "skipped"
			tracker.SkippedReason = fmt.Sprintf("Unsupported business type: %s", businessType)
			cTime := time.Now()
			tracker.CompletedAt = &cTime
			results = append(results, tracker)
			summary.Skipped++
			continue
		}

		mapping, ok := mappings[doc.Type]
		if !ok {
			tracker.Status = "skipped"
			tracker.SkippedReason = fmt.Sprintf("No mapping for type %q under business type %q", doc.Type, businessType)
			cTime := time.Now()
			tracker.CompletedAt = &cTime
			results = append(results, tracker)
			summary.Skipped++
			continue
		}

		if mapping.IsPersonDoc && doc.Source.StripePersonID == "" {
			tracker.Status = "skipped"
			tracker.SkippedReason = fmt.Sprintf("Person document requires personId but none resolved for owner %s", doc.Source.OwnerName)
			cTime := time.Now()
			tracker.CompletedAt = &cTime
			results = append(results, tracker)
			summary.Skipped++
			continue
		}

		// Download binary from CDN
		downloadRes, err := s.downloader.Fetch(ctx, doc.FilePath, doc.FileURL)
		if err != nil {
			tracker.Status = "failed"
			tracker.Error = fmt.Sprintf("File download failed: %v", err)
			s.log.Error("document download failed", slog.String("session_id", sessionID), slog.String("document_type", doc.Type), slog.String("file_path", doc.FilePath), slog.String("file_url", doc.FileURL), slog.Any("error", err))
			cTime := time.Now()
			tracker.CompletedAt = &cTime
			results = append(results, tracker)
			summary.Failed++
			continue
		}

		tracker.FileURL = downloadRes.ResolvedURL

		// Upload to Stripe Files API
		fileID, err := s.stripe.UploadFile(ctx, mapping.Purpose, downloadRes.FileName, downloadRes.ContentType, downloadRes.Content)
		if err != nil {
			tracker.Status = "failed"
			tracker.Error = fmt.Sprintf("Stripe file upload failed: %v", err)
			s.log.Error("Stripe file upload failed", slog.String("session_id", sessionID), slog.String("document_type", doc.Type), slog.Any("error", err))
			cTime := time.Now()
			tracker.CompletedAt = &cTime
			results = append(results, tracker)
			summary.Failed++
			continue
		}
		tracker.StripeFileID = fileID

		// Build nested payload to attach file to Account or Person
		flat := make(map[string]any)
		if mapping.IsArray {
			flat[mapping.Field] = []string{fileID}
		} else {
			flat[mapping.Field] = fileID
		}
		if mapping.TypeValue != "" {
			flat[mapping.TypeField] = mapping.TypeValue
		}
		nested := domain.FlatToNested(flat)

		if businessType == domain.BusinessTypeIndividual || !strings.HasPrefix(mapping.Field, "person.") {
			err = s.stripe.UpdateAccount(ctx, accountID, s.apiVersion, nested)
		} else if businessType == domain.BusinessTypeCompany && strings.HasPrefix(mapping.Field, "person.") {
			personPayload, _ := nested["person"].(map[string]any)
			err = s.stripe.UpdatePerson(ctx, accountID, doc.Source.StripePersonID, s.apiVersion, personPayload)
		}

		if err != nil {
			tracker.Status = "failed"
			tracker.Error = fmt.Sprintf("Stripe account update failed: %v", err)
			s.log.Error("Stripe document attach failed", slog.String("session_id", sessionID), slog.String("document_type", doc.Type), slog.String("stripe_file_id", fileID), slog.Any("error", err))
			cTime := time.Now()
			tracker.CompletedAt = &cTime
			results = append(results, tracker)
			summary.Failed++
			continue
		}

		tracker.Status = "uploaded"
		s.log.Info("document uploaded and attached", slog.String("session_id", sessionID), slog.String("document_type", doc.Type), slog.String("stripe_file_id", fileID))
		cTime := time.Now()
		tracker.CompletedAt = &cTime
		results = append(results, tracker)
		summary.Uploaded++
	}

	// 6. Node equivalent: IdentityVerificationSessionDbServices._updateSessionUploadTracker
	if updateErr := s.sessionRepo.UpdateSessionUploadTracker(ctx, sessionID, results, summary); updateErr != nil {
		s.log.Error("failed to update session upload tracker in mongo", slog.Any("error", updateErr))
	}
	s.log.Info("document upload run summary", slog.String("session_id", sessionID), slog.String("account_id", accountID), slog.Int("total", summary.Total), slog.Int("uploaded", summary.Uploaded), slog.Int("failed", summary.Failed), slog.Int("skipped", summary.Skipped))

	// 7. Node equivalent: IdentityVerificationSessionDbServices.insertActivityLog
	logAction := "Uploaded documents. The verification process is now in progress with our banking partner."
	logStatus := "completed"
	if summary.Failed > 0 {
		logAction = fmt.Sprintf("Uploaded documents with %d failure(s). %d/%d succeeded.", summary.Failed, summary.Uploaded, summary.Total)
		logStatus = "partial"
	}

	logData, _ := json.Marshal(map[string]any{
		"summary":   summary,
		"accountId": accountID,
		"documents": results,
	})

	_ = s.sessionRepo.InsertActivityLog(ctx, sessionID, domain.SessionActivityLog{
		Action:      logAction,
		Description: "Documents uploaded to Stripe account",
		Status:      logStatus,
		UserID:      "system",
		UserName:    "System",
		When:        time.Now().Format("2006-01-02 15:04:05"),
		Source:      "uploadConnectAccountDocumentsFromIdentitySession_v2",
		Data:        string(logData),
	})

	return &summary, nil
}

// resolvePersonID matches a business company owner against DB owners to extract their Stripe person ID. Node equivalent: StripeAccountServices.getDocumentsForConnectAccount_v2.resolvePersonId.
func (s *DocumentService) resolvePersonID(bciOwner domain.BusinessCompanyOwner, dbOwners []domain.Owner, connectPersons []domain.StripeConnectPerson) string {
	for _, o := range dbOwners {
		if o.SourceTempUserIDFlag != "" && o.SourceTempUserIDFlag == bciOwner.TempUserIDFlag {
			if o.StripePersonID != "" {
				return o.StripePersonID
			}
		}
	}

	for _, person := range connectPersons {
		if person.Phone == bciOwner.PhoneNumber &&
			person.GivenName == bciOwner.Fname &&
			person.Surname == bciOwner.Lname {
			return person.ID
		}
	}

	for _, o := range dbOwners {
		if o.Phone == bciOwner.PhoneNumber && o.Dob != "" {
			decryptedDOB := s.crypto.DecryptIfCiphertext(o.Dob)
			if decryptedDOB == bciOwner.DOB {
				if o.StripePersonID != "" {
					return o.StripePersonID
				}
			}
		}
	}

	return ""
}
