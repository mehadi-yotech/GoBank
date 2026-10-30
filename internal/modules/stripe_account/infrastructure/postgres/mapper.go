package postgres

import (
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/modules/stripe_account/infrastructure/postgres/sqlc"
)

// Mapper converts between the sqlc row types and the domain model, handling the
// two mechanical details that are easy to get wrong: NULL/empty equivalence and
// field-level encryption, which stays inside the infrastructure layer.
type Mapper struct {
	crypto domain.CryptoPort
}

// NewMapper builds a mapper bound to the field cipher.
func NewMapper(c domain.CryptoPort) *Mapper {
	return &Mapper{crypto: c}
}

// textOrEmpty unwraps a nullable text column; NULL becomes "".
func textOrEmpty(t pgtype.Text) string {
	if !t.Valid || t.String == "" {
		return ""
	}
	return t.String
}

func text(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

func boolean(b bool) pgtype.Bool {
	return pgtype.Bool{Bool: b, Valid: true}
}

// jsonMap decodes a JSONB column, tolerating NULL and empty values.
func jsonMap(raw []byte) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// jsonBytes encodes a value for a JSONB column; nil becomes {} so the column's
// DEFAULT and NOT NULL expectations hold.
func jsonBytes(v any) []byte {
	if v == nil {
		return []byte("{}")
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return encoded
}

// jsonArray encodes a slice for a JSONB array column; nil becomes [] rather
// than {}, because these columns are arrays in the source document.
func jsonArray(v any) []byte {
	encoded, err := json.Marshal(v)
	if err != nil || len(encoded) == 0 || string(encoded) == "null" {
		return []byte("[]")
	}
	return encoded
}

// jsonStringSlice decodes a JSONB string-array column.
func jsonStringSlice(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// jsonActivityLogs decodes the activity_logs column.
func jsonActivityLogs(raw []byte) []domain.ActivityLogEntry {
	if len(raw) == 0 {
		return nil
	}
	var out []domain.ActivityLogEntry
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// --- Account ---

// AccountToParams builds an insert row from the domain aggregate. dob and
// account_type are encrypted here so the requirement cannot be forgotten at a
// call site: stripe_accounts.account_type is an encrypted column in the source
// schema, and leaving it in plaintext would break reads done elsewhere.
//
// Every column the schema exposes is written explicitly. The insert lists all
// 78 columns, so anything omitted lands as NULL — which is how the legacy-only
// settings (app_charge, tax flags) are deliberately left unset.
func (m *Mapper) AccountToParams(a *domain.Account) (sqlc.InsertStripeAccountParams, error) {
	dob := ""
	if m.crypto != nil {
		encrypted, err := m.crypto.Encrypt(a.Dob)
		if err != nil {
			return sqlc.InsertStripeAccountParams{}, fmt.Errorf("encrypt dob: %w", err)
		}
		dob = encrypted
	}

	var accountType pgtype.Text
	if a.AccountType == "" || m.crypto == nil {
		accountType = text(a.AccountType)
	} else {
		encrypted, err := m.crypto.EncryptIfPlaintext(a.AccountType)
		if err != nil {
			return sqlc.InsertStripeAccountParams{}, fmt.Errorf("encrypt account_type: %w", err)
		}
		accountType = text(encrypted)
	}

	return sqlc.InsertStripeAccountParams{
		ID:                    a.ID,
		AccountID:             a.AccountID,
		Rid:                   text(a.Rid),
		UserID:                text(a.UserID),
		WalletID:              text(a.WalletID),
		AccountType:           accountType,
		PayInterval:           text(a.PayInterval),
		Mcc:                   text(a.Mcc),
		BusinessName:          text(a.BusinessName),
		LegalBusinessName:     text(a.LegalBusinessName),
		BusinessTaxID:         text(a.BusinessTaxID),
		BusinessVatID:         text(a.BusinessVatID),
		CompanyNumber:         text(a.CompanyNumber),
		ShortDesc:             text(a.ShortDesc),
		FullDesc:              text(a.FullDesc),
		BusinessUrl:           text(a.BusinessURL),
		SupportEmail:          text(a.SupportEmail),
		SupportPhone:          text(a.SupportPhone),
		BusinessType:          text(string(a.BusinessType)),
		Country:               text(a.Country),
		ConnectAccType:        text(a.ConnectAccountType),
		OnboardingSource:      text(a.OnboardingSource),
		StatementDescriptor:   text(a.StatementDescriptor),
		Status:                text(string(a.Status)),
		SecretKey:             text(a.SecretKey),
		PublishKey:            text(a.PublishKey),
		Dob:                   text(dob),
		StripeData:            jsonBytes(a.StripeData),
		LegalEntity:           jsonBytes(a.LegalEntity),
		PostActivationSetup:   jsonBytes(a.PostActivationSetup),
		FormattedRequirements: jsonBytes(a.FormattedRequirements),

		// Flattened legacy columns.
		Ip:          text(a.IP),
		Date:        pgtype.Int8{Int64: a.Date, Valid: a.Date != 0},
		CreatedDate: text(a.CreatedDate),
		UpdatedDate: text(a.UpdatedDate),
		Name:        text(a.Name),
		Type:        text(a.Type),
		FirstName:   text(a.FirstName),
		LastName:    text(a.LastName),
		PAddress:    text(a.PersonalAddr.Line1),
		PCity:       text(a.PersonalAddr.City),
		PPostcode:   text(a.PersonalAddr.PostalCode),
		PState:      text(a.PersonalAddr.State),
		BAddress:    text(a.BusinessAddr.Line1),
		BCity:       text(a.BusinessAddr.City),
		BPostcode:   text(a.BusinessAddr.PostalCode),
		BState:      text(a.BusinessAddr.State),
		BEmail:      text(a.BusinessEmail),
		BPhone:      text(a.BusinessPhone),
		BUrl:        text(a.BusinessProfileURL),

		// Array columns: the source document always stored arrays, never null.
		Deleted:               boolean(false),
		CharityAccount:        []byte("[]"),
		MultisellerAccount:    []byte("[]"),
		WebhookEventsLogs:     []byte("[]"),
		ConnectAccountPersons: jsonArray(a.ConnectAccountPersons),
		ActivityLogs:          jsonArray(a.ActivityLogs),
	}, nil
}

// AccountFromRow hydrates the aggregate, decrypting sensitive fields. Child
// collections are loaded separately so callers can choose whether to pay for
// them.
func (m *Mapper) AccountFromRow(row sqlc.StripeAccount) (*domain.Account, error) {
	account := &domain.Account{
		ID:                row.ID,
		AccountID:         row.AccountID,
		Rid:               textOrEmpty(row.Rid),
		UserID:            textOrEmpty(row.UserID),
		WalletID:          textOrEmpty(row.WalletID),
		BusinessName:      textOrEmpty(row.BusinessName),
		LegalBusinessName: textOrEmpty(row.LegalBusinessName),
		BusinessTaxID:     textOrEmpty(row.BusinessTaxID),
		BusinessVatID:     textOrEmpty(row.BusinessVatID),
		CompanyNumber:     textOrEmpty(row.CompanyNumber),
		ShortDesc:         textOrEmpty(row.ShortDesc),
		FullDesc:          textOrEmpty(row.FullDesc),
		BusinessURL:       textOrEmpty(row.BusinessUrl),
		SupportEmail:      textOrEmpty(row.SupportEmail),
		SupportPhone:      textOrEmpty(row.SupportPhone),
		Mcc:               textOrEmpty(row.Mcc),
		Country:           textOrEmpty(row.Country),
		// Currency is not mapped: stripe_accounts has no currency column; it
		// lives on stripe_bank_details (acc_currency).
		BusinessType:          domain.BusinessType(textOrEmpty(row.BusinessType)),
		PayInterval:           textOrEmpty(row.PayInterval),
		StatementDescriptor:   textOrEmpty(row.StatementDescriptor),
		ConnectAccountType:    textOrEmpty(row.ConnectAccType),
		OnboardingSource:      textOrEmpty(row.OnboardingSource),
		Status:                domain.Status(textOrEmpty(row.Status)),
		SecretKey:             textOrEmpty(row.SecretKey),
		PublishKey:            textOrEmpty(row.PublishKey),
		StripeData:            jsonMap(row.StripeData),
		LegalEntity:           jsonMap(row.LegalEntity),
		PostActivationSetup:   jsonMap(row.PostActivationSetup),
		FormattedRequirements: jsonMap(row.FormattedRequirements),

		// Flattened legacy columns.
		IP:          textOrEmpty(row.Ip),
		Date:        row.Date.Int64,
		CreatedDate: textOrEmpty(row.CreatedDate),
		UpdatedDate: textOrEmpty(row.UpdatedDate),
		Name:        textOrEmpty(row.Name),
		Type:        textOrEmpty(row.Type),
		FirstName:   textOrEmpty(row.FirstName),
		LastName:    textOrEmpty(row.LastName),
		PersonalAddr: domain.Address{
			Line1:      textOrEmpty(row.PAddress),
			City:       textOrEmpty(row.PCity),
			PostalCode: textOrEmpty(row.PPostcode),
			State:      textOrEmpty(row.PState),
		},
		BusinessAddr: domain.Address{
			Line1:      textOrEmpty(row.BAddress),
			City:       textOrEmpty(row.BCity),
			PostalCode: textOrEmpty(row.BPostcode),
			State:      textOrEmpty(row.BState),
		},
		BusinessEmail:      textOrEmpty(row.BEmail),
		BusinessPhone:      textOrEmpty(row.BPhone),
		BusinessProfileURL: textOrEmpty(row.BUrl),

		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}

	// Decrypt dob, tolerating rows that predate encryption.
	if ciphertext := textOrEmpty(row.Dob); ciphertext != "" && m.crypto != nil {
		account.Dob = m.crypto.DecryptIfCiphertext(ciphertext)
	}
	// account_type is encrypted too; DecryptIfCiphertext passes any legacy
	// plaintext through unchanged.
	if ciphertext := textOrEmpty(row.AccountType); ciphertext != "" && m.crypto != nil {
		account.AccountType = m.crypto.DecryptIfCiphertext(ciphertext)
	}

	account.ConnectAccountPersons = ownersFromJSON(row.ConnectAccountPersons)
	account.ActivityLogs = jsonActivityLogs(row.ActivityLogs)

	return account, nil
}

// --- Owner ---

// OwnerToInsertParams builds an insert row, encrypting dob.
func (m *Mapper) OwnerToInsertParams(o *domain.Owner) (sqlc.InsertOwnerParams, error) {
	dob := ""
	if o.Dob != "" && m.crypto != nil {
		encrypted, err := m.crypto.Encrypt(o.Dob)
		if err != nil {
			return sqlc.InsertOwnerParams{}, fmt.Errorf("encrypt owner dob: %w", err)
		}
		dob = encrypted
	}

	address := addressToJSON(o.Address)
	relationship, err := json.Marshal(o.Relationship)
	if err != nil {
		return sqlc.InsertOwnerParams{}, fmt.Errorf("marshal relationship: %w", err)
	}

	return sqlc.InsertOwnerParams{
		StripeAccountID:      o.StripeAccountID,
		Fname:                text(o.FirstName),
		Lname:                text(o.LastName),
		Email:                text(o.Email),
		Phone:                text(o.Phone),
		Dob:                  text(dob),
		Address:              address,
		Percentage:           text(o.Percentage),
		IsMainOwner:          boolean(o.IsMainOwner),
		StripePersonID:       text(o.StripePersonID),
		SourceTempUserIDFlag: text(o.SourceTempUserIDFlag),
		Relationship:         relationship,
	}, nil
}

// OwnerFromRow hydrates an owner, decrypting dob.
func (m *Mapper) OwnerFromRow(row sqlc.StripeAccountOwner) (*domain.Owner, error) {
	owner := &domain.Owner{
		ID:                   row.ID,
		StripeAccountID:      row.StripeAccountID,
		FirstName:            textOrEmpty(row.Fname),
		LastName:             textOrEmpty(row.Lname),
		Email:                textOrEmpty(row.Email),
		Phone:                textOrEmpty(row.Phone),
		Percentage:           textOrEmpty(row.Percentage),
		IsMainOwner:          row.IsMainOwner.Bool,
		StripePersonID:       textOrEmpty(row.StripePersonID),
		SourceTempUserIDFlag: textOrEmpty(row.SourceTempUserIDFlag),
		Address:              addressFromJSON(row.Address),
		CreatedAt:            row.CreatedAt,
		UpdatedAt:            row.UpdatedAt,
	}

	if ciphertext := textOrEmpty(row.Dob); ciphertext != "" && m.crypto != nil {
		owner.Dob = m.crypto.DecryptIfCiphertext(ciphertext)
	}

	if len(row.Relationship) > 0 {
		var rel domain.Relationship
		if err := json.Unmarshal(row.Relationship, &rel); err == nil {
			owner.Relationship = rel
		}
	}

	return owner, nil
}

func addressToJSON(a domain.Address) []byte {
	encoded, err := json.Marshal(a)
	if err != nil {
		return []byte("{}")
	}
	return encoded
}

func addressFromJSON(raw []byte) domain.Address {
	if len(raw) == 0 {
		return domain.Address{}
	}
	var a domain.Address
	if err := json.Unmarshal(raw, &a); err != nil {
		return domain.Address{}
	}
	return a
}

func ownersFromJSON(raw []byte) []domain.Owner {
	if len(raw) == 0 {
		return nil
	}
	var out []domain.Owner
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// --- BankDetail ---

// BankDetailToInsertParams builds an insert row, encrypting the sort code,
// account number and holder name. That mirrors the field list the Node service
// passed to its encrypt helper.
func (m *Mapper) BankDetailToInsertParams(b *domain.BankDetail) (sqlc.InsertBankDetailParams, error) {
	encrypt := func(v string) (pgtype.Text, error) {
		if v == "" || m.crypto == nil {
			return text(v), nil
		}
		encrypted, err := m.crypto.EncryptIfPlaintext(v)
		if err != nil {
			return pgtype.Text{}, err
		}
		return text(encrypted), nil
	}

	sortCode, err := encrypt(b.SortCode)
	if err != nil {
		return sqlc.InsertBankDetailParams{}, fmt.Errorf("encrypt sort code: %w", err)
	}
	accountNumber, err := encrypt(b.AccountNumber)
	if err != nil {
		return sqlc.InsertBankDetailParams{}, fmt.Errorf("encrypt account number: %w", err)
	}
	holderName, err := encrypt(b.AccountHolderName)
	if err != nil {
		return sqlc.InsertBankDetailParams{}, fmt.Errorf("encrypt account holder name: %w", err)
	}

	currency := b.AccCurrency
	if currency == "" {
		currency = "GBP"
	}

	return sqlc.InsertBankDetailParams{
		StripeAccountID:        b.StripeAccountID,
		Rid:                    text(b.Rid),
		BankSortCode:           sortCode,
		BankAccountNumber:      accountNumber,
		AccountHolderName:      holderName,
		UserID:                 text(b.UserID),
		AccCountry:             b.AccCountry,
		AccCurrency:            currency,
		StripeBankAccountID:    text(b.StripeBankAccountID),
		IsDefault:              boolean(b.IsDefault),
		DateAdded:              text(b.DateAdded),
		Status:                 text(b.Status),
		Metadata:               jsonBytes(b.Metadata),
		AvailablePayoutMethods: jsonArray(b.AvailablePayoutMethods),
		BankName:               text(b.BankName),
	}, nil
}

// BankDetailFromRow hydrates a bank detail, decrypting sensitive fields.
func (m *Mapper) BankDetailFromRow(row sqlc.StripeBankDetail) (*domain.BankDetail, error) {
	detail := &domain.BankDetail{
		ID:                  row.ID,
		StripeAccountID:     row.StripeAccountID,
		Rid:                 textOrEmpty(row.Rid),
		UserID:              textOrEmpty(row.UserID),
		AccCountry:          row.AccCountry,
		AccCurrency:         row.AccCurrency,
		StripeBankAccountID: textOrEmpty(row.StripeBankAccountID),
		IsDefault:           row.IsDefault.Bool,
		DateAdded:           textOrEmpty(row.DateAdded),
		Status:              textOrEmpty(row.Status),
		BankName:            textOrEmpty(row.BankName),
		CreatedAt:           row.CreatedAt,
		UpdatedAt:           row.UpdatedAt,
	}

	if len(row.Metadata) > 0 {
		var metadata map[string]string
		if err := json.Unmarshal(row.Metadata, &metadata); err == nil {
			detail.Metadata = metadata
		}
	}
	detail.AvailablePayoutMethods = jsonStringSlice(row.AvailablePayoutMethods)

	if m.crypto != nil {
		// DecryptIfCiphertext passes plaintext through unchanged, which keeps
		// rows written before encryption was introduced readable.
		if v := textOrEmpty(row.BankSortCode); v != "" {
			detail.SortCode = m.crypto.DecryptIfCiphertext(v)
		}
		if v := textOrEmpty(row.BankAccountNumber); v != "" {
			detail.AccountNumber = m.crypto.DecryptIfCiphertext(v)
		}
		if v := textOrEmpty(row.AccountHolderName); v != "" {
			detail.AccountHolderName = m.crypto.DecryptIfCiphertext(v)
		}
	}

	return detail, nil
}
