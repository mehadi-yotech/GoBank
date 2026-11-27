package application

import (
	"context"
	"errors"
	"testing"

	"GoBank/internal/modules/stripe_account/domain"
)

type webhookRepoFake struct {
	processed map[string]bool
	events    []map[string]any
	banks     map[string]map[string]any
	deleted   []string
	accounts  []map[string]any
	persons   []map[string]any
	closed    []string
}

func (r *webhookRepoFake) IsWebhookEventProcessed(_ context.Context, _, eventID string) (bool, error) {
	return r.processed[eventID], nil
}
func (r *webhookRepoFake) RecordWebhookEventIfNew(_ context.Context, _ string, event map[string]any) (bool, error) {
	id, _ := event["id"].(string)
	if r.processed[id] {
		return false, nil
	}
	r.processed[id] = true
	r.events = append(r.events, event)
	return true, nil
}
func (r *webhookRepoFake) SyncStripeAccountData(_ context.Context, _ string, account map[string]any) error {
	r.accounts = append(r.accounts, account)
	return nil
}
func (r *webhookRepoFake) CloseStripeAccount(_ context.Context, accountID string) error {
	r.closed = append(r.closed, accountID)
	return nil
}
func (r *webhookRepoFake) UpsertStripePerson(_ context.Context, _, _ string, person map[string]any) error {
	r.persons = append(r.persons, person)
	return nil
}
func (r *webhookRepoFake) ReconcileStripePersons(context.Context, string, []map[string]any) error {
	return nil
}
func (r *webhookRepoFake) UpsertExternalBankAccount(_ context.Context, accountID string, bank map[string]any) error {
	if r.banks == nil {
		r.banks = make(map[string]map[string]any)
	}
	r.banks[accountID] = bank
	return nil
}
func (r *webhookRepoFake) DeleteExternalBankAccount(_ context.Context, _, bankID string) error {
	r.deleted = append(r.deleted, bankID)
	return nil
}

type webhookStripeFake struct {
	related map[string]any
	account map[string]any
	err     error
}

type requirementsRepoFake struct {
	updates    []domain.StripeRequirementError
	marked     []domain.ReportedRequirementError
	rejected   bool
	activities []domain.SessionActivityLog
}

func (r *requirementsRepoFake) FindIdentitySessionIDByAccountID(context.Context, string) (string, error) {
	return "session_1", nil
}
func (r *requirementsRepoFake) ReportStripeRequirementError(_ context.Context, update domain.StripeRequirementError) ([]domain.ReportedRequirementError, error) {
	r.updates = append(r.updates, update)
	return []domain.ReportedRequirementError{{DocumentType: "person_identity_document_front", OwnerFileID: "file_1", ErrorHash: update.ErrorHash}}, nil
}
func (r *requirementsRepoFake) MarkRequirementErrorsReported(_ context.Context, _ string, updates []domain.ReportedRequirementError) error {
	r.marked = append(r.marked, updates...)
	return nil
}
func (r *requirementsRepoFake) RejectIdentitySession(context.Context, string) error {
	r.rejected = true
	return nil
}
func (r *requirementsRepoFake) AppendRequirementErrorActivity(_ context.Context, _ string, entry domain.SessionActivityLog) error {
	r.activities = append(r.activities, entry)
	return nil
}

func (s *webhookStripeFake) RetrieveRelatedObject(context.Context, string) (map[string]any, error) {
	return s.related, s.err
}
func (s *webhookStripeFake) RetrieveConnectAccount(context.Context, string) (map[string]any, error) {
	return s.account, s.err
}
func (s *webhookStripeFake) RetrieveAllConnectPersons(context.Context, string) ([]map[string]any, error) {
	return nil, s.err
}
func (s *webhookStripeFake) CreateTreasuryFinancialAccount(context.Context, string, string, map[string]any) (map[string]any, error) {
	return map[string]any{"id": "fa_test", "status": "open", "type": "storage"}, s.err
}
func (s *webhookStripeFake) RetrieveTreasuryFinancialAccount(context.Context, string, string) (map[string]any, error) {
	return map[string]any{"id": "fa_test", "status": "open", "type": "storage"}, s.err
}
func (s *webhookStripeFake) CreateTreasuryFinancialAddress(context.Context, string, map[string]any) (map[string]any, error) {
	return map[string]any{"id": "faaddr_test", "status": "pending"}, s.err
}

func newTestWebhookService(repo *webhookRepoFake, stripe *webhookStripeFake) *WebhookService {
	if repo.processed == nil {
		repo.processed = make(map[string]bool)
	}
	return NewWebhookService(repo, stripe, nil, nil)
}

func TestProcessExternalAccountCreatedMapsBankAndRecordsEvent(t *testing.T) {
	repo := &webhookRepoFake{}
	service := newTestWebhookService(repo, &webhookStripeFake{})
	event := map[string]any{
		"id": "evt_created", "type": "account.external_account.created", "account": "acct_123",
		"data": map[string]any{"object": map[string]any{
			"id": "ba_123", "routing_number": "12-34-56", "account_number": "12345678",
			"account_holder_name": "Example Ltd", "country": "GB", "currency": "gbp",
			"status": "new", "default_for_currency": false,
			"available_payout_methods": []any{"standard"}, "bank_name": "Example Bank",
		}},
	}

	if err := service.ProcessExternalAccountEvent(context.Background(), event); err != nil {
		t.Fatalf("ProcessExternalAccountEvent returned error: %v", err)
	}
	bank := repo.banks["acct_123"]
	if bank["stripe_bank_account_id"] != "ba_123" || bank["bankSortCode"] != "1234-56" {
		t.Fatalf("bank mapping incorrect: %#v", bank)
	}
	if value, ok := bank["is_default"].(bool); !ok || value {
		t.Fatalf("false default flag must be preserved, got %#v", bank["is_default"])
	}
	if !repo.processed["evt_created"] || len(repo.events) != 1 {
		t.Fatalf("event was not recorded: processed=%v events=%d", repo.processed, len(repo.events))
	}
	if got := repo.events[0]["accountId"]; got != "acct_123" {
		t.Fatalf("logged account id = %#v", got)
	}
}

func TestProcessExternalAccountDeleteRemovesBankAndDeduplicates(t *testing.T) {
	repo := &webhookRepoFake{}
	service := newTestWebhookService(repo, &webhookStripeFake{})
	event := map[string]any{
		"id": "evt_deleted", "type": "account.external_account.deleted", "account": "acct_123",
		"data": map[string]any{"object": map[string]any{"id": "ba_123", "account": "acct_123"}},
	}
	if err := service.ProcessExternalAccountEvent(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(repo.deleted) != 1 || repo.deleted[0] != "ba_123" {
		t.Fatalf("deleted bank ids = %#v", repo.deleted)
	}
	if err := service.ProcessExternalAccountEvent(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(repo.deleted) != 1 || len(repo.events) != 1 {
		t.Fatalf("duplicate event caused side effects: deleted=%d logs=%d", len(repo.deleted), len(repo.events))
	}
}

func TestProcessAccountUpdateFetchesLatestSnapshotAndDeduplicates(t *testing.T) {
	repo := &webhookRepoFake{}
	stripe := &webhookStripeFake{
		related: map[string]any{"id": "acct_123"},
		account: map[string]any{"id": "acct_123", "business_profile": map[string]any{"name": "Example"}},
	}
	service := newTestWebhookService(repo, stripe)
	event := map[string]any{
		"id": "evt_account", "type": "v2.core.account.updated",
		"related_object": map[string]any{"url": "/v2/core/accounts/acct_123"},
	}
	if err := service.ProcessAccountEvent(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(repo.accounts) != 1 || repo.accounts[0]["id"] != "acct_123" {
		t.Fatalf("expected latest account snapshot to sync; got %#v", repo.accounts)
	}
	if len(repo.events) != 1 {
		t.Fatalf("expected one event log, got %d", len(repo.events))
	}
}

func TestProcessAccountEventReturnsStripeFetchFailureWithoutLogging(t *testing.T) {
	repo := &webhookRepoFake{}
	service := newTestWebhookService(repo, &webhookStripeFake{related: map[string]any{"id": "acct_123"}, err: errors.New("offline")})
	event := map[string]any{
		"id": "evt_failed", "type": "v2.core.account.updated",
		"related_object": map[string]any{"url": "/v2/core/accounts/acct_123"},
	}
	if err := service.ProcessAccountEvent(context.Background(), event); err == nil {
		t.Fatal("expected Stripe fetch error")
	}
	if len(repo.events) != 0 {
		t.Fatalf("failed event should not be marked processed, got %d logs", len(repo.events))
	}
}

func TestRequirementsUpdateReportsAndMarksDocumentErrors(t *testing.T) {
	repo := &webhookRepoFake{processed: make(map[string]bool)}
	requirements := &requirementsRepoFake{}
	stripe := &webhookStripeFake{
		related: map[string]any{"id": "acct_123"},
		account: map[string]any{"id": "acct_123", "requirements": map[string]any{"entries": []any{
			map[string]any{
				"awaiting_action_from": "user", "description": "person.documents.primary_verification",
				"reference": map[string]any{"type": "person", "resource": "person_123"},
				"errors": []any{
					map[string]any{"code": "document_invalid", "description": "Document is invalid"},
					map[string]any{"code": "document_invalid", "description": "Document is invalid"},
				},
			},
		}}},
	}
	service := NewWebhookService(repo, stripe, nil, nil, requirements)
	event := map[string]any{
		"id": "evt_requirements", "type": "v2.core.account[requirements].updated",
		"related_object": map[string]any{"url": "/v2/core/accounts/acct_123"},
	}
	if err := service.ProcessAccountEvent(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(requirements.updates) != 1 || requirements.updates[0].ErrorHash != "document_invalid" {
		t.Fatalf("requirement errors were not deduplicated/reported: %#v", requirements.updates)
	}
	if len(requirements.marked) != 1 || !requirements.rejected || len(requirements.activities) != 1 {
		t.Fatalf("report side effects incomplete: marked=%d rejected=%v activities=%d", len(requirements.marked), requirements.rejected, len(requirements.activities))
	}
}

var _ domain.WebhookRepository = (*webhookRepoFake)(nil)
var _ domain.StripeWebhookGateway = (*webhookStripeFake)(nil)
