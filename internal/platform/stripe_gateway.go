package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"GoBank/internal/modules/stripe_account/domain"
)

// accountIncludes selects what a read returns: requirements drive the
// onboarding UI, and the configuration blocks drive the capability state shown
// to merchants.
var accountIncludes = []string{
	"configuration.merchant",
	"configuration.recipient",
	"requirements",
	"configuration.card_creator",
	"configuration.storer",
}

// requestedCapability is Stripe's sentinel for "request this capability".
var requestedCapability = map[string]any{"requested": true}

// CreateAccount creates a v2 core account and returns its id. The
// configuration block declares merchant/recipient/storer capabilities; defaults
// declare currency, responsibilities and profile.
func (c *StripeClient) CreateAccount(ctx context.Context, cmd *domain.CreateAccountCommand, idempotencyKey string) (string, error) {
	company := cmd.CompanyDetails
	owner := cmd.MainOwner

	currency := strings.ToLower(company.Currency)
	if currency == "" {
		currency = "gbp"
	}
	mcc := company.Mcc
	if mcc == "" {
		mcc = "5812"
	}
	descriptor := company.StatementDescriptor
	if descriptor == "" {
		descriptor = "valt.one"
	}
	productDescription := company.ProductDescription
	if productDescription == "" {
		productDescription = "Physical Product"
	}
	// doing_business_as prefers the trading name; display_name and
	// registered_name prefer the legal name.
	doingBusinessAs := company.Name
	if doingBusinessAs == "" {
		doingBusinessAs = company.LegalBusinessName
	}
	registeredName := company.LegalBusinessName
	if registeredName == "" {
		registeredName = company.Name
	}

	entityType := cmd.BusinessType
	if entityType == "" {
		entityType = domain.BusinessTypeCompany
	}

	businessDetails := map[string]any{
		"registered_name": emptyToNil(registeredName),
		"address":         nullableAddress(company.Address),
		"phone":           emptyToNil(company.CompanyPhone),
		"structure":       businessStructure(entityType),
	}
	// Companies House registration number, when supplied.
	if company.CompanyNumber != "" {
		businessDetails["id_numbers"] = []map[string]any{
			{"type": "gb_crn", "value": company.CompanyNumber},
		}
	}
	if ar := company.AnnualRevenue; ar != nil {
		revenueCurrency := ar.Currency
		if revenueCurrency == "" {
			revenueCurrency = currency
		}
		fiscalYearEnd := ar.FiscalYearEnd
		if fiscalYearEnd == "" {
			fiscalYearEnd = fmt.Sprintf("%d-12-31", time.Now().Year()-1)
		}
		businessDetails["annual_revenue"] = map[string]any{
			"fiscal_year_end": fiscalYearEnd,
			"amount": map[string]any{
				"currency": revenueCurrency,
				"value":    ar.Amount,
			},
		}
	}
	if company.EstimatedWorkerCount > 0 {
		businessDetails["estimated_worker_count"] = company.EstimatedWorkerCount
	}

	// The terms-of-service attestation carries the declaration object; it is
	// part of the create call, before any persons exist.
	identity := map[string]any{
		"country":          strings.ToLower(company.Country),
		"entity_type":      string(entityType),
		"business_details": businessDetails,
	}
	if cmd.Declaration != nil {
		identity["attestations"] = map[string]any{
			"terms_of_service": map[string]any{
				"account": cmd.Declaration,
				"storer":  cmd.Declaration,
				"card_creator": map[string]any{
					"commercial": map[string]any{
						"account_holder": cmd.Declaration,
					},
				},
			},
		}
	}
	// An individual account embeds its owner directly; companies add owners as
	// Persons after creation.
	if entityType == domain.BusinessTypeIndividual {
		if individual := individualPayload(owner, company.Country); len(individual) > 0 {
			identity["individual"] = individual
		}
	}

	payload := map[string]any{
		"include": accountIncludes,
		"configuration": map[string]any{
			"merchant": map[string]any{
				"mcc": mcc,
				"statement_descriptor": map[string]any{
					"descriptor": descriptor,
				},
				"capabilities": map[string]any{
					"card_payments": requestedCapability,
				},
				"card_payments": map[string]any{
					"decline_on": map[string]any{
						"avs_failure": false,
						"cvc_failure": false,
					},
				},
				"support": map[string]any{
					"address": nullableAddress(company.Address),
					"email":   emptyToNil(owner.Email),
					"phone":   emptyToNil(company.CompanyPhone),
					"url":     emptyToNil(company.CompanyURL),
				},
			},
			"recipient": map[string]any{
				"capabilities": map[string]any{
					"stripe_balance": map[string]any{
						"stripe_transfers": requestedCapability,
					},
				},
			},
			"storer": map[string]any{
				"capabilities": map[string]any{
					// Fixed GBP holding currency.
					"holds_currencies":    map[string]any{"gbp": requestedCapability},
					"outbound_payments":   map[string]any{"bank_accounts": requestedCapability, "financial_accounts": requestedCapability},
					"outbound_transfers":  map[string]any{"bank_accounts": requestedCapability, "financial_accounts": requestedCapability},
					"financial_addresses": map[string]any{"bank_accounts": requestedCapability},
				},
			},
		},
		"defaults": map[string]any{
			"currency": currency,
			"responsibilities": map[string]any{
				"fees_collector":   "application",
				"losses_collector": "application",
			},
			"profile": map[string]any{
				"doing_business_as":   emptyToNil(doingBusinessAs),
				"business_url":        emptyToNil(company.CompanyURL),
				"product_description": productDescription,
			},
		},
		"contact_email": emptyToNil(owner.Email),
		"display_name":  emptyToNil(registeredName),
		"dashboard":     "none",
		"identity":      identity,
	}

	if len(cmd.Metadata) > 0 {
		payload["metadata"] = cmd.Metadata
	}

	headers := map[string]string{}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}

	var resp struct {
		ID string `json:"id"`
	}
	if err := c.doRequest(ctx, "CreateAccount", http.MethodPost,
		"/v2/core/accounts", payload, headers, &resp); err != nil {
		return "", err
	}
	if resp.ID == "" {
		return "", fmt.Errorf("platform: Stripe returned an account without an id")
	}
	return resp.ID, nil
}

// nullableAddress drops empty members so Stripe does not receive blank strings
// where it expects either a value or absence.
func nullableAddress(a domain.Address) map[string]any {
	out := map[string]any{}
	if a.Line1 != "" {
		out["line1"] = a.Line1
	}
	if a.Line2 != "" {
		out["line2"] = a.Line2
	}
	if a.City != "" {
		out["city"] = a.City
	}
	if a.State != "" {
		out["state"] = a.State
	}
	if a.PostalCode != "" {
		out["postal_code"] = a.PostalCode
	}
	if a.Country != "" {
		out["country"] = strings.ToLower(a.Country)
	}
	return out
}

func emptyToNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// businessStructure maps the entity type to Stripe's business structure.
func businessStructure(entityType domain.BusinessType) string {
	if entityType == domain.BusinessTypeCompany {
		return "private_corporation"
	}
	return "sole_proprietorship"
}

// individualPayload builds identity.individual for an individual account: the
// address country is forced to the account country and the roles are fixed.
// Individual accounts never get a Person.
func individualPayload(owner domain.Owner, accountCountry string) map[string]any {
	individual := map[string]any{
		"given_name": emptyToNil(owner.FirstName),
		"surname":    emptyToNil(owner.LastName),
		"email":      emptyToNil(owner.Email),
		"phone":      emptyToNil(owner.Phone),
		"relationship": map[string]any{
			"director":  true,
			"executive": true,
			"owner":     true,
			"title":     "CEO",
		},
	}
	if dob := dateOfBirth(owner.Dob); dob != nil {
		individual["date_of_birth"] = dob
	}
	address := map[string]any{}
	if owner.Address.Line1 != "" {
		address["line1"] = owner.Address.Line1
	}
	if owner.Address.Line2 != "" {
		address["line2"] = owner.Address.Line2
	}
	if owner.Address.City != "" {
		address["city"] = owner.Address.City
	}
	if owner.Address.PostalCode != "" {
		address["postal_code"] = owner.Address.PostalCode
	}
	if accountCountry != "" {
		address["country"] = strings.ToLower(accountCountry)
	}
	if len(address) > 0 {
		individual["address"] = address
	}
	return individual
}

// CreatePerson adds an owner to the account and returns the person id. Field
// names follow the v2 Persons API; the v1 names are rejected with
// invalid_fields.
func (c *StripeClient) CreatePerson(ctx context.Context, connectAccountID string, owner *domain.Owner) (string, error) {
	payload := map[string]any{
		"given_name":   emptyToNil(owner.FirstName),
		"surname":      emptyToNil(owner.LastName),
		"email":        emptyToNil(owner.Email),
		"phone":        emptyToNil(owner.Phone),
		"address":      nullableAddress(owner.Address),
		"relationship": relationshipPayload(owner.Relationship),
		"metadata":     map[string]any{"is_main_owner": boolString(owner.IsMainOwner)},
	}

	if dob := dateOfBirth(owner.Dob); dob != nil {
		payload["date_of_birth"] = dob
	}

	var resp struct {
		ID string `json:"id"`
	}
	path := fmt.Sprintf("/v2/core/accounts/%s/persons", connectAccountID)
	if err := c.doRequest(ctx, "CreatePerson", http.MethodPost, path, payload, nil, &resp); err != nil {
		return "", err
	}
	if resp.ID == "" {
		return "", fmt.Errorf("platform: Stripe returned a person without an id")
	}
	return resp.ID, nil
}

func relationshipPayload(r domain.Relationship) map[string]any {
	// Stripe expects the four role booleans explicitly, so they are always sent
	// (a non-main owner carries representative:false, executive:false).
	out := map[string]any{
		"director":       r.Director,
		"owner":          r.Owner,
		"representative": r.Representative,
		"executive":      r.Executive,
	}
	if r.Title != "" {
		out["title"] = r.Title
	}
	if r.PercentOwnership != "" {
		out["percent_ownership"] = string(r.PercentOwnership)
	}
	return out
}

func boolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// dateOfBirth converts a stored YYYY-MM-DD string into the v2 date_of_birth
// object, returning nil when empty or unparseable so the field is omitted.
func dateOfBirth(dob string) map[string]any {
	parts := strings.Split(strings.TrimSpace(dob), "-")
	if len(parts) != 3 {
		return nil
	}
	year, yearErr := strconv.Atoi(parts[0])
	month, monthErr := strconv.Atoi(parts[1])
	day, dayErr := strconv.Atoi(parts[2])
	if yearErr != nil || monthErr != nil || dayErr != nil {
		return nil
	}
	return map[string]any{"day": day, "month": month, "year": year}
}

// UpdateAccount applies the post-creation attestations. apiVersion may be
// empty, in which case the client's default version is used.
func (c *StripeClient) UpdateAccount(ctx context.Context, connectAccountID, apiVersion string, payload map[string]any) error {
	headers := map[string]string{}
	if apiVersion != "" {
		headers["Stripe-Version"] = apiVersion
	}

	path := fmt.Sprintf("/v2/core/accounts/%s", connectAccountID)
	return c.doRequest(ctx, "UpdateAccount", http.MethodPost, path, payload, headers, nil)
}

// CreateBankToken wraps bank details in a Stripe token.
//
// Tokens are used rather than sending raw bank data on the account, so the
// sensitive values travel only over the token endpoint.
func (c *StripeClient) CreateBankToken(ctx context.Context, country, currency, accountHolderName,
	accountHolderType, sortCode, accountNumber string) (string, error) {

	if currency == "" {
		currency = "gbp"
	}
	holderType := accountHolderType
	if holderType == "" {
		holderType = "individual"
	}

	// Stripe's bank_account token expects the country's field names: GB uses
	// sort_code, most others use routing_number. The account number is required
	// in every country, including GB.
	bankAccount := map[string]any{
		"country":             strings.ToLower(country),
		"currency":            strings.ToLower(currency),
		"account_holder_name": accountHolderName,
		"account_holder_type": holderType,
		"account_number":      accountNumber,
	}
	if strings.EqualFold(country, "GB") {
		bankAccount["sort_code"] = sortCode
	} else if sortCode != "" {
		bankAccount["routing_number"] = sortCode
	}

	payload := map[string]any{"bank_account": bankAccount}

	var resp struct {
		ID string `json:"id"`
	}
	if err := c.doRequest(ctx, "CreateBankToken", http.MethodPost,
		"/v1/tokens", payload, nil, &resp); err != nil {
		return "", err
	}
	if resp.ID == "" {
		return "", fmt.Errorf("platform: Stripe returned a token without an id")
	}
	return resp.ID, nil
}

// AttachExternalAccount links a bank token to the account.
//
// Metadata is only sent when the caller supplied some: Stripe treats an
// explicit empty object as "clear all metadata", which is not the same as
// leaving existing metadata untouched.
func (c *StripeClient) AttachExternalAccount(ctx context.Context, connectAccountID, bankTokenID string, metadata map[string]string) (string, error) {
	payload := map[string]any{"external_account": bankTokenID}
	if len(metadata) > 0 {
		payload["metadata"] = metadata
	}

	var resp struct {
		ID string `json:"id"`
	}
	path := fmt.Sprintf("/v1/accounts/%s/external_accounts", connectAccountID)
	if err := c.doRequest(ctx, "AttachExternalAccount", http.MethodPost,
		path, payload, nil, &resp); err != nil {
		return "", err
	}
	if resp.ID == "" {
		return "", fmt.Errorf("platform: Stripe returned an external account without an id")
	}
	return resp.ID, nil
}

// ConfigureManualPayouts switches the account to manual payouts.
//
// Payout settings moved to the Balance Settings API for Accounts v2, where the
// connected account is named in the Stripe-Account header instead of the path.
func (c *StripeClient) ConfigureManualPayouts(ctx context.Context, connectAccountID string) error {
	payload := map[string]any{
		"payments": map[string]any{
			"payouts": map[string]any{
				"schedule": map[string]any{"interval": "manual"},
			},
		},
	}
	headers := map[string]string{"Stripe-Account": connectAccountID}
	return c.doRequest(ctx, "ConfigureManualPayouts", http.MethodPost,
		"/v1/balance_settings", payload, headers, nil)
}

// EnableIssuingProgram requests the card_creator configuration on the account,
// which is what allows a connected account to create cards.
//
// The recipient configuration (stripe_balance.stripe_transfers) requested at
// creation time is a prerequisite, so only card_creator is sent here. The
// capability lands in `restricted` until Stripe's requirements are satisfied;
// that is expected and does not make the call a failure.
func (c *StripeClient) EnableIssuingProgram(ctx context.Context, connectAccountID string) error {
	payload := map[string]any{
		"configuration": map[string]any{
			"card_creator": map[string]any{
				"capabilities": map[string]any{
					"commercial": map[string]any{
						"stripe": map[string]any{
							"charge_card": requestedCapability,
						},
					},
				},
			},
		},
	}
	path := fmt.Sprintf("/v2/core/accounts/%s", connectAccountID)
	return c.doRequest(ctx, "EnableIssuingProgram", http.MethodPost, path, payload, nil, nil)
}

// Now reports the client clock, for callers building idempotency keys.
func (c *StripeClient) Now() time.Time { return time.Now() }

// UpdatePerson updates a person's documents or information on a connected account via v2 core API.
func (c *StripeClient) UpdatePerson(ctx context.Context, connectAccountID, personID, apiVersion string, payload map[string]any) error {
	headers := map[string]string{}
	if apiVersion != "" {
		headers["Stripe-Version"] = apiVersion
	}
	path := fmt.Sprintf("/v2/core/accounts/%s/persons/%s", connectAccountID, personID)
	return c.doRequest(ctx, "UpdatePerson", http.MethodPost, path, payload, headers, nil)
}

// RetrieveRelatedObject fetches the relative URL included in a Stripe v2 event.
func (c *StripeClient) RetrieveRelatedObject(ctx context.Context, relativeURL string) (map[string]any, error) {
	path := strings.TrimSpace(relativeURL)
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, fmt.Errorf("platform: invalid Stripe related-object URL")
	}
	var result map[string]any
	if err := c.doRequest(ctx, "RetrieveRelatedObject", http.MethodGet, path, nil, nil, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// RetrieveConnectAccount retrieves the current Stripe account snapshot used by
// account.updated and configuration/identity/requirements webhook events.
func (c *StripeClient) RetrieveConnectAccount(ctx context.Context, accountID string) (map[string]any, error) {
	path := fmt.Sprintf("/v2/core/accounts/%s?include=requirements&include=future_requirements&include=configuration.merchant&include=identity&include=defaults&include=configuration.card_creator&include=configuration.storer&include=configuration.recipient", accountID)
	var result map[string]any
	if err := c.doRequest(ctx, "RetrieveConnectAccount", http.MethodGet, path, nil, nil, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *StripeClient) RetrieveAllConnectPersons(ctx context.Context, accountID string) ([]map[string]any, error) {
	path := fmt.Sprintf("/v2/core/accounts/%s/persons?limit=20", accountID)
	persons := make([]map[string]any, 0)
	for page := 0; page < 5 && path != ""; page++ {
		result, err := c.RetrieveRelatedObject(ctx, path)
		if err != nil {
			return nil, fmt.Errorf("retrieve Stripe account persons: %w", err)
		}
		if rows, ok := result["data"].([]any); ok {
			for _, row := range rows {
				if person, ok := row.(map[string]any); ok {
					persons = append(persons, person)
				}
			}
		}
		next, _ := result["next_page_url"].(string)
		if next == "" {
			path = ""
		} else if strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") {
			path = next
		} else {
			return nil, fmt.Errorf("Stripe returned invalid persons page URL")
		}
	}
	return persons, nil
}

func (c *StripeClient) CreateTreasuryFinancialAccount(ctx context.Context, accountID, idempotencyKey string, payload map[string]any) (map[string]any, error) {
	headers := map[string]string{"Stripe-Context": accountID, "Stripe-Version": "2025-12-15.preview"}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}
	var result map[string]any
	if err := c.doRequest(ctx, "CreateTreasuryFinancialAccount", http.MethodPost, "/v2/money_management/financial_accounts", payload, headers, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *StripeClient) RetrieveTreasuryFinancialAccount(ctx context.Context, accountID, financialAccountID string) (map[string]any, error) {
	var result map[string]any
	if err := c.doRequest(ctx, "RetrieveTreasuryFinancialAccount", http.MethodGet, "/v2/money_management/financial_accounts/"+financialAccountID, nil, map[string]string{"Stripe-Version": "2025-12-15.preview", "Stripe-Context": accountID}, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *StripeClient) CreateTreasuryFinancialAddress(ctx context.Context, accountID string, payload map[string]any) (map[string]any, error) {
	var result map[string]any
	headers := map[string]string{"Stripe-Context": accountID, "Stripe-Version": "2025-12-15.preview"}
	if err := c.doRequest(ctx, "CreateTreasuryFinancialAddress", http.MethodPost, "/v2/money_management/financial_addresses", payload, headers, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// UploadFile uploads a document to the Stripe Files API using multipart/form-data.
func (c *StripeClient) UploadFile(ctx context.Context, purpose, fileName, contentType string, content []byte) (string, error) {
	if purpose == "" {
		purpose = "identity_document"
	}
	if fileName == "" {
		fileName = "document.jpg"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	uploadURL := "https://files.stripe.com/v1/files"
	if strings.Contains(c.baseURL, "127.0.0.1") || strings.Contains(c.baseURL, "localhost") {
		uploadURL = c.baseURL + "/v1/files"
	}

	var fileID string
	err := c.retryWithBackoff(ctx, "UploadFile", func() error {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)

		if err := writer.WriteField("purpose", purpose); err != nil {
			return fmt.Errorf("write purpose field: %w", err)
		}

		partHeader := make(textproto.MIMEHeader)
		partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, fileName))
		partHeader.Set("Content-Type", contentType)

		part, err := writer.CreatePart(partHeader)
		if err != nil {
			return fmt.Errorf("create form part: %w", err)
		}
		if _, err := part.Write(content); err != nil {
			return fmt.Errorf("write file content: %w", err)
		}
		if err := writer.Close(); err != nil {
			return fmt.Errorf("close multipart writer: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, &body)
		if err != nil {
			return fmt.Errorf("create file upload request: %w", err)
		}

		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("Accept", "application/json")

		resp, err := c.http.Do(req)
		if err != nil {
			return &StripeError{StatusCode: 0, Message: err.Error()}
		}
		defer resp.Body.Close()

		respBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("read response body: %w", err)
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return parseStripeError(resp, respBytes)
		}

		var fileResp struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(respBytes, &fileResp); err != nil {
			return fmt.Errorf("unmarshal file response: %w", err)
		}
		if fileResp.ID == "" {
			return fmt.Errorf("stripe file id was empty in response")
		}

		fileID = fileResp.ID
		return nil
	})

	if err != nil {
		return "", err
	}
	return fileID, nil
}
