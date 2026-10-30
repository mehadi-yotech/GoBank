package application

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"GoBank/internal/modules/stripe_account/domain"
)

// --- fakes -----------------------------------------------------------------

// fakeCrypto stands in for the CryptoJS-compatible cipher. It keeps the same
// shape the real one has: a base64 envelope that is obviously not plaintext, so
// the validator's "long value is ciphertext" guard still applies.
type fakeCrypto struct{}

func (fakeCrypto) Encrypt(v string) (string, error) {
	raw := append([]byte(strings.Repeat("\x00", 16)), []byte(v)...)
	return "ENC:" + base64.StdEncoding.EncodeToString(raw), nil
}

func (c fakeCrypto) Decrypt(v string) (string, error) {
	if !strings.HasPrefix(v, "ENC:") {
		return v, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v, "ENC:"))
	if err != nil {
		return "", err
	}
	return string(raw[16:]), nil
}

func (c fakeCrypto) DecryptIfCiphertext(v string) string {
	decrypted, err := c.Decrypt(v)
	if err != nil {
		return v
	}
	return decrypted
}

func (c fakeCrypto) EncryptIfPlaintext(v string) (string, error) {
	if strings.HasPrefix(v, "ENC:") {
		return v, nil
	}
	return c.Encrypt(v)
}

// fakeGateway records every outbound call in order.
type fakeGateway struct {
	calls []string

	payoutErr      error
	issuingErr     error
	attestationErr error
}

func (g *fakeGateway) record(call string) { g.calls = append(g.calls, call) }

func (g *fakeGateway) CreateAccount(context.Context, *domain.CreateAccountCommand, string) (string, error) {
	g.record("CreateAccount")
	return "acct_test", nil
}

func (g *fakeGateway) CreatePerson(_ context.Context, _ string, owner *domain.Owner) (string, error) {
	g.record("CreatePerson:" + owner.FullName())
	return "per_" + strings.ReplaceAll(owner.FullName(), " ", "_"), nil
}

func (g *fakeGateway) UpdateAccount(_ context.Context, _, _ string, payload map[string]any) error {
	g.record("UpdateAccount")
	if _, ok := payload["identity"]; ok {
		g.record("UpdateAccount:attestations")
	}
	return g.attestationErr
}

func (g *fakeGateway) CreateBankToken(_ context.Context, country, currency, _, _, sortCode, accountNumber string) (string, error) {
	g.record("CreateBankToken:" + strings.ToUpper(country) + "/" + strings.ToUpper(currency) +
		"/" + sortCode + "/" + accountNumber)
	return "tok_test", nil
}

func (g *fakeGateway) AttachExternalAccount(_ context.Context, connectAccountID, bankTokenID string, _ map[string]string) (string, error) {
	g.record("AttachExternalAccount:" + connectAccountID + ":" + bankTokenID)
	return "ba_test", nil
}

func (g *fakeGateway) ConfigureManualPayouts(context.Context, string) error {
	g.record("ConfigureManualPayouts")
	return g.payoutErr
}

func (g *fakeGateway) EnableIssuingProgram(context.Context, string) error {
	g.record("EnableIssuingProgram")
	return g.issuingErr
}

func (g *fakeGateway) UpdatePerson(context.Context, string, string, string, map[string]any) error {
	g.record("UpdatePerson")
	return nil
}

func (g *fakeGateway) UploadFile(context.Context, string, string, string, []byte) (string, error) {
	g.record("UploadFile")
	return "file_test", nil
}

// fakeRepo records what was written.
type fakeRepo struct {
	accounts []*domain.Account
	owners   []domain.Owner
	banks    []*domain.BankDetail
	activity []*domain.ActivityLogEntry
}

func (r *fakeRepo) Create(_ context.Context, account *domain.Account) error {
	r.accounts = append(r.accounts, account)
	return nil
}

func (r *fakeRepo) AddOwner(_ context.Context, owner *domain.Owner) error {
	r.owners = append(r.owners, *owner)
	return nil
}

func (r *fakeRepo) CreateBankDetail(_ context.Context, detail *domain.BankDetail) error {
	r.banks = append(r.banks, detail)
	return nil
}

func (r *fakeRepo) AppendActivityLog(_ context.Context, _ string, entry *domain.ActivityLogEntry) error {
	r.activity = append(r.activity, entry)
	return nil
}

func (r *fakeRepo) Ping(context.Context) error { return nil }

func (r *fakeRepo) FindAccountWithOwners(_ context.Context, accountID string) (*domain.Account, []domain.Owner, error) {
	for _, a := range r.accounts {
		if a.AccountID == accountID {
			return a, r.owners, nil
		}
	}
	return nil, nil, domain.ErrNotFound
}

// --- fixtures --------------------------------------------------------------

var fixedNow = time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)

func testService(g *fakeGateway, r *fakeRepo) *AccountService {
	return NewAccountService(ServiceConfig{
		AccountRepo: r,
		Stripe:      g,
		Crypto:      fakeCrypto{},
		Clock:       domain.ClockFunc(func() time.Time { return fixedNow }),
	})
}

func validCompanyRequest() *CreateAccountRequest {
	return &CreateAccountRequest{
		Rid:                 "rid_42",
		Country:             "GB",
		Currency:            "GBP",
		Company:             "company",
		BusinessName:        "Acme Trading",
		LegalBusinessName:   "Acme Trading Ltd",
		CompanyNumber:       "12345678",
		CompanyPhone:        "+447123456789",
		CompanyURL:          "https://acme.test",
		MCC:                 "5812",
		StatementDescriptor: "ACME STORE",
		ProductDescription:  "Physical goods",
		CompanyAddress: &Address{
			Line1:      "1 High Street",
			City:       "London",
			PostalCode: "SW1A 1AA",
			Country:    "GB",
		},
		DirectorsData: []*OwnerRequest{
			{
				FName:       "Ada",
				LName:       "Lovelace",
				Email:       "ada@example.com",
				PhoneNumber: "+447123456789",
				Dob:         "1990-12-10",
				Percentage:  "60",
				MainOwner:   true,
				Address: &Address{
					Line1:      "1 High Street",
					City:       "London",
					PostalCode: "SW1A 1AA",
					Country:    "GB",
				},
			},
			{
				FName:       "Grace",
				LName:       "Hopper",
				Email:       "grace@example.com",
				PhoneNumber: "+447123456788",
				Dob:         "1992-05-05",
				Percentage:  "40",
				Address: &Address{
					Line1:      "2 Low Street",
					City:       "Leeds",
					PostalCode: "LS1 1BA",
					Country:    "GB",
				},
			},
		},
	}
}

func testInput(req *CreateAccountRequest) CreateInput {
	return CreateInput{
		Request:   req,
		Rid:       req.Rid,
		UserID:    "user_1",
		RequestIP: "203.0.113.9",
		UserAgent: "test-agent",
	}
}

// --- tests -----------------------------------------------------------------

// TestCreate_FullFlow walks the whole step sequence: encrypted inbound fields
// are decrypted, Stripe is called in order, and the document is persisted with
// the legacy columns filled.
func TestCreate_FullFlow(t *testing.T) {
	g := &fakeGateway{}
	r := &fakeRepo{}
	svc := testService(g, r)

	req := validCompanyRequest()
	// The dashboard encrypts these on the way out; over 32 chars so the
	// validator treats them as ciphertext rather than a malformed date.
	encrypted, err := fakeCrypto{}.Encrypt("1990-12-10")
	if err != nil {
		t.Fatalf("encrypt fixture: %v", err)
	}
	req.DirectorsData[0].Dob = encrypted
	req.StripeBankDetails = &BankDetailsRequest{
		Country:           "GB",
		Currency:          "GBP",
		AccountHolderName: "Ada Lovelace",
		BankSortCode:      "040075",
		BankAccountNumber: "12345678",
		IsDefault:         true,
		BankName:          "Monzo",
	}
	req.WalletID = "wallet_9"

	result, err := svc.CreateConnectAccount(context.Background(), testInput(req))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if result.AccountID != "acct_test" {
		t.Errorf("AccountID = %q, want acct_test", result.AccountID)
	}
	if result.BankDetail == nil || result.BankDetail.StripeBankAccountID != "ba_test" {
		t.Errorf("BankDetail = %+v, want the attached external account", result.BankDetail)
	}
	if len(result.PersonIDs) != 2 {
		t.Errorf("PersonIDs = %v, want two", result.PersonIDs)
	}

	// Step order: account, persons, token, attach, attestations, config.
	wantPrefix := []string{
		"CreateAccount",
		"CreatePerson:Ada Lovelace",
		"CreatePerson:Grace Hopper",
		"CreateBankToken:GB/GBP/040075/12345678",
		"AttachExternalAccount:acct_test:tok_test",
		"UpdateAccount",
		"UpdateAccount:attestations",
		"ConfigureManualPayouts",
		"EnableIssuingProgram",
	}
	if len(g.calls) < len(wantPrefix) {
		t.Fatalf("gateway calls = %v, want at least %v", g.calls, wantPrefix)
	}
	for i, want := range wantPrefix {
		if g.calls[i] != want {
			t.Errorf("gateway call[%d] = %q, want %q", i, g.calls[i], want)
		}
	}

	// The account row carries the legacy columns the source document stored.
	if len(r.accounts) != 1 {
		t.Fatalf("account inserts = %d, want 1", len(r.accounts))
	}
	account := r.accounts[0]
	if account.Mcc != "5812" {
		t.Errorf("Mcc = %q, want the 5812 fallback", account.Mcc)
	}
	if account.SupportEmail != "ada@example.com" {
		t.Errorf("SupportEmail = %q, want the main owner fallback", account.SupportEmail)
	}
	if account.WalletID != "wallet_9" {
		t.Errorf("WalletID = %q, want wallet_9", account.WalletID)
	}
	if account.IP != "203.0.113.9" {
		t.Errorf("IP = %q, want the request IP", account.IP)
	}
	if account.Date != fixedNow.Unix() {
		t.Errorf("Date = %d, want %d", account.Date, fixedNow.Unix())
	}
	if account.CreatedDate != "2026-10-14T12:00:00.000Z" {
		t.Errorf("CreatedDate = %q", account.CreatedDate)
	}
	if account.Type != "custom" {
		t.Errorf("Type = %q, want custom", account.Type)
	}
	if account.FirstName != "Ada" || account.LastName != "Lovelace" {
		t.Errorf("name columns = %q %q", account.FirstName, account.LastName)
	}
	if account.PersonalAddr.City != "London" {
		t.Errorf("PersonalAddr = %+v", account.PersonalAddr)
	}
	if account.BusinessEmail != "ada@example.com" || account.BusinessPhone != "+447123456789" {
		t.Errorf("business contact = %q %q", account.BusinessEmail, account.BusinessPhone)
	}
	// create_stripe_account, add_owners, one per person, create_bank_account.
	if len(account.ActivityLogs) != 5 {
		t.Errorf("seeded activity entries = %d, want 5", len(account.ActivityLogs))
	}

	// Owners were stored plaintext: decryption happened in step 2, and the
	// repository re-encrypts on the way to the database.
	if len(r.owners) != 2 {
		t.Fatalf("owners persisted = %d, want 2", len(r.owners))
	}
	if r.owners[0].Dob != "1990-12-10" {
		t.Errorf("owner dob = %q, want decrypted 1990-12-10", r.owners[0].Dob)
	}
	if !r.owners[0].IsMainOwner || r.owners[1].IsMainOwner {
		t.Errorf("main owner flags wrong: %+v", r.owners)
	}
	if r.owners[0].StripePersonID == "" {
		t.Error("owner stripe person id was not recorded")
	}

	// The bank row references the account and the attached external account.
	if len(r.banks) != 1 {
		t.Fatalf("bank inserts = %d, want 1", len(r.banks))
	}
	bank := r.banks[0]
	if bank.AccountNumber != "12345678" || bank.SortCode != "040075" {
		t.Errorf("bank numbers = %q/%q, want decrypted values", bank.AccountNumber, bank.SortCode)
	}
	if bank.StripeAccountID != "acct_test" || bank.StripeBankAccountID != "ba_test" {
		t.Errorf("bank ids = %q/%q", bank.StripeAccountID, bank.StripeBankAccountID)
	}
	if !bank.IsDefault {
		t.Error("bank default flag not carried through")
	}
	if bank.AccCurrency != "GBP" {
		t.Errorf("currency = %q", bank.AccCurrency)
	}

	// Steps 9 and 10 append the attestation and both configuration outcomes.
	if len(r.activity) != 3 {
		t.Fatalf("activity appends = %d, want 3", len(r.activity))
	}
	if r.activity[0].Action != "submit_attestations" || r.activity[0].Status != domain.ActivityStatusSuccess {
		t.Errorf("attestation activity = %+v", r.activity[0])
	}
	if r.activity[1].Action != "config_manual_payouts" || r.activity[1].Status != domain.ActivityStatusSuccess {
		t.Errorf("first config activity = %+v", r.activity[1])
	}
	if r.activity[2].Action != "enable_issuing_program" || r.activity[2].Status != domain.ActivityStatusSuccess {
		t.Errorf("second config activity = %+v", r.activity[2])
	}
}

// TestCreate_WithoutBankSkipsTokenEndpoint covers the common path where no bank
// is supplied at create time.
func TestCreate_WithoutBankSkipsTokenEndpoint(t *testing.T) {
	g := &fakeGateway{}
	r := &fakeRepo{}

	result, err := testService(g, r).CreateConnectAccount(context.Background(), testInput(validCompanyRequest()))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if result.BankDetail != nil {
		t.Errorf("BankDetail = %+v, want nil", result.BankDetail)
	}
	for _, call := range g.calls {
		if strings.HasPrefix(call, "CreateBankToken") || strings.HasPrefix(call, "AttachExternalAccount") {
			t.Errorf("unexpected bank call %q without bank details", call)
		}
	}
	if len(r.banks) != 0 {
		t.Errorf("bank inserts = %d, want 0", len(r.banks))
	}
	// create_stripe_account, add_owners, one per person: no bank entry.
	if len(r.accounts[0].ActivityLogs) != 4 {
		t.Errorf("seeded activity entries = %d, want 4", len(r.accounts[0].ActivityLogs))
	}
}

// TestCreate_MalformedBankFailsBeforeSideEffects proves the bank guard runs in
// step 1: an unusable bank object must not strand a Stripe account.
func TestCreate_MalformedBankFailsBeforeSideEffects(t *testing.T) {
	g := &fakeGateway{}
	r := &fakeRepo{}

	req := validCompanyRequest()
	req.StripeBankDetails = &BankDetailsRequest{Country: "GB", AccountHolderName: "Ada"}

	_, err := testService(g, r).CreateConnectAccount(context.Background(), testInput(req))
	if err == nil {
		t.Fatal("Create succeeded, want a validation error")
	}
	if len(g.calls) != 0 {
		t.Errorf("gateway calls = %v, want none", g.calls)
	}
	if len(r.accounts) != 0 {
		t.Errorf("account inserts = %d, want 0", len(r.accounts))
	}
	if !strings.Contains(err.Error(), "account_number") {
		t.Errorf("error = %q, want it to name the missing field", err)
	}
}

// TestCreate_ConfigFailuresDoNotFailCreate: the account exists by step 8, so a
// rejected payout/issuing configuration is logged, not thrown away.
func TestCreate_ConfigFailuresDoNotFailCreate(t *testing.T) {
	g := &fakeGateway{
		payoutErr:  errors.New("stripe rejected balance settings"),
		issuingErr: errors.New("stripe rejected card_creator"),
	}
	r := &fakeRepo{}

	result, err := testService(g, r).CreateConnectAccount(context.Background(), testInput(validCompanyRequest()))
	if err != nil {
		t.Fatalf("Create failed on post-creation config: %v", err)
	}
	if result.AccountID != "acct_test" {
		t.Errorf("AccountID = %q", result.AccountID)
	}
	if len(r.activity) != 3 {
		t.Fatalf("activity appends = %d, want 3", len(r.activity))
	}
	// The attestation step succeeded; only the two config steps failed.
	if r.activity[0].Action != "submit_attestations" || r.activity[0].Status != domain.ActivityStatusSuccess {
		t.Errorf("attestation activity = %+v", r.activity[0])
	}
	for _, entry := range r.activity[1:] {
		if entry.Status != domain.ActivityStatusFailed {
			t.Errorf("activity %q status = %q, want failed", entry.Action, entry.Status)
		}
		if entry.Message == "" {
			t.Errorf("activity %q carries no failure message", entry.Action)
		}
	}
}

// TestCreate_AttestationFailureDoesNotFailCreate: by step 9 the account and its
// rows exist, so a rejected attestation must be recorded, not returned — a
// failure here would invite a retry that provisions a duplicate account.
func TestCreate_AttestationFailureDoesNotFailCreate(t *testing.T) {
	g := &fakeGateway{attestationErr: errors.New("stripe rejected attestations")}
	r := &fakeRepo{}

	result, err := testService(g, r).CreateConnectAccount(context.Background(), testInput(validCompanyRequest()))
	if err != nil {
		t.Fatalf("Create failed on attestation: %v", err)
	}
	if result.AccountID != "acct_test" {
		t.Errorf("AccountID = %q", result.AccountID)
	}
	if len(r.activity) != 3 {
		t.Fatalf("activity appends = %d, want 3", len(r.activity))
	}
	if r.activity[0].Action != "submit_attestations" || r.activity[0].Status != domain.ActivityStatusFailed {
		t.Errorf("attestation activity = %+v, want a failed entry", r.activity[0])
	}
	if r.activity[0].Message == "" {
		t.Error("failed attestation entry carries no message")
	}
	// The config steps still ran after the attestation failure.
	if r.activity[1].Action != "config_manual_payouts" || r.activity[2].Action != "enable_issuing_program" {
		t.Errorf("config steps did not run after attestation: %+v", r.activity)
	}
}

// TestCreate_RejectsInvalidPayload: validation runs first, so nothing at all
// happens for a payload the schema refuses.
func TestCreate_RejectsInvalidPayload(t *testing.T) {
	g := &fakeGateway{}
	r := &fakeRepo{}

	req := validCompanyRequest()
	req.CompanyNumber = "" // required for companies

	_, err := testService(g, r).CreateConnectAccount(context.Background(), testInput(req))
	if err == nil {
		t.Fatal("Create succeeded, want a validation error")
	}
	if len(g.calls) != 0 || len(r.accounts) != 0 {
		t.Errorf("side effects before validation: calls=%v rows=%d", g.calls, len(r.accounts))
	}
}
