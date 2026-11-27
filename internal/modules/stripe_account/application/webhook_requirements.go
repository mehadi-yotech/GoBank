package application

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"GoBank/internal/modules/stripe_account/domain"
)

var stripeRequirementDocuments = map[string]struct {
	typeName string
	docs     []string
}{
	"identity.business_details.documents.primary_verification":              {"company", []string{"company_document_front", "company_document_back"}},
	"identity.business_details.documents.company_registration_verification": {"company", []string{"company_registration_document"}},
	"identity.individual.documents.primary_verification":                    {"owner", []string{"identity_document_front", "identity_document_back"}},
	"identity.individual.documents.secondary_verification":                  {"owner", []string{"address_document_front", "address_document_back"}},
	"person.documents.primary_verification":                                 {"owner", []string{"person_identity_document_front", "person_identity_document_back"}},
	"person.documents.secondary_verification":                               {"owner", []string{"person_address_document_front", "person_address_document_back"}},
}

func (s *WebhookService) reportRequirementErrors(ctx context.Context, accountID string, account map[string]any) {
	if s.requirements == nil {
		return
	}
	sessionID, err := s.requirements.FindIdentitySessionIDByAccountID(ctx, accountID)
	if err != nil || sessionID == "" {
		if err != nil && err != domain.ErrNotFound {
			s.log.Error("could not find identity session for Stripe requirements", "account_id", accountID, "error", err)
		}
		return
	}
	requirements, _ := nestedValue(account, "requirements", "entries").([]any)
	var reported []domain.ReportedRequirementError
	for _, raw := range requirements {
		entry, _ := raw.(map[string]any)
		if entry == nil || entry["awaiting_action_from"] != "user" {
			continue
		}
		mapping, ok := stripeRequirementDocuments[stringValue(entry["description"])]
		if !ok {
			continue
		}
		errors := dedupeRequirementErrors(entry["errors"])
		if len(errors) == 0 {
			continue
		}
		codes := make([]string, 0, len(errors))
		for _, item := range errors {
			codes = append(codes, firstString(item["code"], item["error_code"]))
		}
		sort.Strings(codes)
		reference, _ := entry["reference"].(map[string]any)
		update := domain.StripeRequirementError{
			SessionID: sessionID, ReportType: mapping.typeName, DocumentTypes: mapping.docs,
			PersonID: stringValue(reference["resource"]), ErrorHash: strings.Join(codes, "|"), Errors: errors,
		}
		if reference["type"] == "person" {
			update.PersonID = stringValue(reference["resource"])
		}
		changes, err := s.requirements.ReportStripeRequirementError(ctx, update)
		if err != nil {
			s.log.Error("failed to report Stripe verification errors", "session_id", sessionID, "requirement", entry["description"], "error", err)
			continue
		}
		reported = append(reported, changes...)
	}
	if len(reported) == 0 {
		return
	}
	if err := s.requirements.MarkRequirementErrorsReported(ctx, sessionID, reported); err != nil {
		s.log.Error("failed to mark Stripe requirement errors reported", "session_id", sessionID, "error", err)
		return
	}
	if err := s.requirements.RejectIdentitySession(ctx, sessionID); err != nil {
		s.log.Error("failed to reject identity session after Stripe requirements", "session_id", sessionID, "error", err)
	}
	logData := map[string]any{"reported_count": len(reported), "entries": reported}
	logDataJSON, _ := json.Marshal(logData)
	if err := s.requirements.AppendRequirementErrorActivity(ctx, sessionID, domain.SessionActivityLog{
		Action:      fmt.Sprintf("Reported %d verification error(s) to business documents.", len(reported)),
		Description: "Stripe requirements errors backtracked to business_company_info", Status: "info",
		UserID: "system", UserName: "System", Source: "handleVerificationErrorReporting",
		When: time.Now().Format("2006-01-02 15:04:05"), Data: string(logDataJSON),
	}); err != nil {
		s.log.Error("failed to append Stripe requirement activity", "session_id", sessionID, "error", err)
	}
}

func dedupeRequirementErrors(raw any) []map[string]any {
	items, _ := raw.([]any)
	seen := make(map[string]bool)
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		value, _ := item.(map[string]any)
		if value == nil {
			continue
		}
		key := stringValue(value["code"]) + "::" + stringValue(value["description"])
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, map[string]any{"error_code": value["code"], "description": value["description"]})
	}
	return result
}
