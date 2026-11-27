package application

import (
	"context"
	"fmt"
	"time"

	"GoBank/internal/modules/stripe_account/domain"
)

var postActivationStageNames = []string{"create_financial_account", "await_financial_account_open", "create_cardholder", "create_virtual_card", "register_team_member"}

func (s *WebhookService) runPostActivationSetup(ctx context.Context, accountID, eventID string, snapshot map[string]any) {
	if s.activation == nil || stringValue(nestedValue(snapshot, "configuration", "storer", "capabilities", "holds_currencies", "gbp", "status")) != "active" {
		return
	}
	state, err := s.activation.GetPostActivationContext(ctx, accountID)
	if err != nil {
		s.log.Error("could not load post-activation context", "account_id", accountID, "error", err)
		return
	}
	if state.OnboardingSource != "create_business" && state.OnboardingSource != "add_bank_owner" {
		return
	}
	setup := cloneMap(state.Setup)
	if setup["status"] == "completed" {
		return
	}
	setup["status"] = "in_progress"
	if setup["triggered_at"] == nil {
		setup["triggered_at"] = time.Now()
	}
	if setup["trigger_event_id"] == nil || setup["trigger_event_id"] == "" {
		setup["trigger_event_id"] = eventID
	}
	setup["stages"] = map[string]any{}
	stages := setup["stages"].(map[string]any)
	if old, ok := state.Setup["stages"].(map[string]any); ok {
		for k, v := range old {
			stages[k] = v
		}
	}
	if err := s.activation.SavePostActivationSetup(ctx, accountID, setup); err != nil {
		s.log.Error("could not start post-activation setup", "account_id", accountID, "error", err)
		return
	}
	fail := func(stage, code string, cause error) {
		stages[stage] = map[string]any{"status": "failed", "error_code": code, "error": cause.Error(), "updated_at": time.Now()}
		setup["status"], setup["current_stage"], setup["last_error"] = "failed", stage, cause.Error()
		if err := s.activation.SavePostActivationSetup(ctx, accountID, setup); err != nil {
			s.log.Error("could not persist failed post-activation stage", "account_id", accountID, "stage", stage, "error", err)
		}
	}

	faStage := stageDetails(stages, "create_financial_account")
	faID := stringValue(nestedValue(faStage, "details", "financial_account_id"))
	if faID == "" {
		faID = stringValue(faStage["financial_account_id"])
	}
	var financialAccount map[string]any
	if faID == "" {
		displayName := firstString(state.BusinessName, stringValue(nestedValue(snapshot, "identity", "business_details", "doing_business_as")), "Bank Account")
		payload := map[string]any{"type": "storage", "storage": map[string]any{"holds_currencies": []string{"gbp"}}, "display_name": displayName, "metadata": map[string]string{"connected_account_id": accountID, "rid": state.RID, "source": "post_activation_setup"}}
		financialAccount, err = s.stripe.CreateTreasuryFinancialAccount(ctx, accountID, "fa-"+accountID+"-post_activation", payload)
		if err != nil {
			fail("create_financial_account", "STRIPE_CREATE_FAILED", err)
			return
		}
		faID = stringValue(financialAccount["id"])
		if faID == "" {
			fail("create_financial_account", "FA_ID_MISSING", fmt.Errorf("Stripe returned a financial account without an id"))
			return
		}
		metadata := map[string]string{"rid": state.RID, "source": "post_activation_setup", "display_name": displayName}
		if err = s.activation.SaveTreasuryFinancialAccount(ctx, accountID, state.RID, financialAccount, metadata); err != nil {
			fail("create_financial_account", "DB_SAVE_FAILED", err)
			return
		}
		faStage = map[string]any{"status": "completed", "details": map[string]any{"financial_account_id": faID, "display_name": displayName}, "completed_at": time.Now()}
		stages["create_financial_account"] = faStage
		if err := s.activation.SavePostActivationSetup(ctx, accountID, setup); err != nil {
			fail("create_financial_account", "DB_SAVE_FAILED", err)
			return
		}
	}
	if financialAccount == nil {
		financialAccount, err = s.stripe.RetrieveTreasuryFinancialAccount(ctx, accountID, faID)
		if err != nil {
			fail("await_financial_account_open", "STRIPE_FETCH_FAILED", err)
			return
		}
	}
	if stringValue(financialAccount["status"]) != "open" {
		fail("await_financial_account_open", "AWAITING_FA_OPEN", fmt.Errorf("financial account %s is not open yet", faID))
		return
	}
	if _, err := s.activation.FindTreasuryFinancialAddress(ctx, accountID, faID); err == domain.ErrNotFound {
		address, addressErr := s.stripe.CreateTreasuryFinancialAddress(ctx, accountID, map[string]any{"type": "gb_bank_account", "financial_account": faID})
		if addressErr == nil {
			addressErr = s.activation.CreateTreasuryFinancialAddress(ctx, accountID, faID, address)
		}
		if addressErr != nil {
			if pendingErr := s.activation.MarkTreasuryFinancialAddressPending(ctx, faID, true); pendingErr != nil {
				s.log.Error("could not mark Treasury financial address pending", "account_id", accountID, "error", pendingErr)
			}
			fail("await_financial_account_open", "FINANCIAL_ADDRESS_FAILED", addressErr)
			return
		} else if pendingErr := s.activation.MarkTreasuryFinancialAddressPending(ctx, faID, false); pendingErr != nil {
			s.log.Error("could not clear Treasury financial address pending flag", "account_id", accountID, "error", pendingErr)
		}
	} else if err != nil {
		s.log.Error("could not check Treasury financial address", "account_id", accountID, "financial_account_id", faID, "error", err)
	}
	stages["await_financial_account_open"] = map[string]any{"status": "completed", "details": map[string]any{"financial_account_id": faID, "source": "stripe"}, "completed_at": time.Now()}
	for _, stage := range []string{"create_cardholder", "create_virtual_card"} {
		if existing := stageDetails(stages, stage); existing["status"] != "completed" {
			stages[stage] = map[string]any{"status": "skipped", "details": map[string]any{"skipped": true, "reason": "card_issuance_temporarily_disabled"}, "completed_at": time.Now()}
		}
	}
	if state.MainOwnerUserID == "" {
		fail("register_team_member", "OWNER_NOT_REGISTERED", fmt.Errorf("main owner has not registered as a Valt user"))
		return
	}
	if state.RID == "" {
		fail("register_team_member", "MISSING_RID", fmt.Errorf("Stripe account has no rid"))
		return
	}
	if err := s.activation.AddIssuingTeamMember(ctx, state.RID, accountID, state.MainOwnerUserID); err != nil {
		fail("register_team_member", "TEAM_MEMBER_SAVE_FAILED", err)
		return
	}
	stages["register_team_member"] = map[string]any{"status": "completed", "details": map[string]any{"rid": state.RID, "connected_account_id": accountID, "user_id": state.MainOwnerUserID}, "completed_at": time.Now()}
	setup["status"], setup["current_stage"], setup["completed_at"], setup["last_error"] = "completed", "", time.Now(), nil
	if err := s.activation.SavePostActivationSetup(ctx, accountID, setup); err != nil {
		s.log.Error("could not complete post-activation setup", "account_id", accountID, "error", err)
	}
}

func cloneMap(value map[string]any) map[string]any {
	result := make(map[string]any, len(value))
	for k, v := range value {
		result[k] = v
	}
	return result
}

func stageDetails(stages map[string]any, name string) map[string]any {
	value, _ := stages[name].(map[string]any)
	if value == nil {
		return map[string]any{}
	}
	return value
}
