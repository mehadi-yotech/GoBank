package mongo

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	mongodriver "go.mongodb.org/mongo-driver/v2/mongo"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/shared/mongo"
)

const (
	collIdentitySession     = "identity_verification_session"
	collBusinessCompanyInfo = "business_company_info"
	collGlobalDocuments     = "global_documents"
)

// IdentityVerificationSessionRepository implements domain.IdentityVerificationSessionRepository using the shared MongoDB client.
type IdentityVerificationSessionRepository struct {
	client *mongo.Client
}

var _ domain.IdentityVerificationSessionRepository = (*IdentityVerificationSessionRepository)(nil)

// NewIdentityVerificationSessionRepository builds a new MongoDB session repository.
func NewIdentityVerificationSessionRepository(client *mongo.Client) *IdentityVerificationSessionRepository {
	return &IdentityVerificationSessionRepository{client: client}
}

// GetSingleIdentitySessionByID retrieves an identity verification session by session_id.
func (r *IdentityVerificationSessionRepository) GetSingleIdentitySessionByID(ctx context.Context, sessionID string) (*domain.IdentitySession, error) {
	coll := r.client.Collection(collIdentitySession)

	filter := bson.M{"session_id": sessionID}
	var session domain.IdentitySession

	err := coll.FindOne(ctx, filter).Decode(&session)
	if err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("mongo: find session: %w", err)
	}

	return &session, nil
}

// GetSingleBusinessCompanyInfo retrieves business company info matching bid and session_id.
func (r *IdentityVerificationSessionRepository) GetSingleBusinessCompanyInfo(ctx context.Context, bid, sessionID string) (*domain.BusinessCompanyInfo, error) {
	coll := r.client.Collection(collBusinessCompanyInfo)

	filter := bson.M{"bid": bid, "session_id": sessionID}
	var info domain.BusinessCompanyInfo

	err := coll.FindOne(ctx, filter).Decode(&info)
	if err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("mongo: find business_company_info: %w", err)
	}

	return &info, nil
}

// GetGlobalDocumentsByFileIDs finds all documents matching the provided file ID hex strings or strings.
func (r *IdentityVerificationSessionRepository) GetGlobalDocumentsByFileIDs(ctx context.Context, fileIDs []string) ([]domain.GlobalDocument, error) {
	if len(fileIDs) == 0 {
		return nil, nil
	}

	coll := r.client.Collection(collGlobalDocuments)

	var inClause []any
	for _, idStr := range fileIDs {
		if idStr == "" {
			continue
		}
		if oid, err := bson.ObjectIDFromHex(idStr); err == nil {
			inClause = append(inClause, oid)
		}
		inClause = append(inClause, idStr)
	}

	filter := bson.M{"_id": bson.M{"$in": inClause}}
	cursor, err := coll.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("mongo: find global_documents: %w", err)
	}
	defer cursor.Close(ctx)

	var docs []domain.GlobalDocument
	for cursor.Next(ctx) {
		var doc domain.GlobalDocument
		if err := cursor.Decode(&doc); err != nil {
			return nil, fmt.Errorf("mongo: decode global document: %w", err)
		}
		// global_documents uses Mongo ObjectIDs for _id while the owner
		// references them as hex strings. Normalize the decoded value so it
		// matches the file_id keys used by the document gatherer.
		if oid, err := bson.ObjectIDFromHex(doc.ID); err == nil {
			doc.ID = oid.Hex()
		}
		docs = append(docs, doc)
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("mongo: iterate global documents: %w", err)
	}

	return docs, nil
}

// UpdateSessionUploadTracker merges new upload results with existing tracker entries and sets summary.
func (r *IdentityVerificationSessionRepository) UpdateSessionUploadTracker(ctx context.Context, sessionID string, newResults []domain.UploadTrackerEntry, summary domain.UploadSummary) error {
	coll := r.client.Collection(collIdentitySession)

	// 1. Fetch current tracker
	var current struct {
		DocumentUploadTracker []domain.UploadTrackerEntry `bson:"document_upload_tracker"`
	}
	if err := coll.FindOne(ctx, bson.M{"session_id": sessionID}).Decode(&current); err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("mongo: read current session tracker: %w", err)
	}

	existingMap := make(map[string]domain.UploadTrackerEntry)
	var orderedKeys []string

	for _, entry := range current.DocumentUploadTracker {
		key := domain.BuildTrackerKey(entry)
		existingMap[key] = entry
		orderedKeys = append(orderedKeys, key)
	}

	for _, newEntry := range newResults {
		key := domain.BuildTrackerKey(newEntry)
		if existing, exists := existingMap[key]; exists {
			if existing.LastReportedErrorHash != "" && newEntry.LastReportedErrorHash == "" {
				newEntry.LastReportedErrorHash = ""
			}
		} else {
			orderedKeys = append(orderedKeys, key)
		}
		existingMap[key] = newEntry
	}

	mergedTracker := make([]domain.UploadTrackerEntry, 0, len(existingMap))
	seen := make(map[string]bool)
	for _, key := range orderedKeys {
		if !seen[key] {
			seen[key] = true
			mergedTracker = append(mergedTracker, existingMap[key])
		}
	}

	// 2. Persist update
	update := bson.M{
		"$set": bson.M{
			"document_upload_tracker": mergedTracker,
			"document_upload_summary": summary,
		},
	}

	res, err := coll.UpdateOne(ctx, bson.M{"session_id": sessionID}, update)
	if err != nil {
		return fmt.Errorf("mongo: update session tracker: %w", err)
	}
	if res.MatchedCount == 0 {
		return domain.ErrNotFound
	}

	return nil
}

// InsertActivityLog pushes an activity log entry into the session's activity_log array.
func (r *IdentityVerificationSessionRepository) InsertActivityLog(ctx context.Context, sessionID string, entry domain.SessionActivityLog) error {
	coll := r.client.Collection(collIdentitySession)

	update := bson.M{
		"$push": bson.M{
			"activity_log": entry,
		},
	}

	_, err := coll.UpdateOne(ctx, bson.M{"session_id": sessionID}, update)
	if err != nil {
		return fmt.Errorf("mongo: insert activity log: %w", err)
	}

	return nil
}
