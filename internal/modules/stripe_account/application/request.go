package application

import (
	"strconv"
	"strings"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/modules/stripe_account/domain/validation"
)

// CreateAccountRequest is the wire shape accepted by POST /stripe-account/create.
//
// Field names and optionality match the validator's schema, which is keyed off
// these exact names. Owners is named directors_data to keep the normalized
// validation paths identical.
type CreateAccountRequest struct {
	Rid       string `json:"rid"`
	Country   string `json:"country"`
	Currency  string `json:"currency"`
	Company   string `json:"company_type"`
	BusinessT string `json:"business_type"`

	BusinessName        string          `json:"business_name"`
	LegalBusinessName   string          `json:"company_legal_business_name"`
	CompanyNumber       string          `json:"company_number"`
	CompanyPhone        string          `json:"company_phone"`
	CompanyURL          string          `json:"company_url"`
	MCC                 string          `json:"mcc"`
	StatementDescriptor string          `json:"statement_descriptor"`
	ProductDescription  string          `json:"product_description"`
	CompanyVatID        string          `json:"company_vat_id"`
	CompanyTaxID        string          `json:"company_tax_id"`
	ShortDesc           string          `json:"short_desc"`
	FullDesc            string          `json:"full_desc"`
	SupportEmail        string          `json:"support_email"`
	CompanyAddress      *Address        `json:"company_address"`
	DirectorsData       []*OwnerRequest `json:"directors_data"`

	AnnualRevenue        *AnnualRevenueRequest `json:"annual_revenue"`
	EstimatedWorkerCount optionalInt           `json:"estimated_worker_count"`
	Metadata             map[string]any        `json:"metadata"`

	// WalletID links the account to the wallet row. It has no Stripe
	// counterpart; it is bookkeeping only.
	WalletID string `json:"wallet_id"`

	// Bank details are optional: most callers onboard first and attach a bank
	// later. `bank_details` is accepted as an alias for `stripe_bank_details`
	// because both spellings appear in migrated clients.
	StripeBankDetails *BankDetailsRequest `json:"stripe_bank_details"`
	BankDetails       *BankDetailsRequest `json:"bank_details"`
}

// BankDetailsRequest is the bank object accepted on create.
//
// The sort code and account number are spelled several ways across the
// migrated clients (snake_case, camelCase and the Mongo field names), so each
// spelling is bound and resolved by the accessors rather than rejecting a
// payload on a key rename.
type BankDetailsRequest struct {
	Country           string            `json:"country"`
	Currency          string            `json:"currency"`
	AccountHolderName string            `json:"account_holder_name"`
	AccountHolderType string            `json:"account_holder_type"`
	AccountNumber     string            `json:"account_number"`
	BankAccountNumber string            `json:"bank_account_number"`
	SortCode          string            `json:"sort_code"`
	BankSortCode      string            `json:"bank_sort_code"`
	RoutingNumber     string            `json:"routing_number"`
	IsDefault         bool              `json:"is_default"`
	BankName          string            `json:"bank_name"`
	Metadata          map[string]string `json:"metadata"`
}

// bankDetails returns whichever spelling the caller used, preferring
// stripe_bank_details when both are present.
func (r *CreateAccountRequest) bankDetails() *BankDetailsRequest {
	if r.StripeBankDetails != nil {
		return r.StripeBankDetails
	}
	return r.BankDetails
}

// accountNumber resolves the account number across its spellings.
func (b *BankDetailsRequest) accountNumber() string {
	if v := strings.TrimSpace(b.AccountNumber); v != "" {
		return v
	}
	return strings.TrimSpace(b.BankAccountNumber)
}

// sortCode resolves the sort/routing code across its spellings.
func (b *BankDetailsRequest) sortCode() string {
	for _, candidate := range []string{b.SortCode, b.BankSortCode, b.RoutingNumber} {
		if v := strings.TrimSpace(candidate); v != "" {
			return v
		}
	}
	return ""
}

// AnnualRevenueRequest is the annual_revenue object.
type AnnualRevenueRequest struct {
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
	FiscalYearEnd string `json:"fiscal_year_end"`
}

// optionalInt accepts a JSON number or numeric string. An absent value decodes
// to set=false so the field is omitted rather than sent as zero.
type optionalInt struct {
	Value int64
	Set   bool
}

// UnmarshalJSON implements json.Unmarshaler.
func (o *optionalInt) UnmarshalJSON(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	trimmed = strings.Trim(trimmed, `"`)
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		// A non-numeric worker count is ignored rather than failing the payload.
		return nil
	}
	o.Value = n
	o.Set = true
	return nil
}

// Address is the address object.
type Address struct {
	Line1      string `json:"address_line_1"`
	Line2      string `json:"address_line_2"`
	City       string `json:"city"`
	State      string `json:"state"`
	PostalCode string `json:"postcode"`
	Country    string `json:"country"`
}

// OwnerRequest mirrors one directors_data entry.
type OwnerRequest struct {
	FName          string               `json:"fname"`
	LName          string               `json:"lname"`
	Email          string               `json:"email"`
	PhoneNumber    string               `json:"phone_number"`
	Dob            string               `json:"dob"`
	Percentage     string               `json:"percentage"`
	MainOwner      bool                 `json:"main_owner"`
	TempUserIDFlag string               `json:"temp_user_id_flag"`
	SSNLastFour    string               `json:"ssn_last_4"`
	JobTitle       string               `json:"job_title"`
	Address        *Address             `json:"address"`
	Relationship   *RelationshipRequest `json:"relationship"`
}

// RelationshipRequest mirrors the nested relationship object.
type RelationshipRequest struct {
	Title            string `json:"title"`
	Director         bool   `json:"director"`
	Owner            bool   `json:"owner"`
	PercentOwnership string `json:"percent_ownership"`
	Representative   bool   `json:"representative"`
	Executive        bool   `json:"executive"`
}

// businessType resolves the account type: company_type, then business_type,
// defaulting to individual.
func (r *CreateAccountRequest) businessType() domain.BusinessType {
	switch {
	case strings.TrimSpace(r.Company) != "":
		return domain.BusinessType(strings.TrimSpace(r.Company))
	case strings.TrimSpace(r.BusinessT) != "":
		return domain.BusinessType(strings.TrimSpace(r.BusinessT))
	default:
		return domain.BusinessTypeIndividual
	}
}

// country resolves the account country, defaulting to GB.
func (r *CreateAccountRequest) country() string {
	if strings.TrimSpace(r.Country) != "" {
		return strings.TrimSpace(r.Country)
	}
	return "GB"
}

// ToValidationPayload renders the request into the map the validator expects,
// decoupling the validator from the JSON tag names.
func (r *CreateAccountRequest) ToValidationPayload() validation.Payload {
	payload := validation.Payload{
		"rid":                         r.Rid,
		"country":                     r.Country,
		"currency":                    r.Currency,
		"company_type":                string(r.businessType()),
		"business_name":               r.BusinessName,
		"company_legal_business_name": r.LegalBusinessName,
		"company_number":              r.CompanyNumber,
		"company_phone":               r.CompanyPhone,
		"company_url":                 r.CompanyURL,
		"mcc":                         r.MCC,
		"statement_descriptor":        r.StatementDescriptor,
		"product_description":         r.ProductDescription,
		"company_vat_id":              r.CompanyVatID,
	}

	if r.CompanyAddress != nil {
		payload["company_address"] = r.CompanyAddress.toPayload()
	}

	// A missing directors_data key is significant: the schema reports it as
	// required, whereas an empty array trips min_length.
	if r.DirectorsData != nil {
		directors := make([]any, 0, len(r.DirectorsData))
		for _, owner := range r.DirectorsData {
			if owner == nil {
				continue
			}
			directors = append(directors, owner.toPayload())
		}
		payload["directors_data"] = directors
	}

	return payload
}

// toPayload renders an address under the validator's key names.
func (a *Address) toPayload() validation.Payload {
	return validation.Payload{
		"address_line_1": a.Line1,
		"address_line_2": a.Line2,
		"city":           a.City,
		"state":          a.State,
		"postcode":       a.PostalCode,
		"country":        a.Country,
	}
}

// toDomain converts to the domain value.
func (a *Address) toDomain() domain.Address {
	if a == nil {
		return domain.Address{}
	}
	return domain.Address{
		Line1:      a.Line1,
		Line2:      a.Line2,
		City:       a.City,
		State:      a.State,
		PostalCode: a.PostalCode,
		Country:    a.Country,
	}
}

// toPayload renders an owner under the validator's key names.
func (o *OwnerRequest) toPayload() validation.Payload {
	payload := validation.Payload{
		"fname":             o.FName,
		"lname":             o.LName,
		"email":             o.Email,
		"phone_number":      o.PhoneNumber,
		"dob":               o.Dob,
		"percentage":        o.Percentage,
		"main_owner":        o.MainOwner,
		"temp_user_id_flag": o.TempUserIDFlag,
		"ssn_last_4":        o.SSNLastFour,
		"job_title":         o.JobTitle,
	}

	if addr := o.Address; addr != nil {
		payload["address"] = addr.toPayload()
	}

	if rel := o.Relationship; rel != nil {
		payload["relationship"] = validation.Payload{
			"title":             rel.Title,
			"director":          rel.Director,
			"owner":             rel.Owner,
			"percent_ownership": rel.PercentOwnership,
			"representative":    rel.Representative,
			"executive":         rel.Executive,
		}
	}

	return payload
}

// toDomain converts an owner request into the domain entity.
func (o *OwnerRequest) toDomain(main bool) domain.Owner {
	addr := o.Address

	owner := domain.Owner{
		FirstName:            o.FName,
		LastName:             o.LName,
		Email:                o.Email,
		Phone:                o.PhoneNumber,
		Dob:                  o.Dob,
		Percentage:           o.Percentage,
		IsMainOwner:          main,
		SourceTempUserIDFlag: o.TempUserIDFlag,
		Address:              addr.toDomain(),
	}

	if rel := o.Relationship; rel != nil {
		owner.Relationship = domain.Relationship{
			Title:            rel.Title,
			Director:         rel.Director,
			Owner:            rel.Owner,
			PercentOwnership: domain.PercentOwnership(rel.PercentOwnership),
			Representative:   rel.Representative,
			Executive:        rel.Executive,
		}
	}

	return owner
}

// Command assembles the domain command for the create use case.
func (r *CreateAccountRequest) Command(mainOwner *OwnerRequest, others []*OwnerRequest, rid, userID string, requestIP, userAgent string) *domain.CreateAccountCommand {
	details := domain.CompanyDetails{
		Name:                r.BusinessName,
		LegalBusinessName:   r.LegalBusinessName,
		BusinessTaxID:       r.CompanyTaxID,
		BusinessVatID:       r.CompanyVatID,
		CompanyNumber:       r.CompanyNumber,
		Mcc:                 r.MCC,
		Country:             r.country(),
		Currency:            r.Currency,
		StatementDescriptor: r.StatementDescriptor,
		ShortDesc:           r.ShortDesc,
		FullDesc:            r.FullDesc,
		ProductDescription:  r.ProductDescription,
		CompanyURL:          r.CompanyURL,
		CompanyPhone:        r.CompanyPhone,
		Address:             r.CompanyAddress.toDomain(),
		BusinessType:        r.businessType(),
	}
	if r.AnnualRevenue != nil {
		details.AnnualRevenue = &domain.AnnualRevenue{
			Amount:        r.AnnualRevenue.Amount,
			Currency:      r.AnnualRevenue.Currency,
			FiscalYearEnd: r.AnnualRevenue.FiscalYearEnd,
		}
	}
	if r.EstimatedWorkerCount.Set {
		details.EstimatedWorkerCount = r.EstimatedWorkerCount.Value
	}

	cmd := &domain.CreateAccountCommand{
		BusinessType:   r.businessType(),
		CompanyDetails: details,
		Metadata:       r.sanitizedMetadata(),
		RequestIP:      requestIP,
		UserAgent:      userAgent,
		Rid:            rid,
		UserID:         userID,
	}

	if mainOwner != nil {
		cmd.MainOwner = mainOwner.toDomain(true)
	}
	for _, other := range others {
		if other != nil {
			cmd.OtherOwners = append(cmd.OtherOwners, other.toDomain(false))
		}
	}

	return cmd
}

// sanitizedMetadata keeps only non-empty string values.
func (r *CreateAccountRequest) sanitizedMetadata() map[string]string {
	out := map[string]string{}
	for key, value := range r.Metadata {
		if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
			out[key] = s
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SelectMainOwner picks the owner flagged main_owner, falling back to the first
// entry.
func (r *CreateAccountRequest) SelectMainOwner() (*OwnerRequest, []*OwnerRequest) {
	if len(r.DirectorsData) == 0 {
		return nil, nil
	}

	mainIndex := -1
	for i, owner := range r.DirectorsData {
		if owner != nil && owner.MainOwner {
			mainIndex = i
			break
		}
	}
	if mainIndex == -1 {
		mainIndex = 0
	}

	others := make([]*OwnerRequest, 0, len(r.DirectorsData)-1)
	for i, owner := range r.DirectorsData {
		if i != mainIndex {
			others = append(others, owner)
		}
	}

	return r.DirectorsData[mainIndex], others
}
