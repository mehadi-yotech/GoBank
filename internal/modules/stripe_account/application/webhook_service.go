package application

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/platform/workers"
)

// WebhookService implements the Connect account and external-account webhook
// workflows and schedules processing so Stripe receives a fast acknowledgement.
type WebhookService struct {
	repo              domain.WebhookRepository
	stripe            domain.StripeWebhookGateway
	requirements      domain.WebhookRequirementsRepository
	activation        domain.WebhookActivationRepository
	backfill          domain.WebhookBackfillRepository
	backfillMu        sync.Mutex
	backfillSweepOnce sync.Once
	backfillTimers    map[string]*time.Timer
	log               Logger
	queue             *workers.DocumentQueue
}

func NewWebhookService(repo domain.WebhookRepository, stripe domain.StripeWebhookGateway, queue *workers.DocumentQueue, log Logger, dependencies ...any) *WebhookService {
	if log == nil {
		log = discardLogger{}
	}
	service := &WebhookService{repo: repo, stripe: stripe, queue: queue, log: log, backfillTimers: make(map[string]*time.Timer)}
	for _, dependency := range dependencies {
		switch value := dependency.(type) {
		case domain.WebhookRequirementsRepository:
			service.requirements = value
		case domain.WebhookActivationRepository:
			service.activation = value
		case domain.WebhookBackfillRepository:
			service.backfill = value
		}
	}
	return service
}

var accountIDPattern = regexp.MustCompile(`acct_[A-Za-z0-9]+`)

// ScheduleAccountEvent acknowledges the Stripe delivery after placing event
// processing on the background queue, matching the Node route's fast response.
func (s *WebhookService) ScheduleAccountEvent(event map[string]any) error {
	return s.schedule(event, false)
}

func (s *WebhookService) ScheduleExternalAccountEvent(event map[string]any) error {
	return s.schedule(event, true)
}

func (s *WebhookService) schedule(event map[string]any, external bool) error {
	if s.queue == nil {
		return fmt.Errorf("webhook worker queue is not configured")
	}
	accountID := resolveWebhookAccountID(event, nil)
	eventID := stringValue(event["id"])
	if accountID != "" && eventID != "" {
		if processed, err := s.repo.IsWebhookEventProcessed(context.Background(), accountID, eventID); err == nil && processed {
			return nil
		}
	}
	accepted := s.queue.Enqueue(func(ctx context.Context) error {
		var err error
		if external {
			err = s.ProcessExternalAccountEvent(ctx, event)
		} else {
			err = s.ProcessAccountEvent(ctx, event)
		}
		if err != nil {
			s.log.Error("Stripe webhook processing failed", "event_id", eventID, "error", err)
		}
		return err
	})
	if !accepted {
		return fmt.Errorf("webhook worker queue is shutting down")
	}
	return nil
}

func (s *WebhookService) ProcessAccountEvent(ctx context.Context, event map[string]any) error {
	eventID, eventType := stringValue(event["id"]), stringValue(event["type"])
	related, _ := event["related_object"].(map[string]any)
	if len(related) == 0 {
		return nil
	}
	url := stringValue(related["url"])
	if url == "" && eventType != "v2.core.account.closed" {
		return nil
	}

	relatedData := map[string]any{}
	var err error
	if url != "" {
		relatedData, err = s.stripe.RetrieveRelatedObject(ctx, url)
		if err != nil && eventType != "v2.core.account.closed" {
			return fmt.Errorf("fetch webhook related object (%s): %w", eventType, err)
		}
	}

	accountID := resolveWebhookAccountID(event, relatedData)
	if accountID == "" {
		return fmt.Errorf("resolve account id for webhook event %s", eventID)
	}

	processed, err := s.repo.IsWebhookEventProcessed(ctx, accountID, eventID)
	if err != nil {
		return err
	}
	if processed {
		return nil
	}

	switch {
	case eventType == "v2.core.account.closed":
		if id := firstString(relatedData["id"], related["id"]); id != "" {
			accountID = id
		}
		if err := s.repo.CloseStripeAccount(ctx, accountID); err != nil {
			return err
		}
	case strings.HasPrefix(eventType, "v2.core.account_person."):
		personID := stringValue(relatedData["id"])
		if personID == "" {
			return fmt.Errorf("person webhook %s has no person id", eventID)
		}
		if err := s.repo.UpsertStripePerson(ctx, accountID, personID, relatedData); err != nil {
			return err
		}
	case isAccountSyncEvent(eventType):
		latest, err := s.stripe.RetrieveConnectAccount(ctx, accountID)
		if err != nil {
			return fmt.Errorf("retrieve Stripe account %s: %w", accountID, err)
		}
		if err := s.repo.SyncStripeAccountData(ctx, accountID, latest); err != nil {
			return err
		}
		if eventType == "v2.core.account[requirements].updated" {
			s.reportRequirementErrors(ctx, accountID, latest)
		}
		if isStorerActivationEvent(eventType) {
			s.runPostActivationSetup(ctx, accountID, eventID, latest)
		}
	}
	if isAccountInfoBackfillEvent(eventType) {
		s.requestAccountInfoBackfill(accountID, eventID, eventType)
	}

	return s.recordEvent(ctx, accountID, event, relatedData)
}

const accountInfoBackfillQuietWindow = 45 * time.Second

func (s *WebhookService) requestAccountInfoBackfill(accountID, eventID, eventType string) {
	if s.backfill == nil {
		return
	}
	if err := s.backfill.MarkAccountInfoBackfillPending(context.Background(), accountID, eventID, eventType, time.Now()); err != nil {
		s.log.Error("could not mark account info backfill pending", "account_id", accountID, "error", err)
		return
	}
	s.startAccountInfoBackfillSweeper()
	s.armAccountInfoBackfill(accountID)
}

func (s *WebhookService) startAccountInfoBackfillSweeper() {
	s.backfillSweepOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(5 * time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				ids, err := s.backfill.FindPendingAccountInfoBackfills(ctx, time.Now().Add(-accountInfoBackfillQuietWindow), 20)
				cancel()
				if err != nil {
					s.log.Error("account info backfill sweep failed", "error", err)
					continue
				}
				for _, id := range ids {
					s.armAccountInfoBackfill(id)
				}
			}
		}()
	})
}

func (s *WebhookService) armAccountInfoBackfill(accountID string) {
	s.backfillMu.Lock()
	if timer := s.backfillTimers[accountID]; timer != nil {
		timer.Stop()
	}
	s.backfillTimers[accountID] = time.AfterFunc(accountInfoBackfillQuietWindow, func() {
		s.backfillMu.Lock()
		delete(s.backfillTimers, accountID)
		s.backfillMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		runStartedAt := time.Now()
		acquired, acquireErr := s.backfill.TryAcquireAccountInfoBackfill(ctx, accountID, runStartedAt.Add(-accountInfoBackfillQuietWindow), runStartedAt)
		if acquireErr != nil {
			s.log.Error("could not acquire account info backfill", "account_id", accountID, "error", acquireErr)
			return
		}
		if !acquired {
			return
		}
		s.recordBackfillActivity(ctx, accountID, "info_backfill:run:start", "info", "webhook", map[string]any{"lock_owner": "go-webhook"})
		latest, err := s.stripe.RetrieveConnectAccount(ctx, accountID)
		if err == nil {
			var persons []map[string]any
			persons, err = s.stripe.RetrieveAllConnectPersons(ctx, accountID)
			if err == nil {
				err = s.backfill.ReconcileAccountInfo(ctx, accountID, latest, persons)
			}
		}
		if err != nil {
			s.log.Error("account info backfill failed", "account_id", accountID, "error", err)
		}
		rearm, finishErr := s.backfill.FinishAccountInfoBackfill(ctx, accountID, err, runStartedAt, time.Now())
		if finishErr != nil {
			s.log.Error("could not finish account info backfill", "account_id", accountID, "error", finishErr)
		} else if rearm {
			s.recordBackfillActivity(ctx, accountID, "info_backfill:run:completed", "success", "webhook", map[string]any{"result": "changes_applied", "rearmed": true})
			s.armAccountInfoBackfill(accountID)
		} else if err != nil {
			s.recordBackfillActivity(ctx, accountID, "info_backfill:run:failure", "failed", "webhook", map[string]any{"error": err.Error()})
		} else {
			s.recordBackfillActivity(ctx, accountID, "info_backfill:run:completed", "success", "webhook", map[string]any{"result": "changes_applied"})
		}
	})
	s.backfillMu.Unlock()
}

func (s *WebhookService) recordBackfillActivity(ctx context.Context, accountID, action, status, triggeredBy string, details map[string]any) {
	entry := map[string]any{"action": action, "status": status, "source": "AccountInfoBackfillService", "triggered_by": triggeredBy, "timestamp": time.Now(), "details": details}
	if err := s.backfill.RecordAccountInfoBackfillActivity(ctx, accountID, entry); err != nil {
		s.log.Error("could not write account info backfill activity", "account_id", accountID, "action", action, "error", err)
	}
}

func (s *WebhookService) GetAccountInfoBackfillState(ctx context.Context, input string) (map[string]any, error) {
	if s.backfill == nil {
		return nil, fmt.Errorf("account info backfill is not configured")
	}
	accountID, rid, err := s.backfill.ResolveAccountInfoBackfillID(ctx, input)
	if err != nil {
		return nil, err
	}
	state, err := s.backfill.GetAccountInfoBackfillState(ctx, accountID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"account_id": accountID, "rid": rid, "state": state}, nil
}

func (s *WebhookService) RunAccountInfoBackfill(ctx context.Context, input string) (map[string]any, error) {
	if s.backfill == nil {
		return nil, fmt.Errorf("account info backfill is not configured")
	}
	accountID, _, err := s.backfill.ResolveAccountInfoBackfillID(ctx, input)
	if err != nil {
		return nil, err
	}
	requestedAt := time.Now()
	if err := s.backfill.MarkAccountInfoBackfillPending(ctx, accountID, "", "manual", requestedAt); err != nil {
		return nil, err
	}
	runStartedAt := time.Now()
	acquired, err := s.backfill.TryAcquireAccountInfoBackfill(ctx, accountID, runStartedAt.Add(time.Second), runStartedAt)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return map[string]any{"ok": false, "result": "skipped_lock"}, nil
	}
	s.recordBackfillActivity(ctx, accountID, "info_backfill:run:start", "info", "manual", map[string]any{"lock_owner": "go-webhook"})
	latest, runErr := s.stripe.RetrieveConnectAccount(ctx, accountID)
	if runErr == nil {
		var persons []map[string]any
		persons, runErr = s.stripe.RetrieveAllConnectPersons(ctx, accountID)
		if runErr == nil {
			runErr = s.backfill.ReconcileAccountInfo(ctx, accountID, latest, persons)
		}
	}
	rearm, finishErr := s.backfill.FinishAccountInfoBackfill(ctx, accountID, runErr, runStartedAt, time.Now())
	if finishErr != nil {
		return nil, finishErr
	}
	if runErr != nil {
		s.recordBackfillActivity(ctx, accountID, "info_backfill:run:failure", "failed", "manual", map[string]any{"error": runErr.Error()})
	} else {
		s.recordBackfillActivity(ctx, accountID, "info_backfill:run:completed", "success", "manual", map[string]any{"result": "changes_applied"})
	}
	if rearm {
		s.armAccountInfoBackfill(accountID)
	}
	if runErr != nil {
		return map[string]any{"ok": false, "result": "failed", "error": runErr.Error()}, nil
	}
	return map[string]any{"ok": true, "result": "changes_applied"}, nil
}

func isStorerActivationEvent(eventType string) bool {
	return eventType == "v2.core.account[configuration.storer].capability_status_updated" || eventType == "v2.core.account[configuration.storer].updated"
}

func isAccountInfoBackfillEvent(eventType string) bool {
	switch eventType {
	case "v2.core.account.updated", "v2.core.account[identity].updated", "v2.core.account[defaults].updated", "v2.core.account[configuration.merchant].updated", "v2.core.account_person.created", "v2.core.account_person.updated", "v2.core.account_person.deleted":
		return true
	default:
		return false
	}
}

// ProcessExternalAccountEvent is the Go equivalent of
// StripeAccountServices.handleExternalAccountUpdates.
func (s *WebhookService) ProcessExternalAccountEvent(ctx context.Context, event map[string]any) error {
	eventID, eventType := stringValue(event["id"]), stringValue(event["type"])
	object := eventDataObject(event)
	accountID := firstString(event["account"], object["account"])
	if accountID == "" || eventID == "" {
		return fmt.Errorf("external-account webhook is missing account or event id")
	}
	processed, err := s.repo.IsWebhookEventProcessed(ctx, accountID, eventID)
	if err != nil {
		return err
	}
	if processed {
		return nil
	}

	switch eventType {
	case "account.external_account.created", "account.external_account.updated":
		bank := map[string]any{
			"bankSortCode":        strings.Replace(stringValue(object["routing_number"]), "-", "", 1),
			"bankAccountNumber":   stringValue(object["account_number"]),
			"account_holder_name": stringValue(object["account_holder_name"]),
			"acc_country":         object["country"], "acc_currency": object["currency"],
			"stripe_bank_account_id": object["id"], "status": object["status"],
			"is_default":               object["default_for_currency"],
			"available_payout_methods": object["available_payout_methods"], "bank_name": object["bank_name"],
		}
		for key, value := range bank {
			if value == nil || value == "" {
				delete(bank, key)
			}
		}
		if err := s.repo.UpsertExternalBankAccount(ctx, accountID, bank); err != nil {
			return err
		}
	case "account.external_account.deleted":
		if err := s.repo.DeleteExternalBankAccount(ctx, accountID, stringValue(object["id"])); err != nil {
			return err
		}
	}
	return s.recordEvent(ctx, accountID, event, object)
}

func (s *WebhookService) recordEvent(ctx context.Context, accountID string, event, related map[string]any) error {
	created, _ := event["created"].(float64)
	eventLog := map[string]any{
		"id": event["id"], "type": event["type"], "accountId": accountID,
		"request_id": nestedValue(event, "request", "id"), "livemode": event["livemode"],
		"api_version":      event["api_version"],
		"event_created_at": time.Unix(int64(created), 0).Format("2006-01-02 15:04:05"),
		"processed_at":     time.Now().Format("2006-01-02 15:04:05"),
	}
	if len(related) > 0 {
		eventLog["action_result"] = map[string]any{"statusCode": 200, "msg": "Webhook event processed"}
	}
	if _, err := s.repo.RecordWebhookEventIfNew(ctx, accountID, eventLog); err != nil {
		return err
	}
	return nil
}

func isAccountSyncEvent(eventType string) bool {
	if eventType == "v2.core.account.updated" || eventType == "v2.core.account[defaults].updated" || eventType == "v2.core.account[identity].updated" || eventType == "v2.core.account[requirements].updated" {
		return true
	}
	for _, key := range []string{"merchant", "recipient", "storer", "card_creator", "customer"} {
		if strings.HasPrefix(eventType, "v2.core.account[configuration."+key+"]") {
			return true
		}
	}
	return false
}

func resolveWebhookAccountID(event, related map[string]any) string {
	for _, candidate := range []any{related["account"], related["id"], nestedValue(event, "related_object", "id"), nestedValue(event, "related_object", "url"), event["account"], nestedValue(event, "data", "object", "account")} {
		if value := stringValue(candidate); value != "" {
			if id := accountIDPattern.FindString(value); id != "" {
				return id
			}
		}
	}
	return ""
}

func eventDataObject(event map[string]any) map[string]any {
	data, _ := event["data"].(map[string]any)
	object, _ := data["object"].(map[string]any)
	return object
}

func nestedValue(root map[string]any, keys ...string) any {
	var current any = root
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[key]
	}
	return current
}

func stringValue(value any) string { result, _ := value.(string); return result }
func firstString(values ...any) string {
	for _, value := range values {
		if result := stringValue(value); result != "" {
			return result
		}
	}
	return ""
}
