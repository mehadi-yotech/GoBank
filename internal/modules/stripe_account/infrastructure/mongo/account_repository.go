package mongo

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	mongodriver "go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"GoBank/internal/modules/stripe_account/domain"
	sharedmongo "GoBank/internal/shared/mongo"
)

const collStripeAccounts = "stripe_account"

// AccountRepository stores account aggregates in MongoDB, matching the legacy
// document collection used by the Node service.
type AccountRepository struct {
	client *sharedmongo.Client
	crypto domain.CryptoPort
}

var _ domain.AccountRepository = (*AccountRepository)(nil)
var _ domain.WebhookRepository = (*AccountRepository)(nil)
var _ domain.WebhookActivationRepository = (*AccountRepository)(nil)
var _ domain.WebhookBackfillRepository = (*AccountRepository)(nil)

func NewAccountRepository(client *sharedmongo.Client, crypto domain.CryptoPort) *AccountRepository {
	return &AccountRepository{client: client, crypto: crypto}
}

func (r *AccountRepository) Create(ctx context.Context, account *domain.Account) error {
	if len(account.StripeConnectPersons) == 0 && len(account.ConnectAccountPersons) > 0 {
		account.StripeConnectPersons = make([]domain.StripeConnectPerson, 0, len(account.ConnectAccountPersons))
		for _, person := range account.ConnectAccountPersons {
			account.StripeConnectPersons = append(account.StripeConnectPersons, domain.StripeConnectPerson{
				ID:        person.StripePersonID,
				Phone:     person.Phone,
				GivenName: person.FirstName,
				Surname:   person.LastName,
			})
		}
	}
	if account.ID == "" {
		account.ID = account.AccountID
	}
	if account.AccountID == "" {
		account.AccountID = account.ID
	}
	if account.CreatedAt.IsZero() {
		account.CreatedAt = account.UpdatedAt
	}
	if account.UpdatedAt.IsZero() {
		account.UpdatedAt = account.CreatedAt
	}
	if r.crypto != nil {
		var err error
		if account.Dob, err = r.crypto.EncryptIfPlaintext(account.Dob); err != nil {
			return fmt.Errorf("mongo: encrypt account dob: %w", err)
		}
		if account.AccountType, err = r.crypto.EncryptIfPlaintext(account.AccountType); err != nil {
			return fmt.Errorf("mongo: encrypt account type: %w", err)
		}
	}
	_, err := r.client.Collection(collStripeAccounts).InsertOne(ctx, account)
	if err != nil {
		return fmt.Errorf("mongo: insert stripe account: %w", err)
	}
	return nil
}

func (r *AccountRepository) AddOwner(ctx context.Context, owner *domain.Owner) error {
	if r.crypto != nil {
		var err error
		if owner.Dob, err = r.crypto.EncryptIfPlaintext(owner.Dob); err != nil {
			return fmt.Errorf("mongo: encrypt owner dob: %w", err)
		}
	}
	_, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx,
		bson.M{"_id": owner.StripeAccountID}, bson.M{"$push": bson.M{"owners": owner}})
	if err != nil {
		return fmt.Errorf("mongo: add account owner: %w", err)
	}
	return nil
}

func (r *AccountRepository) CreateBankDetail(ctx context.Context, detail *domain.BankDetail) error {
	if r.crypto != nil {
		var err error
		if detail.SortCode, err = r.crypto.EncryptIfPlaintext(detail.SortCode); err != nil {
			return fmt.Errorf("mongo: encrypt sort code: %w", err)
		}
		if detail.AccountNumber, err = r.crypto.EncryptIfPlaintext(detail.AccountNumber); err != nil {
			return fmt.Errorf("mongo: encrypt account number: %w", err)
		}
		if detail.AccountHolderName, err = r.crypto.EncryptIfPlaintext(detail.AccountHolderName); err != nil {
			return fmt.Errorf("mongo: encrypt account holder: %w", err)
		}
	}
	_, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx,
		bson.M{"_id": detail.StripeAccountID}, bson.M{"$push": bson.M{"bank_details": detail}})
	if err != nil {
		return fmt.Errorf("mongo: add bank detail: %w", err)
	}
	return nil
}

func (r *AccountRepository) AppendActivityLog(ctx context.Context, accountID string, entry *domain.ActivityLogEntry) error {
	res, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx,
		bson.M{"_id": accountID}, bson.M{"$push": bson.M{"activity_logs": entry}})
	if err != nil {
		return fmt.Errorf("mongo: append activity log: %w", err)
	}
	if res.MatchedCount == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *AccountRepository) FindAccountWithOwners(ctx context.Context, accountID string) (*domain.Account, []domain.Owner, error) {
	var account domain.Account
	err := r.client.Collection(collStripeAccounts).FindOne(ctx, bson.M{"_id": accountID}).Decode(&account)
	if err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return nil, nil, domain.ErrNotFound
		}
		return nil, nil, fmt.Errorf("mongo: find stripe account: %w", err)
	}
	if r.crypto != nil {
		account.Dob = r.crypto.DecryptIfCiphertext(account.Dob)
		account.AccountType = r.crypto.DecryptIfCiphertext(account.AccountType)
		for i := range account.Owners {
			account.Owners[i].Dob = r.crypto.DecryptIfCiphertext(account.Owners[i].Dob)
		}
		for i := range account.BankDetails {
			b := &account.BankDetails[i]
			b.SortCode = r.crypto.DecryptIfCiphertext(b.SortCode)
			b.AccountNumber = r.crypto.DecryptIfCiphertext(b.AccountNumber)
			b.AccountHolderName = r.crypto.DecryptIfCiphertext(b.AccountHolderName)
		}
	}
	if len(account.ConnectAccountPersons) == 0 && len(account.StripeConnectPersons) > 0 {
		account.ConnectAccountPersons = make([]domain.Owner, 0, len(account.StripeConnectPersons))
		for _, person := range account.StripeConnectPersons {
			account.ConnectAccountPersons = append(account.ConnectAccountPersons, domain.Owner{
				StripePersonID: person.ID,
				Phone:          person.Phone,
				FirstName:      person.GivenName,
				LastName:       person.Surname,
			})
		}
	}
	return &account, account.Owners, nil
}

func (r *AccountRepository) Ping(ctx context.Context) error { return r.client.Ping(ctx) }

func (r *AccountRepository) IsWebhookEventProcessed(ctx context.Context, accountID, eventID string) (bool, error) {
	count, err := r.client.Collection(collStripeAccounts).CountDocuments(ctx, bson.M{"_id": accountID, "webhook_events_logs.id": eventID})
	if err != nil {
		return false, fmt.Errorf("mongo: check webhook event: %w", err)
	}
	return count > 0, nil
}

func (r *AccountRepository) RecordWebhookEventIfNew(ctx context.Context, accountID string, event map[string]any) (bool, error) {
	eventID, _ := event["id"].(string)
	if accountID == "" || eventID == "" {
		return false, fmt.Errorf("mongo: webhook event requires account and event ids")
	}
	res, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx,
		bson.M{"_id": accountID, "webhook_events_logs.id": bson.M{"$ne": eventID}},
		bson.M{"$push": bson.M{"webhook_events_logs": bson.M{"$each": []any{event}, "$slice": -250}}})
	if err != nil {
		return false, fmt.Errorf("mongo: record webhook event: %w", err)
	}
	return res.ModifiedCount > 0, nil
}

func (r *AccountRepository) SyncStripeAccountData(ctx context.Context, accountID string, stripeAccount map[string]any) error {
	sets := bson.M{"stripeData": stripeAccount}
	for key, value := range stripeAccount {
		if key != "_id" && key != "stripeData" && !strings.Contains(key, ".") {
			sets[key] = value
		}
	}
	res, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx, bson.M{"_id": accountID}, bson.M{"$set": sets})
	if err != nil {
		return fmt.Errorf("mongo: sync Stripe account: %w", err)
	}
	if res.MatchedCount == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *AccountRepository) CloseStripeAccount(ctx context.Context, accountID string) error {
	res, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx, bson.M{"_id": accountID}, bson.M{"$set": bson.M{"status": "closed", "deleted": true}})
	if err != nil {
		return fmt.Errorf("mongo: close Stripe account: %w", err)
	}
	if res.MatchedCount == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *AccountRepository) UpsertStripePerson(ctx context.Context, accountID, personID string, person map[string]any) error {
	if personID == "" {
		return fmt.Errorf("mongo: Stripe person id is required")
	}
	var current struct {
		Persons []bson.M `bson:"connect_account_persons"`
	}
	coll := r.client.Collection(collStripeAccounts)
	if err := coll.FindOne(ctx, bson.M{"_id": accountID}).Decode(&current); err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("mongo: read Stripe persons: %w", err)
	}
	merged := bson.M{}
	found := false
	for _, existing := range current.Persons {
		id, _ := existing["id"].(string)
		if id == personID {
			for k, v := range existing {
				merged[k] = v
			}
			found = true
			break
		}
	}
	for k, v := range person {
		merged[k] = v
	}
	merged["id"] = personID
	if !found {
		current.Persons = append(current.Persons, merged)
	} else {
		for i, existing := range current.Persons {
			if existing["id"] == personID {
				current.Persons[i] = merged
				break
			}
		}
	}
	_, err := coll.UpdateOne(ctx, bson.M{"_id": accountID}, bson.M{"$set": bson.M{"connect_account_persons": current.Persons}})
	if err != nil {
		return fmt.Errorf("mongo: upsert Stripe person: %w", err)
	}
	return nil
}

// ReconcileStripePersons replaces the Stripe mirror after info-change events,
// healing missed/out-of-order create, update, and delete deliveries.
func (r *AccountRepository) ReconcileStripePersons(ctx context.Context, accountID string, persons []map[string]any) error {
	res, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx, bson.M{"_id": accountID}, bson.M{"$set": bson.M{"connect_account_persons": persons}})
	if err != nil {
		return fmt.Errorf("mongo: reconcile Stripe persons: %w", err)
	}
	if res.MatchedCount == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *AccountRepository) MarkAccountInfoBackfillPending(ctx context.Context, accountID, eventID, eventType string, at time.Time) error {
	if accountID == "" {
		return fmt.Errorf("mongo: account id is required for backfill")
	}
	coll := r.client.Collection("stripe_connect_backfill_state")
	if _, err := coll.UpdateOne(ctx, bson.M{"connect_account_id": accountID}, bson.M{"$setOnInsert": bson.M{"status": "idle", "runs": 0, "createdAt": at}}, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("mongo: ensure account info backfill state: %w", err)
	}
	_, err := coll.UpdateOne(ctx, bson.M{"connect_account_id": accountID, "status": bson.M{"$ne": "in_progress"}}, bson.M{"$set": bson.M{"status": "pending"}})
	if err != nil {
		return fmt.Errorf("mongo: mark account info backfill pending: %w", err)
	}
	update := bson.M{"$set": bson.M{"last_event_at": at}}
	if eventID != "" {
		update["$push"] = bson.M{"trigger_events": bson.M{"$each": []any{bson.M{"id": eventID, "type": eventType, "at": at}}, "$slice": -20}}
	}
	_, err = coll.UpdateOne(ctx, bson.M{"connect_account_id": accountID}, update)
	if err != nil {
		return fmt.Errorf("mongo: mark account info backfill pending: %w", err)
	}
	return nil
}

func (r *AccountRepository) ResolveAccountInfoBackfillID(ctx context.Context, input string) (string, string, error) {
	var account struct {
		ID        string `bson:"_id"`
		AccountID string `bson:"account_id"`
		RID       string `bson:"rid"`
	}
	err := r.client.Collection(collStripeAccounts).FindOne(ctx, bson.M{"$or": bson.A{bson.M{"_id": input}, bson.M{"account_id": input}}}).Decode(&account)
	if err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return "", "", domain.ErrNotFound
		}
		return "", "", fmt.Errorf("mongo: resolve backfill account: %w", err)
	}
	if account.AccountID != "" {
		return account.AccountID, account.RID, nil
	}
	return account.ID, account.RID, nil
}

func (r *AccountRepository) GetAccountInfoBackfillState(ctx context.Context, accountID string) (map[string]any, error) {
	var state bson.M
	err := r.client.Collection("stripe_connect_backfill_state").FindOne(ctx, bson.M{"connect_account_id": accountID}).Decode(&state)
	if err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return nil, nil
		}
		return nil, fmt.Errorf("mongo: read account info backfill state: %w", err)
	}
	return map[string]any(state), nil
}

func (r *AccountRepository) RecordAccountInfoBackfillActivity(ctx context.Context, accountID string, entry map[string]any) error {
	if accountID == "" || len(entry) == 0 {
		return nil
	}
	entry["connect_account_id"] = accountID
	if _, err := r.client.Collection("stripe_connect_backfill_activity_log").InsertOne(ctx, entry); err != nil {
		return fmt.Errorf("mongo: insert account info backfill activity: %w", err)
	}
	return nil
}

func (r *AccountRepository) FinishAccountInfoBackfill(ctx context.Context, accountID string, runErr error, runStartedAt, at time.Time) (bool, error) {
	status, result := "idle", "completed"
	fields := bson.M{"status": status, "last_run_at": at, "last_run_result": result, "lock_acquired_at": nil, "lock_owner": ""}
	if runErr != nil {
		fields["status"], fields["last_run_result"], fields["last_error"] = "failed", "failed", runErr.Error()
	} else {
		fields["last_error"] = nil
	}
	coll := r.client.Collection("stripe_connect_backfill_state")
	res, err := coll.UpdateOne(ctx, bson.M{"connect_account_id": accountID, "last_event_at": bson.M{"$lte": runStartedAt}}, bson.M{"$set": fields, "$inc": bson.M{"runs": 1}})
	if err != nil {
		return false, fmt.Errorf("mongo: finish account info backfill: %w", err)
	}
	if res.MatchedCount > 0 {
		return false, nil
	}
	fields["status"] = "pending"
	_, err = coll.UpdateOne(ctx, bson.M{"connect_account_id": accountID}, bson.M{"$set": fields, "$inc": bson.M{"runs": 1}})
	if err != nil {
		return false, fmt.Errorf("mongo: requeue account info backfill: %w", err)
	}
	return true, nil
}

func (r *AccountRepository) TryAcquireAccountInfoBackfill(ctx context.Context, accountID string, quietBefore, at time.Time) (bool, error) {
	staleBefore := at.Add(-90 * time.Second)
	res, err := r.client.Collection("stripe_connect_backfill_state").UpdateOne(ctx, bson.M{"connect_account_id": accountID, "last_event_at": bson.M{"$lte": quietBefore}, "$or": bson.A{bson.M{"status": bson.M{"$in": bson.A{"pending", "failed"}}}, bson.M{"status": "in_progress", "$or": bson.A{bson.M{"lock_acquired_at": bson.M{"$exists": false}}, bson.M{"lock_acquired_at": nil}, bson.M{"lock_acquired_at": bson.M{"$lt": staleBefore}}}}}}, bson.M{"$set": bson.M{"status": "in_progress", "lock_acquired_at": at, "lock_owner": "go-webhook"}})
	if err != nil {
		return false, fmt.Errorf("mongo: acquire account info backfill: %w", err)
	}
	return res.ModifiedCount == 1, nil
}

func (r *AccountRepository) FindPendingAccountInfoBackfills(ctx context.Context, quietBefore time.Time, limit int64) ([]string, error) {
	if limit <= 0 {
		limit = 20
	}
	cursor, err := r.client.Collection("stripe_connect_backfill_state").Find(ctx, bson.M{"status": "pending", "last_event_at": bson.M{"$lt": quietBefore}}, options.Find().SetLimit(limit).SetProjection(bson.M{"connect_account_id": 1}))
	if err != nil {
		return nil, fmt.Errorf("mongo: find pending account info backfills: %w", err)
	}
	defer cursor.Close(ctx)
	ids := make([]string, 0)
	for cursor.Next(ctx) {
		var state struct {
			AccountID string `bson:"connect_account_id"`
		}
		if err := cursor.Decode(&state); err != nil {
			return nil, err
		}
		if state.AccountID != "" {
			ids = append(ids, state.AccountID)
		}
	}
	if err := cursor.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// ReconcileAccountInfo applies the same safety rules as the Node info mapper:
// only whitelisted, non-empty Stripe values update flat fields; owners are
// matched by Stripe person id then email; removed people are soft-inactivated
// in business_company_info and unlinked from stripe_account.owners.
func (r *AccountRepository) ReconcileAccountInfo(ctx context.Context, accountID string, stripe map[string]any, persons []map[string]any) error {
	coll := r.client.Collection(collStripeAccounts)
	var account bson.M
	if err := coll.FindOne(ctx, bson.M{"_id": accountID}).Decode(&account); err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("mongo: load account for info backfill: %w", err)
	}
	flat := desiredStripeFlat(stripe, persons)
	sets := bson.M{"stripeData": stripe, "connect_account_persons": persons, "updatedAt": time.Now()}
	for key, value := range flat {
		if key == "dob" {
			desired := mapString(value)
			current := mapString(account[key])
			if r.crypto != nil {
				current = r.crypto.DecryptIfCiphertext(current)
			}
			if desired != "" && current != desired {
				if r.crypto != nil {
					encrypted, err := r.crypto.EncryptIfPlaintext(desired)
					if err != nil {
						return fmt.Errorf("mongo: encrypt reconciled account dob: %w", err)
					}
					desired = encrypted
				}
				sets[key] = desired
			}
			continue
		}
		if value != nil && value != "" {
			if !equivalentBackfill(account[key], value, key) {
				sets[key] = value
			}
		}
	}
	for path, value := range desiredStripeAddresses(stripe, persons) {
		if !equivalentBackfill(account[path], value, path) {
			sets[path] = value
		}
	}
	owners, _ := account["owners"].(bson.A)
	nextOwners, links, removed, changed := reconcileStripeOwners(owners, persons, stringAt(stripe, "identity", "country"), r.crypto)
	if changed {
		sets["owners"] = nextOwners
	}
	if len(sets) > 0 {
		if _, err := coll.UpdateOne(ctx, bson.M{"_id": accountID}, bson.M{"$set": sets}); err != nil {
			return fmt.Errorf("mongo: reconcile account info: %w", err)
		}
	}
	if err := r.reconcileBusinessCompanyInfo(ctx, accountID, stripe, persons, links, removed); err != nil {
		return err
	}
	return nil
}

func desiredStripeFlat(stripe map[string]any, persons []map[string]any) map[string]any {
	identity := mapAt(stripe, "identity")
	business := mapAt(identity, "business_details")
	merchant := mapAt(mapAt(stripe, "configuration"), "merchant")
	support := mapAt(merchant, "support")
	profile := mapAt(mapAt(stripe, "defaults"), "profile")
	flat := map[string]any{"b_email": stripe["contact_email"], "b_phone": business["phone"], "legal_business_name": business["registered_name"], "name": business["registered_name"], "business_url": firstAny(business["url"], profile["business_url"]), "support_email": support["email"], "support_phone": support["phone"], "mcc": merchant["mcc"], "business_type": identity["entity_type"], "country": identity["country"], "short_desc": business["product_description"], "business_name": firstAny(business["doing_business_as"], profile["doing_business_as"])}
	descriptor := merchant["statement_descriptor"]
	if descriptorMap, ok := descriptor.(map[string]any); ok {
		descriptor = descriptorMap["descriptor"]
	}
	flat["statement_descriptor"] = descriptor
	for _, raw := range arrayAt(business["id_numbers"]) {
		item := valueMap(raw)
		kind := strings.ToLower(mapString(item["type"]))
		if strings.Contains(kind, "crn") || strings.Contains(kind, "registration") {
			flat["company_number"] = item["value"]
		}
		if strings.Contains(kind, "vat") {
			flat["business_vat_id"] = item["value"]
		}
	}
	var individual map[string]any
	if identity["entity_type"] == "individual" {
		individual = mapAt(identity, "individual")
	} else {
		for _, p := range persons {
			if boolAt(mapAt(p, "relationship"), "representative") {
				individual = p
				break
			}
		}
	}
	if individual != nil {
		flat["first_name"], flat["last_name"] = individual["given_name"], individual["surname"]
		if dob := mapAt(individual, "date_of_birth"); len(dob) > 0 {
			flat["dob"] = fmt.Sprintf("%04v-%02v-%02v", dob["year"], dob["month"], dob["day"])
		}
	}
	return flat
}

func desiredStripeAddresses(stripe map[string]any, persons []map[string]any) map[string]any {
	identity := mapAt(stripe, "identity")
	business := mapAt(mapAt(identity, "business_details"), "address")
	values := map[string]any{}
	add := func(prefix string, address map[string]any) {
		if address == nil || (emptyValue(address["line1"]) && emptyValue(address["city"]) && emptyValue(address["postal_code"])) {
			return
		}
		values[prefix+"address"] = nonempty(address["line1"])
		values[prefix+"city"] = nonempty(address["city"])
		values[prefix+"postcode"] = nonempty(address["postal_code"])
		values[prefix+"state"] = nonempty(address["state"])
	}
	add("b_", business)
	var person map[string]any
	if identity["entity_type"] == "individual" {
		person = mapAt(identity, "individual")
	} else {
		for _, p := range persons {
			if boolAt(mapAt(p, "relationship"), "representative") {
				person = p
				break
			}
		}
	}
	if person != nil {
		add("p_", mapAt(person, "address"))
	}
	return values
}

func reconcileStripeOwners(raw bson.A, persons []map[string]any, country string, crypto domain.CryptoPort) (bson.A, map[string]string, map[string]string, bool) {
	owners := make([]bson.M, 0, len(raw))
	for _, value := range raw {
		if m := normalizeBSONMap(value); len(m) > 0 {
			owners = append(owners, m)
		}
	}
	links, live, removed := map[string]string{}, map[string]bool{}, map[string]string{}
	changed := false
	for _, person := range persons {
		id := mapString(person["id"])
		if id == "" {
			continue
		}
		live[id] = true
		email := mapString(person["email"])
		idx := -1
		for i, o := range owners {
			if mapString(o["stripe_person_id"]) == id {
				idx = i
				break
			}
		}
		if idx < 0 && email != "" {
			for i, o := range owners {
				if strings.EqualFold(strings.TrimSpace(mapString(o["email"])), strings.TrimSpace(email)) {
					idx = i
					break
				}
			}
		}
		rel := mapAt(person, "relationship")
		addr := mapAt(person, "address")
		if idx < 0 {
			flag := bson.NewObjectID().Hex()
			dob := stripeDOB(person)
			if dob != "" && crypto != nil {
				if encrypted, err := crypto.EncryptIfPlaintext(dob); err == nil {
					dob = encrypted
				}
			}
			owners = append(owners, bson.M{"fname": person["given_name"], "lname": person["surname"], "email": email, "phone": person["phone"], "dob": dob, "address": bson.M{"address_line_1": addr["line1"], "address_line_2": addr["line2"], "city": addr["city"], "state": addr["state"], "postcode": addr["postal_code"], "country": firstAny(addr["country"], country)}, "percentage": percentString(rel["percent_ownership"]), "is_main_owner": boolAt(rel, "representative"), "stripe_person_id": id, "source_temp_user_id_flag": flag, "relationship": rel})
			links[id] = flag
			changed = true
			continue
		}
		o := owners[idx]
		flag := mapString(o["source_temp_user_id_flag"])
		if flag != "" {
			links[id] = flag
		}
		fields := map[string]any{"fname": person["given_name"], "lname": person["surname"], "email": email, "phone": person["phone"], "stripe_person_id": id}
		if pct := rel["percent_ownership"]; pct != nil && fmt.Sprint(pct) != "" {
			fields["percentage"] = percentString(pct)
		}
		for key, val := range fields {
			if !emptyValue(val) && !equivalentBackfill(o[key], val, key) {
				o[key] = val
				changed = true
			}
		}
		currentDOB := mapString(o["dob"])
		if crypto != nil {
			currentDOB = crypto.DecryptIfCiphertext(currentDOB)
		}
		if dob := stripeDOB(person); dob != "" && currentDOB != dob {
			if crypto != nil {
				if encrypted, err := crypto.EncryptIfPlaintext(dob); err == nil {
					dob = encrypted
				}
			}
			o["dob"] = dob
			changed = true
		}
		oldAddress := mapAt(o, "address")
		address := mergeAddress(cloneBSONMap(oldAddress), addr)
		if !reflect.DeepEqual(oldAddress, address) {
			changed = true
		}
		o["address"] = address
		relExisting := mapAt(o, "relationship")
		for _, key := range []string{"director", "representative", "owner", "executive", "title", "percent_ownership"} {
			if val, ok := rel[key]; ok && (key != "title" || !emptyValue(val)) && !equivalentBackfill(relExisting[key], val, key) {
				relExisting[key] = val
				changed = true
			}
		}
		o["relationship"] = relExisting
	}
	kept := make(bson.A, 0, len(owners))
	for _, o := range owners {
		id := mapString(o["stripe_person_id"])
		if id != "" && !live[id] {
			removed[id] = mapString(o["source_temp_user_id_flag"])
			changed = true
			continue
		}
		kept = append(kept, o)
	}
	return kept, links, removed, changed
}

func (r *AccountRepository) reconcileBusinessCompanyInfo(ctx context.Context, accountID string, stripe map[string]any, persons []map[string]any, links map[string]string, removed map[string]string) error {
	coll := r.client.Collection(collBusinessCompanyInfo)
	var company bson.M
	if err := coll.FindOne(ctx, bson.M{"connect_id": accountID}).Decode(&company); err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return nil
		}
		return fmt.Errorf("mongo: load business company info for backfill: %w", err)
	}
	info := mapAt(company, "companyInfo")
	identity := mapAt(stripe, "identity")
	business := mapAt(identity, "business_details")
	merchant := mapAt(mapAt(stripe, "configuration"), "merchant")
	support := mapAt(merchant, "support")
	set := bson.M{}
	scalar := map[string]any{"name": business["registered_name"], "trading_name": business["doing_business_as"], "phone": business["phone"], "url": business["url"], "treasury_merchant_category": merchant["mcc"], "product_description": business["product_description"], "trading_phone": support["phone"]}
	desc := merchant["statement_descriptor"]
	if dm, ok := desc.(map[string]any); ok {
		desc = dm["descriptor"]
	}
	scalar["statement_descriptor"] = desc
	for key, v := range scalar {
		if !emptyValue(v) && !equivalentBackfill(info[key], v, key) {
			set["companyInfo."+key] = v
		}
	}
	setAddr := func(path string, addr map[string]any) {
		if addr == nil || (emptyValue(addr["line1"]) && emptyValue(addr["city"]) && emptyValue(addr["postal_code"])) {
			return
		}
		current := mapAt(info, path)
		for key, val := range map[string]any{"address_line_1": addr["line1"], "address_line_2": addr["line2"], "city": addr["city"], "state": addr["state"], "postcode": addr["postal_code"], "country": addr["country"]} {
			if key == "country" && emptyValue(val) {
				continue
			}
			if !equivalentBackfill(current[key], nonempty(val), key) {
				set["companyInfo."+path+"."+key] = nonempty(val)
			}
		}
	}
	setAddr("address", mapAt(business, "address"))
	setAddr("trading_address", mapAt(support, "address"))
	owners, _ := company["owners"].(bson.A)
	bciOwners := make([]bson.M, 0, len(owners))
	for _, v := range owners {
		if m := normalizeBSONMap(v); len(m) > 0 {
			bciOwners = append(bciOwners, m)
		}
	}
	bciOwnersChanged := false
	for _, p := range persons {
		id := mapString(p["id"])
		if id == "" {
			continue
		}
		email := mapString(p["email"])
		flag := links[id]
		idx := -1
		for i, o := range bciOwners {
			if flag != "" && mapString(o["temp_user_id_flag"]) == flag {
				idx = i
				break
			}
		}
		if idx < 0 && email != "" {
			for i, o := range bciOwners {
				if strings.EqualFold(mapString(o["email"]), email) {
					idx = i
					break
				}
			}
		}
		rel := mapAt(p, "relationship")
		a := mapAt(p, "address")
		if idx < 0 {
			if flag == "" {
				flag = bson.NewObjectID().Hex()
			}
			bciOwners = append(bciOwners, bson.M{"name": strings.TrimSpace(mapString(p["given_name"]) + " " + mapString(p["surname"])), "fname": p["given_name"], "lname": p["surname"], "DOB": stripeDOB(p), "percentage": percentString(rel["percent_ownership"]), "email": email, "phone_number": p["phone"], "address": bson.M{"address_line_1": a["line1"], "address_line_2": a["line2"], "city": a["city"], "state": a["state"], "postcode": a["postal_code"], "country": a["country"]}, "temp_user_id_flag": flag, "role": "additional", "main_owner": "NO", "owner_status": "active", "internal_update": true, "userId": "", "files": bson.A{}, "assigned_wallet": bson.A{}})
			bciOwnersChanged = true
			continue
		}
		o := bciOwners[idx]
		fields := map[string]any{"fname": p["given_name"], "lname": p["surname"], "email": email, "phone_number": p["phone"], "percentage": percentString(rel["percent_ownership"])}
		if dob := stripeDOB(p); dob != "" {
			fields["DOB"] = dob
		}
		for k, v := range fields {
			if !emptyValue(v) && !equivalentBackfill(o[k], v, k) {
				o[k] = v
				bciOwnersChanged = true
				if k == "fname" || k == "lname" {
					o["name"] = strings.TrimSpace(mapString(o["fname"]) + " " + mapString(o["lname"]))
				}
			}
		}
		oldAddress := mapAt(o, "address")
		newAddress := mergeAddress(cloneBSONMap(oldAddress), a)
		if !reflect.DeepEqual(oldAddress, newAddress) {
			bciOwnersChanged = true
		}
		o["address"] = newAddress
		bciOwners[idx] = o
	}
	for i, o := range bciOwners {
		flag := mapString(o["temp_user_id_flag"])
		for _, removedFlag := range removed {
			if removedFlag != "" && removedFlag == flag && mapString(o["owner_status"]) != "inactive" {
				o["owner_status"] = "inactive"
				bciOwnersChanged = true
				bciOwners[i] = o
			}
		}
	}
	if len(set) > 0 {
		update := bson.M{"$set": set}
		if _, err := coll.UpdateOne(ctx, bson.M{"connect_id": accountID}, update); err != nil {
			return fmt.Errorf("mongo: patch business company fields: %w", err)
		}
	}
	if bciOwnersChanged {
		if _, err := coll.UpdateOne(ctx, bson.M{"connect_id": accountID}, bson.M{"$set": bson.M{"owners": bciOwners}}); err != nil {
			return fmt.Errorf("mongo: reconcile business company owners: %w", err)
		}
	}
	return nil
}

func mapAt(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, _ := m[key].(map[string]any)
	if v == nil {
		if b, ok := m[key].(bson.M); ok {
			v = map[string]any(b)
		}
	}
	return v
}
func valueMap(value any) map[string]any {
	if m, ok := value.(map[string]any); ok {
		return m
	}
	if m, ok := value.(bson.M); ok {
		return map[string]any(m)
	}
	return nil
}
func cloneBSONMap(value map[string]any) map[string]any {
	result := make(map[string]any, len(value))
	for key, item := range value {
		result[key] = item
	}
	return result
}
func arrayAt(v any) []any {
	switch a := v.(type) {
	case []any:
		return a
	case bson.A:
		return []any(a)
	}
	return nil
}
func boolAt(m map[string]any, key string) bool { v, _ := m[key].(bool); return v }
func stringAt(m map[string]any, keys ...string) string {
	var value any = m
	for _, k := range keys {
		nested, ok := value.(map[string]any)
		if !ok {
			if bm, bsonOK := value.(bson.M); bsonOK {
				nested = map[string]any(bm)
			} else {
				return ""
			}
		}
		value = nested[k]
	}
	s, _ := value.(string)
	return s
}
func firstAny(values ...any) any {
	for _, v := range values {
		if !emptyValue(v) {
			return v
		}
	}
	return nil
}
func emptyValue(v any) bool { return v == nil || v == "" }
func nonempty(v any) any {
	if v == nil {
		return ""
	}
	return v
}
func stripeDOB(p map[string]any) string {
	d := mapAt(p, "date_of_birth")
	if d == nil {
		return ""
	}
	return fmt.Sprintf("%04v-%02v-%02v", d["year"], d["month"], d["day"])
}
func percentString(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
func equivalentBackfill(a, b any, key string) bool {
	if emptyValue(a) && emptyValue(b) {
		return true
	}
	if key == "country" {
		left, right := canonicalBackfillCountry(a), canonicalBackfillCountry(b)
		if left == "" || right == "" {
			return true
		}
		return left == right
	}
	if key == "phone" || key == "phone_number" || key == "b_phone" || key == "support_phone" || key == "trading_phone" {
		return normalizeBackfillPhone(a) == normalizeBackfillPhone(b)
	}
	if key == "percentage" || key == "percent_ownership" {
		left, leftErr := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(a)), 64)
		right, rightErr := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(b)), 64)
		if leftErr == nil && rightErr == nil {
			return left == right
		}
	}
	if key == "dob" {
		return fmt.Sprint(a) == fmt.Sprint(b)
	}
	return strings.TrimSpace(fmt.Sprint(a)) == strings.TrimSpace(fmt.Sprint(b))
}
func canonicalBackfillCountry(value any) string {
	v := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
	switch v {
	case "gb", "gbr", "uk", "united kingdom", "826":
		return "GB"
	case "ie", "irl", "ireland", "372":
		return "IE"
	case "us", "usa", "united states", "840":
		return "US"
	}
	if len(v) == 2 {
		return strings.ToUpper(v)
	}
	return ""
}
func normalizeBackfillPhone(value any) string {
	digits := strings.Builder{}
	for _, r := range fmt.Sprint(value) {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	phone := digits.String()
	if strings.HasPrefix(phone, "0044") {
		return "0" + phone[4:]
	}
	if strings.HasPrefix(phone, "44") && len(phone) >= 11 {
		return "0" + phone[2:]
	}
	return phone
}
func mergeAddress(current, desired map[string]any) map[string]any {
	if current == nil {
		current = map[string]any{}
	}
	if desired == nil || (emptyValue(desired["line1"]) && emptyValue(desired["city"]) && emptyValue(desired["postal_code"])) {
		return current
	}
	for key, val := range map[string]any{"address_line_1": nonempty(desired["line1"]), "address_line_2": nonempty(desired["line2"]), "city": nonempty(desired["city"]), "state": nonempty(desired["state"]), "postcode": nonempty(desired["postal_code"])} {
		current[key] = val
	}
	if !emptyValue(desired["country"]) {
		current["country"] = desired["country"]
	}
	return current
}

func (r *AccountRepository) UpsertExternalBankAccount(ctx context.Context, accountID string, bank map[string]any) error {
	bankID, _ := bank["stripe_bank_account_id"].(string)
	if bankID == "" {
		return fmt.Errorf("mongo: Stripe bank account id is required")
	}
	if r.crypto != nil {
		for _, field := range []string{"bankSortCode", "bankAccountNumber", "account_holder_name"} {
			if value, ok := bank[field].(string); ok && value != "" {
				encrypted, err := r.crypto.EncryptIfPlaintext(value)
				if err != nil {
					return fmt.Errorf("mongo: encrypt %s: %w", field, err)
				}
				bank[field] = encrypted
			}
		}
	}
	coll := r.client.Collection(collStripeAccounts)
	var current struct {
		Banks []bson.M `bson:"stripe_bank_details"`
	}
	var account struct {
		RID string `bson:"rid"`
	}
	if err := coll.FindOne(ctx, bson.M{"_id": accountID}).Decode(&current); err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("mongo: read external bank accounts: %w", err)
	}
	if bank["rid"] == nil || bank["rid"] == "" {
		if err := coll.FindOne(ctx, bson.M{"_id": accountID}).Decode(&account); err == nil && account.RID != "" {
			bank["rid"] = account.RID
		}
	}
	merged := bson.M{}
	found := false
	for _, existing := range current.Banks {
		if existing["stripe_bank_account_id"] == bankID {
			for k, v := range existing {
				merged[k] = v
			}
			found = true
			break
		}
	}
	for k, v := range bank {
		merged[k] = v
	}
	if found {
		for i, existing := range current.Banks {
			if existing["stripe_bank_account_id"] == bankID {
				current.Banks[i] = merged
				break
			}
		}
	} else {
		if _, supplied := bank["dateAdded"]; !supplied {
			bank["dateAdded"] = time.Now().Format("2006-01-02 15:04:05")
			merged["dateAdded"] = bank["dateAdded"]
		}
		if isDefault, _ := bank["is_default"].(bool); isDefault {
			for _, existing := range current.Banks {
				existing["is_default"] = false
			}
		}
		current.Banks = append(current.Banks, merged)
	}
	_, err := coll.UpdateOne(ctx, bson.M{"_id": accountID}, bson.M{"$set": bson.M{"stripe_bank_details": current.Banks}})
	if err != nil {
		return fmt.Errorf("mongo: upsert external bank account: %w", err)
	}
	return nil
}

func (r *AccountRepository) DeleteExternalBankAccount(ctx context.Context, accountID, bankID string) error {
	res, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx, bson.M{"_id": accountID}, bson.M{"$pull": bson.M{"stripe_bank_details": bson.M{"stripe_bank_account_id": bankID}}})
	if err != nil {
		return fmt.Errorf("mongo: delete external bank account: %w", err)
	}
	if res.MatchedCount == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *AccountRepository) GetPostActivationContext(ctx context.Context, accountID string) (domain.PostActivationContext, error) {
	var account bson.M
	if err := r.client.Collection(collStripeAccounts).FindOne(ctx, bson.M{"_id": accountID}).Decode(&account); err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return domain.PostActivationContext{}, domain.ErrNotFound
		}
		return domain.PostActivationContext{}, fmt.Errorf("mongo: load post-activation account: %w", err)
	}
	result := domain.PostActivationContext{
		AccountID: accountID, RID: mapString(account["rid"]), OnboardingSource: mapString(account["onboarding_source"]),
		BusinessName: firstMapString(account, "business_name", "legal_business_name"),
	}
	result.Setup = normalizeBSONMap(account["post_activation_setup"])
	var company bson.M
	if err := r.client.Collection(collBusinessCompanyInfo).FindOne(ctx, bson.M{"connect_id": accountID}).Decode(&company); err == nil {
		owners, _ := company["owners"].(bson.A)
		for _, raw := range owners {
			owner, _ := raw.(bson.M)
			if owner == nil || owner["owner_status"] == "inactive" {
				continue
			}
			main, _ := owner["main_owner"].(string)
			mainBool, _ := owner["main_owner"].(bool)
			if main == "YES" || mainBool {
				result.MainOwnerUserID = mapString(owner["userId"])
				break
			}
		}
	}
	return result, nil
}

func (r *AccountRepository) SavePostActivationSetup(ctx context.Context, accountID string, setup map[string]any) error {
	res, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx, bson.M{"_id": accountID}, bson.M{"$set": bson.M{"post_activation_setup": setup}})
	if err != nil {
		return fmt.Errorf("mongo: save post-activation setup: %w", err)
	}
	if res.MatchedCount == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *AccountRepository) SaveTreasuryFinancialAccount(ctx context.Context, accountID, rid string, fa map[string]any, metadata map[string]string) error {
	id := mapString(fa["id"])
	if id == "" {
		return fmt.Errorf("mongo: financial account id is required")
	}
	status := mapString(fa["status"])
	financialAddressPending := status != "open"
	doc := bson.M{
		"id": id, "connectedAccountId": accountID, "rid": rid,
		"type": fa["type"], "status": fa["status"], "balance": fa["balance"],
		"account_balance": fa["balance"], "storage": fa["storage"], "country": fa["country"],
		"display_name": fa["display_name"], "metadata": metadata,
		"pending_financial_address_creation": financialAddressPending, "updatedAt": time.Now(),
	}
	_, err := r.client.Collection("treasury_connect_financial_accounts").UpdateOne(ctx, bson.M{"id": id, "connectedAccountId": accountID}, bson.M{"$set": doc, "$setOnInsert": bson.M{"createdAt": time.Now()}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("mongo: save Treasury financial account: %w", err)
	}
	return nil
}

func (r *AccountRepository) CreateTreasuryFinancialAddress(ctx context.Context, accountID, financialAccountID string, address map[string]any) error {
	id := mapString(address["id"])
	if id == "" {
		return fmt.Errorf("mongo: financial address id is required")
	}
	doc := bson.M{"id": id, "financialAccountId": financialAccountID, "connectedAccountId": accountID, "currency": address["currency"], "credentials": address["credentials"], "status": address["status"], "type": address["type"], "updatedAt": time.Now()}
	_, err := r.client.Collection("treasury_connect_financial_addresses").UpdateOne(ctx, bson.M{"id": id}, bson.M{"$set": doc, "$setOnInsert": bson.M{"createdAt": time.Now()}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("mongo: save Treasury financial address: %w", err)
	}
	return nil
}

func (r *AccountRepository) MarkTreasuryFinancialAddressPending(ctx context.Context, financialAccountID string, pending bool) error {
	_, err := r.client.Collection("treasury_connect_financial_accounts").UpdateOne(ctx, bson.M{"id": financialAccountID}, bson.M{"$set": bson.M{"pending_financial_address_creation": pending, "updatedAt": time.Now()}})
	if err != nil {
		return fmt.Errorf("mongo: update financial address pending flag: %w", err)
	}
	return nil
}

func (r *AccountRepository) FindTreasuryFinancialAddress(ctx context.Context, accountID, financialAccountID string) (map[string]any, error) {
	var address bson.M
	err := r.client.Collection("treasury_connect_financial_addresses").FindOne(ctx, bson.M{"connectedAccountId": accountID, "financialAccountId": financialAccountID}).Decode(&address)
	if err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("mongo: find Treasury financial address: %w", err)
	}
	return address, nil
}

func (r *AccountRepository) AddIssuingTeamMember(ctx context.Context, rid, accountID, userID string) error {
	if rid == "" || accountID == "" || userID == "" {
		return fmt.Errorf("mongo: rid, connected account and user are required for team membership")
	}
	_, err := r.client.Collection("treasury_connect_issuing_team_access").UpdateOne(ctx, bson.M{"rid": rid, "connected_account_id": accountID}, bson.M{"$addToSet": bson.M{"user_ids": userID}, "$setOnInsert": bson.M{"createdAt": time.Now()}, "$set": bson.M{"updatedAt": time.Now()}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("mongo: add issuing team member: %w", err)
	}
	return nil
}

func mapString(value any) string { text, _ := value.(string); return text }
func firstMapString(doc bson.M, keys ...string) string {
	for _, key := range keys {
		if value := mapString(doc[key]); value != "" {
			return value
		}
	}
	return ""
}

func normalizeBSONMap(value any) map[string]any {
	var source map[string]any
	switch typed := value.(type) {
	case bson.M:
		source = map[string]any(typed)
	case map[string]any:
		source = typed
	default:
		return make(map[string]any)
	}
	result := make(map[string]any, len(source))
	for key, item := range source {
		switch nested := item.(type) {
		case bson.M, map[string]any:
			result[key] = normalizeBSONMap(nested)
		case bson.A:
			list := make([]any, len(nested))
			for i, child := range nested {
				if _, ok := child.(bson.M); ok {
					list[i] = normalizeBSONMap(child)
				} else {
					list[i] = child
				}
			}
			result[key] = list
		default:
			result[key] = item
		}
	}
	return result
}
