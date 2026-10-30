package postgres

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/modules/stripe_account/infrastructure/postgres/sqlc"
	"GoBank/internal/shared/crypto"
)

func testMapper() *Mapper {
	return NewMapper(crypto.NewAES("test-passphrase"))
}

func sampleAccount() *domain.Account {
	return &domain.Account{
		AccountID:          "acct_123",
		ID:                 "acct_123",
		Rid:                "rid_1",
		UserID:             "user_1",
		WalletID:           "wallet_1",
		AccountType:        "company",
		BusinessType:       domain.BusinessTypeCompany,
		Mcc:                "5812",
		BusinessName:       "Acme",
		SupportEmail:       "owner@example.com",
		Country:            "GB",
		Status:             domain.StatusPending,
		Dob:                "1990-12-10",
		ConnectAccountType: "custom",
		OnboardingSource:   "stripe_connect",
		IP:                 "203.0.113.9",
		Date:               1792000000,
		CreatedDate:        "2026-10-14T12:00:00.000Z",
		UpdatedDate:        "2026-10-14T12:00:00.000Z",
		Name:               "Acme",
		Type:               "custom",
		FirstName:          "Ada",
		LastName:           "Lovelace",
		PersonalAddr:       domain.Address{Line1: "1 High Street", City: "London", PostalCode: "SW1A 1AA"},
		BusinessAddr:       domain.Address{Line1: "1 High Street", City: "London", PostalCode: "SW1A 1AA"},
		BusinessEmail:      "owner@example.com",
		BusinessPhone:      "+447123456789",
		BusinessProfileURL: "https://acme.test",
		ActivityLogs: []domain.ActivityLogEntry{
			{Action: "create_stripe_account", Status: domain.ActivityStatusSuccess, CreatedAt: time.Unix(0, 0).UTC()},
		},
	}
}

// accountRow converts the insert params back into a row, standing in for the
// round trip through the database.
func accountRow(p sqlc.InsertStripeAccountParams) sqlc.StripeAccount {
	return sqlc.StripeAccount{
		ID: p.ID, AccountID: p.AccountID, Rid: p.Rid, UserID: p.UserID, WalletID: p.WalletID,
		AccountType: p.AccountType, PayInterval: p.PayInterval, Mcc: p.Mcc,
		BusinessName: p.BusinessName, LegalBusinessName: p.LegalBusinessName,
		BusinessTaxID: p.BusinessTaxID, BusinessVatID: p.BusinessVatID,
		CompanyNumber: p.CompanyNumber, ShortDesc: p.ShortDesc, FullDesc: p.FullDesc,
		BusinessUrl: p.BusinessUrl, SupportEmail: p.SupportEmail, SupportPhone: p.SupportPhone,
		BusinessType: p.BusinessType, Country: p.Country, ConnectAccType: p.ConnectAccType,
		OnboardingSource: p.OnboardingSource, StatementDescriptor: p.StatementDescriptor,
		Status: p.Status, SecretKey: p.SecretKey, PublishKey: p.PublishKey, Dob: p.Dob,
		StripeData: p.StripeData, LegalEntity: p.LegalEntity,
		PostActivationSetup: p.PostActivationSetup, FormattedRequirements: p.FormattedRequirements,
		Ip: p.Ip, Date: p.Date, CreatedDate: p.CreatedDate, UpdatedDate: p.UpdatedDate,
		Name: p.Name, Type: p.Type, FirstName: p.FirstName, LastName: p.LastName,
		PAddress: p.PAddress, PCity: p.PCity, PPostcode: p.PPostcode, PState: p.PState,
		BAddress: p.BAddress, BCity: p.BCity, BPostcode: p.BPostcode, BState: p.BState,
		BEmail: p.BEmail, BPhone: p.BPhone, BUrl: p.BUrl,
		Deleted: p.Deleted, CharityAccount: p.CharityAccount, MultisellerAccount: p.MultisellerAccount,
		WebhookEventsLogs: p.WebhookEventsLogs, ConnectAccountPersons: p.ConnectAccountPersons,
		ActivityLogs: p.ActivityLogs,
		CreatedAt:    time.Unix(1, 0).UTC(), UpdatedAt: time.Unix(2, 0).UTC(),
	}
}

// TestAccountEncryptsSensitiveColumns: account_type and dob are both encrypted
// columns in the source schema, so neither may reach the driver as plaintext.
func TestAccountEncryptsSensitiveColumns(t *testing.T) {
	m := testMapper()

	params, err := m.AccountToParams(sampleAccount())
	if err != nil {
		t.Fatalf("AccountToParams: %v", err)
	}

	if params.AccountType.String == "company" {
		t.Error("account_type was written as plaintext")
	}
	if !crypto.IsCiphertext(params.AccountType.String) {
		t.Errorf("account_type = %q, want an AES envelope", params.AccountType.String)
	}
	if params.Dob.String == "1990-12-10" || !crypto.IsCiphertext(params.Dob.String) {
		t.Errorf("dob = %q, want an AES envelope", params.Dob.String)
	}

	// The legacy columns must all be carried onto the row.
	if params.Ip.String != "203.0.113.9" || params.Date.Int64 != 1792000000 {
		t.Errorf("ip/date = %q/%d", params.Ip.String, params.Date.Int64)
	}
	if params.FirstName.String != "Ada" || params.LastName.String != "Lovelace" {
		t.Errorf("name columns = %q/%q", params.FirstName.String, params.LastName.String)
	}
	if params.BAddress.String != "1 High Street" || params.BPostcode.String != "SW1A 1AA" {
		t.Errorf("business address = %q/%q", params.BAddress.String, params.BPostcode.String)
	}
	if params.PCity.String != "London" || params.BEmail.String != "owner@example.com" {
		t.Errorf("person/business contact = %q/%q", params.PCity.String, params.BEmail.String)
	}
	if params.BusinessType.String != "company" {
		t.Errorf("business_type = %q", params.BusinessType.String)
	}
	if params.Type.String != "custom" || params.Name.String != "Acme" {
		t.Errorf("type/name = %q/%q", params.Type.String, params.Name.String)
	}
	if !params.Deleted.Valid || params.Deleted.Bool {
		t.Error("deleted should be written as false, not NULL")
	}
	if string(params.CharityAccount) != "[]" || string(params.WebhookEventsLogs) != "[]" {
		t.Errorf("array columns = %q/%q, want []", params.CharityAccount, params.WebhookEventsLogs)
	}
	if !strings.Contains(string(params.ActivityLogs), "create_stripe_account") {
		t.Errorf("activity_logs = %s, want the seeded entry", params.ActivityLogs)
	}
}

// TestAccountFromRowDecrypts: reading back yields the values the application
// wrote, including the two encrypted columns.
func TestAccountFromRowDecrypts(t *testing.T) {
	m := testMapper()

	account := sampleAccount()
	params, err := m.AccountToParams(account)
	if err != nil {
		t.Fatalf("AccountToParams: %v", err)
	}

	read, err := m.AccountFromRow(accountRow(params))
	if err != nil {
		t.Fatalf("AccountFromRow: %v", err)
	}

	if read.AccountType != "company" {
		t.Errorf("AccountType = %q, want company", read.AccountType)
	}
	if read.Dob != "1990-12-10" {
		t.Errorf("Dob = %q, want 1990-12-10", read.Dob)
	}
	if read.IP != account.IP || read.Date != account.Date {
		t.Errorf("ip/date = %q/%d", read.IP, read.Date)
	}
	if read.BusinessEmail != account.BusinessEmail || read.PersonalAddr.PostalCode != "SW1A 1AA" {
		t.Errorf("contact/address round trip failed: %+v", read)
	}
	if len(read.ActivityLogs) != 1 || read.ActivityLogs[0].Action != "create_stripe_account" {
		t.Errorf("ActivityLogs = %+v", read.ActivityLogs)
	}
	if read.Status != domain.StatusPending {
		t.Errorf("Status = %q", read.Status)
	}
	// The repository adopted timestamps from the row.
	if !read.CreatedAt.Equal(time.Unix(1, 0).UTC()) {
		t.Errorf("CreatedAt = %v", read.CreatedAt)
	}
}

// TestAccountTypeIsNotDoubleEncrypted: a value that is already ciphertext is
// written back unchanged, so re-saving a row cannot wrap the column twice.
func TestAccountTypeIsNotDoubleEncrypted(t *testing.T) {
	m := testMapper()

	account := sampleAccount()
	first, err := m.AccountToParams(account)
	if err != nil {
		t.Fatalf("AccountToParams: %v", err)
	}

	account.AccountType = first.AccountType.String
	again, err := m.AccountToParams(account)
	if err != nil {
		t.Fatalf("AccountToParams (second): %v", err)
	}
	if again.AccountType.String != first.AccountType.String {
		t.Error("account_type was encrypted a second time on re-save")
	}

	read, err := m.AccountFromRow(accountRow(again))
	if err != nil {
		t.Fatalf("AccountFromRow: %v", err)
	}
	if read.AccountType != "company" {
		t.Errorf("AccountType = %q, want a single layer of encryption removed", read.AccountType)
	}
}

// TestBankDetailEncryptsSensitiveFields covers the three encrypted bank
// columns plus the read path.
func TestBankDetailEncryptsSensitiveFields(t *testing.T) {
	m := testMapper()

	detail := &domain.BankDetail{
		StripeAccountID:     "acct_123",
		Rid:                 "rid_1",
		UserID:              "user_1",
		SortCode:            "040075",
		AccountNumber:       "12345678",
		AccountHolderName:   "Ada Lovelace",
		AccCountry:          "GB",
		AccCurrency:         "",
		StripeBankAccountID: "ba_1",
		IsDefault:           true,
		DateAdded:           "2026-10-14T12:00:00.000Z",
		BankName:            "Monzo",
		Metadata:            map[string]string{"source": "create"},
	}

	params, err := m.BankDetailToInsertParams(detail)
	if err != nil {
		t.Fatalf("BankDetailToInsertParams: %v", err)
	}
	for name, value := range map[string]pgtype.Text{
		"sort code":      params.BankSortCode,
		"account number": params.BankAccountNumber,
		"holder name":    params.AccountHolderName,
	} {
		if value.String == "" || !crypto.IsCiphertext(value.String) {
			t.Errorf("%s = %q, want an AES envelope", name, value.String)
		}
	}
	if params.AccCurrency != "GBP" {
		t.Errorf("currency = %q, want the GBP default", params.AccCurrency)
	}

	row := sqlc.StripeBankDetail{
		ID: 7, StripeAccountID: params.StripeAccountID, Rid: params.Rid,
		BankSortCode: params.BankSortCode, BankAccountNumber: params.BankAccountNumber,
		AccountHolderName: params.AccountHolderName, UserID: params.UserID,
		AccCountry: params.AccCountry, AccCurrency: params.AccCurrency,
		StripeBankAccountID: params.StripeBankAccountID, IsDefault: params.IsDefault,
		DateAdded: params.DateAdded, Status: params.Status, Metadata: params.Metadata,
		AvailablePayoutMethods: params.AvailablePayoutMethods, BankName: params.BankName,
		CreatedAt: time.Unix(1, 0).UTC(), UpdatedAt: time.Unix(2, 0).UTC(),
	}

	read, err := m.BankDetailFromRow(row)
	if err != nil {
		t.Fatalf("BankDetailFromRow: %v", err)
	}
	if read.SortCode != "040075" || read.AccountNumber != "12345678" {
		t.Errorf("bank numbers = %q/%q, want plaintext", read.SortCode, read.AccountNumber)
	}
	if read.AccountHolderName != "Ada Lovelace" {
		t.Errorf("holder = %q", read.AccountHolderName)
	}
	if read.ID != 7 || !read.IsDefault || read.Metadata["source"] != "create" {
		t.Errorf("row fields lost: %+v", read)
	}
	if read.MaskedAccountNumber() != "****5678" {
		t.Errorf("masked = %q, want ****5678", read.MaskedAccountNumber())
	}
}
