package domain

import (
	"fmt"
	"strings"
	"time"
)

// IdentitySession represents an identity verification session in MongoDB.
type IdentitySession struct {
	ID                     string               `json:"id" bson:"_id,omitempty"`
	SessionID              string               `json:"session_id" bson:"session_id"`
	Bid                    string               `json:"bid" bson:"bid"`
	StripeConnectAccountID string               `json:"stripe_connect_account_id" bson:"stripe_connect_account_id"`
	DocumentUploadTracker  []UploadTrackerEntry `json:"document_upload_tracker" bson:"document_upload_tracker"`
	DocumentUploadSummary  UploadSummary        `json:"document_upload_summary" bson:"document_upload_summary"`
	ActivityLog            []SessionActivityLog `json:"activity_log" bson:"activity_log"`
}

// UploadTrackerEntry tracks upload status for a single document.
type UploadTrackerEntry struct {
	DocumentType              string     `json:"document_type" bson:"document_type"`
	FilePath                  string     `json:"file_path" bson:"file_path"`
	FileURL                   string     `json:"file_url" bson:"file_url"`
	StripeFileID              string     `json:"stripe_file_id" bson:"stripe_file_id"`
	Status                    string     `json:"status" bson:"status"` // "pending", "uploaded", "failed", "skipped"
	Error                     string     `json:"error" bson:"error"`
	SkippedReason             string     `json:"skipped_reason" bson:"skipped_reason"`
	AttemptedAt               time.Time  `json:"attempted_at" bson:"attempted_at"`
	CompletedAt               *time.Time `json:"completed_at" bson:"completed_at"`
	SourceOwnerTempUserID     string     `json:"source_owner_temp_user_id" bson:"source_owner_temp_user_id"`
	SourceOwnerFileID         string     `json:"source_owner_file_id" bson:"source_owner_file_id"`
	SourceOwnerPhone          string     `json:"source_owner_phone" bson:"source_owner_phone"`
	SourceOwnerStripePersonID string     `json:"source_owner_stripe_person_id" bson:"source_owner_stripe_person_id"`
	SourceCompanyDocKey       string     `json:"source_company_doc_key" bson:"source_company_doc_key"`
	SourceCompanyDocID        string     `json:"source_company_doc_id" bson:"source_company_doc_id"`
	LastReportedErrorHash     string     `json:"last_reported_error_hash,omitempty" bson:"last_reported_error_hash,omitempty"`
}

// BuildTrackerKey generates a composite key for deduplicating / merging upload tracker entries.
func BuildTrackerKey(entry UploadTrackerEntry) string {
	if entry.SourceOwnerStripePersonID != "" {
		return fmt.Sprintf("%s::owner::%s", entry.DocumentType, entry.SourceOwnerStripePersonID)
	}
	if entry.SourceOwnerTempUserID != "" {
		return fmt.Sprintf("%s::owner::temp::%s", entry.DocumentType, entry.SourceOwnerTempUserID)
	}
	if entry.SourceCompanyDocKey != "" {
		return fmt.Sprintf("%s::company", entry.DocumentType)
	}
	if entry.FilePath != "" {
		return fmt.Sprintf("%s::%s", entry.DocumentType, entry.FilePath)
	}
	return fmt.Sprintf("%s::%s", entry.DocumentType, entry.FileURL)
}

// UploadSummary provides aggregate stats for document uploads for a session.
type UploadSummary struct {
	Total     int       `json:"total" bson:"total"`
	Uploaded  int       `json:"uploaded" bson:"uploaded"`
	Failed    int       `json:"failed" bson:"failed"`
	Skipped   int       `json:"skipped" bson:"skipped"`
	LastRunAt time.Time `json:"last_run_at" bson:"last_run_at"`
	AccountID string    `json:"account_id,omitempty" bson:"account_id,omitempty"`
}

// SessionActivityLog represents an event logged against the identity session.
type SessionActivityLog struct {
	Action      string `json:"action" bson:"action"`
	Description string `json:"description" bson:"description"`
	Status      string `json:"status" bson:"status"`
	UserID      string `json:"userID" bson:"userID"`
	UserName    string `json:"userName" bson:"userName"`
	When        string `json:"when" bson:"when"`
	Source      string `json:"source" bson:"source"`
	Data        string `json:"data" bson:"data"`
}

// BusinessCompanyInfo holds business registration and ownership document proof.
type BusinessCompanyInfo struct {
	ID          string                 `json:"id" bson:"_id,omitempty"`
	Bid         string                 `json:"bid" bson:"bid"`
	SessionID   string                 `json:"session_id" bson:"session_id"`
	CompanyInfo *CompanyInfoProof      `json:"companyInfo" bson:"companyInfo"`
	Owners      []BusinessCompanyOwner `json:"owners" bson:"owners"`
}

type CompanyInfoProof struct {
	DocumentsOfProof map[string]ProofDoc `json:"documents_of_proof" bson:"documents_of_proof"`
}

type ProofDoc struct {
	Document string `json:"document" bson:"document"`
	ID       string `json:"id" bson:"id"`
}

type BusinessCompanyOwner struct {
	TempUserIDFlag string      `json:"temp_user_id_flag" bson:"temp_user_id_flag"`
	Fname          string      `json:"fname" bson:"fname"`
	Lname          string      `json:"lname" bson:"lname"`
	PhoneNumber    string      `json:"phone_number" bson:"phone_number"`
	DOB            string      `json:"DOB" bson:"DOB"`
	MainOwner      string      `json:"main_owner" bson:"main_owner"`
	Files          []OwnerFile `json:"files" bson:"files"`
}

type OwnerFile struct {
	FileID    string          `json:"file_id" bson:"file_id"`
	GlobalDoc *GlobalDocument `json:"global_doc,omitempty" bson:"-"`
}

type GlobalDocument struct {
	ID       string                 `json:"id" bson:"_id,omitempty"`
	Metadata GlobalDocumentMetadata `json:"metadata" bson:"metadata"`
	File     GlobalDocumentFile     `json:"file" bson:"file"`
}

type GlobalDocumentMetadata struct {
	Step string `json:"step" bson:"step"`
}

type GlobalDocumentFile struct {
	URL          string `json:"url" bson:"url"`
	DocumentFace string `json:"document_face" bson:"document_face"`
}

// DocumentToUpload is an internal structure passed to the upload worker.
type DocumentToUpload struct {
	Type     string
	FilePath string
	FileURL  string
	Source   DocumentSource
}

type DocumentSource struct {
	OwnerTempUserID string
	FileID          string
	OwnerPhone      string
	StripePersonID  string
	OwnerName       string
	CompanyDocKey   string
	CompanyDocID    string
}

// DocMapping defines the Stripe API field mapping and purpose for a given doc type.
type DocMapping struct {
	Field       string
	Purpose     string
	IsArray     bool
	IsPersonDoc bool
	TypeField   string
	TypeValue   string
}

// DocTypeMappings matches legacy Node.js docTypeMappings.
var DocTypeMappings = map[BusinessType]map[string]DocMapping{
	BusinessTypeIndividual: {
		"identity_document_front": {
			Field:     "identity.individual.documents.primary_verification.front_back.front",
			Purpose:   "identity_document",
			TypeField: "identity.individual.documents.primary_verification.type",
			TypeValue: "front_back",
		},
		"identity_document_back": {
			Field:     "identity.individual.documents.primary_verification.front_back.back",
			Purpose:   "identity_document",
			TypeField: "identity.individual.documents.primary_verification.type",
			TypeValue: "front_back",
		},
		"address_document_front": {
			Field:     "identity.individual.documents.secondary_verification.front_back.front",
			Purpose:   "identity_document",
			TypeField: "identity.individual.documents.secondary_verification.type",
			TypeValue: "front_back",
		},
		"address_document_back": {
			Field:     "identity.individual.documents.secondary_verification.front_back.back",
			Purpose:   "identity_document",
			TypeField: "identity.individual.documents.secondary_verification.type",
			TypeValue: "front_back",
		},
	},
	BusinessTypeCompany: {
		"company_document_front": {
			Field:     "identity.business_details.documents.primary_verification.front_back.front",
			Purpose:   "identity_document",
			TypeField: "identity.business_details.documents.primary_verification.type",
			TypeValue: "front_back",
		},
		"company_document_back": {
			Field:     "identity.business_details.documents.primary_verification.front_back.back",
			Purpose:   "identity_document",
			TypeField: "identity.business_details.documents.primary_verification.type",
			TypeValue: "front_back",
		},
		"company_registration_document": {
			Field:     "identity.business_details.documents.company_registration_verification.files",
			IsArray:   true,
			Purpose:   "account_requirement",
			TypeField: "identity.business_details.documents.company_registration_verification.type",
			TypeValue: "files",
		},
		"person_identity_document_front": {
			Field:       "person.documents.primary_verification.front_back.front",
			Purpose:     "identity_document",
			IsPersonDoc: true,
			TypeField:   "person.documents.primary_verification.type",
			TypeValue:   "front_back",
		},
		"person_identity_document_back": {
			Field:       "person.documents.primary_verification.front_back.back",
			Purpose:     "identity_document",
			IsPersonDoc: true,
			TypeField:   "person.documents.primary_verification.type",
			TypeValue:   "front_back",
		},
		"person_address_document_front": {
			Field:       "person.documents.secondary_verification.front_back.front",
			Purpose:     "identity_document",
			IsPersonDoc: true,
			TypeField:   "person.documents.secondary_verification.type",
			TypeValue:   "front_back",
		},
		"person_address_document_back": {
			Field:       "person.documents.secondary_verification.front_back.back",
			Purpose:     "identity_document",
			IsPersonDoc: true,
			TypeField:   "person.documents.secondary_verification.type",
			TypeValue:   "front_back",
		},
	},
}

// StepToTypeMappings converts (step_name, document_face) into the canonical document type.
func ResolveDocType(businessType BusinessType, step, face string) string {
	if face == "" {
		face = "default"
	}
	face = strings.ToLower(face)

	switch businessType {
	case BusinessTypeIndividual:
		switch step {
		case "Photo Id":
			if face == "back" {
				return "identity_document_back"
			}
			return "identity_document_front"
		case "Proof of address":
			if face == "back" {
				return "address_document_back"
			}
			return "address_document_front"
		}
	case BusinessTypeCompany:
		switch step {
		case "Photo Id":
			if face == "back" {
				return "person_identity_document_back"
			}
			return "person_identity_document_front"
		case "Proof of address":
			if face == "back" {
				return "person_address_document_back"
			}
			return "person_address_document_front"
		case "business_document":
			if face == "back" {
				return "company_document_back"
			}
			return "company_document_front"
		case "proof_of_registration":
			return "company_document_front"
		}
	}
	return ""
}

// FlatToNested converts a flat map with dot-delimited keys to a deeply nested map[string]any.
func FlatToNested(flat map[string]any) map[string]any {
	root := make(map[string]any)

	for key, value := range flat {
		parts := strings.Split(key, ".")
		curr := root

		for i := 0; i < len(parts)-1; i++ {
			part := parts[i]
			if existing, ok := curr[part]; ok {
				if nextMap, ok := existing.(map[string]any); ok {
					curr = nextMap
				} else {
					// Overwrite conflict
					newMap := make(map[string]any)
					curr[part] = newMap
					curr = newMap
				}
			} else {
				newMap := make(map[string]any)
				curr[part] = newMap
				curr = newMap
			}
		}

		lastPart := parts[len(parts)-1]
		curr[lastPart] = value
	}

	return root
}
