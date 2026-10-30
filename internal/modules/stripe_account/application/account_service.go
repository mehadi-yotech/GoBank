package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/modules/stripe_account/domain/validation"
	apperr "GoBank/internal/shared/errors"
)

// AccountService orchestrates the Stripe Connect account use cases: validate,
// provision the account, add each person, then push the post-creation
// attestations. It holds no I/O concerns of its own.
type AccountService struct {
	repo   domain.AccountRepository
	stripe domain.StripeGateway
	crypto domain.CryptoPort
	clock  domain.Clock
	log    Logger
}

// Logger is the minimal logging surface the service needs, avoiding a coupling to slog
type Logger interface {
	Info(msg string, args ...any)
	Error(msg string, args ...any)
}

// ServiceConfig wires the dependencies.
type ServiceConfig struct {
	AccountRepo domain.AccountRepository
	Stripe      domain.StripeGateway
	Crypto      domain.CryptoPort
	Clock       domain.Clock
	Logger      Logger
}

// NewAccountService builds the service, defaulting the clock and logger so callers do not have to supply them.
func NewAccountService(cfg ServiceConfig) *AccountService {
	clock := cfg.Clock
	if clock == nil {
		clock = domain.ClockFunc(time.Now)
	}
	logger := cfg.Logger
	if logger == nil {
		logger = discardLogger{}
	}

	return &AccountService{
		repo:   cfg.AccountRepo,
		stripe: cfg.Stripe,
		crypto: cfg.Crypto,
		clock:  clock,
		log:    logger,
	}
}

type discardLogger struct{}

func (discardLogger) Info(string, ...any)  {}
func (discardLogger) Error(string, ...any) {}

// CreateInput carries everything the create use case needs beyond the request body
type CreateInput struct {
	Request   *CreateAccountRequest
	Rid       string
	UserID    string
	RequestIP string
	UserAgent string
}

// Create provisions a connected account.
//
// The use case runs as ten explicit steps, in the same order the legacy JS
// implementation performed them, so each stage can be read and replaced on its
// own. Stripe is called before anything is written locally: a failure part way
// through leaves no half-written row, only an unreferenced Stripe account.
//
//	Step 1  validateRequest     reject an invalid payload before any side effect
//	Step 2  decryptInboundFields  clients send sensitive fields encrypted
//	Step 3  normalizePayload    rid, owners, declaration, metadata
//	Step 4  createStripeAccount v2 core account
//	Step 5  addOwnersAsPersons  companies get one Person per owner
//	Step 6  createBankAccount   token + external account, optional
//	Step 7  buildAccountDocument the document as the legacy service saved it
//	Step 8  persistDocument     account, then owners, then bank details
//	Step 9  submitAttestations  directorship/ownership declarations (best effort)
//	Step 10 configureAccount    manual payouts + issuing program
func (s *AccountService) CreateConnectAccount(ctx context.Context, in CreateInput) (*domain.CreateAccountResult, error) {
	// Step 1: validate ----------------------------------------------------
	if in.Request == nil {
		return nil, apperr.Validation("request body is required", nil)
	}
	result := validation.Validate(in.Request.ToValidationPayload(), s.clock.Now())
	if !result.Valid {
		return nil, &ValidationError{Result: result}
	}
	if err := validateBankDetails(in.Request.bankDetails()); err != nil {
		return nil, err
	}

	rid := in.Rid
	if rid == "" {
		rid = in.Request.Rid
	}

	// Step 2: decrypt inbound ---------------------------------------------
	// The dashboard encrypts dob and the bank numbers before they leave the
	// browser. Everything downstream — validation values, the Stripe payload,
	// the rows written in step 8 — works on plaintext from here on; encryption
	// at rest is the repository's job.
	s.decryptInboundFields(in.Request)

	// Step 3: normalize ---------------------------------------------------
	// The millisecond component is part of the key, so a client retry almost
	// always yields a different key and creates a second account; only a replay
	// within the same millisecond is deduplicated. Suppressing duplicates would
	// be a deliberate contract change, so it is not done here.
	idempotencyKey := fmt.Sprintf("create_acct_%s__%d", rid, s.clock.Now().UnixMilli())

	mainOwner, others := in.Request.SelectMainOwner()
	cmd := in.Request.Command(mainOwner, others, rid, in.UserID, in.RequestIP, in.UserAgent)
	cmd.IdempotencyKey = idempotencyKey
	// Built once and reused for the create-time ToS and the post-person
	// ownership attestations.
	cmd.Declaration = s.buildDeclaration(cmd)
	cmd.Metadata = mergeMetadata(cmd.Metadata, rid, in.UserID)

	// Step 4: create the Stripe account -----------------------------------
	connectAccountID, err := s.stripe.CreateAccount(ctx, cmd, idempotencyKey)
	if err != nil {
		// A conflict usually means the client retried; the handler maps it to 409.
		if s.isIdempotencyConflict(err) {
			return nil, apperr.Conflict("account already exists for this request")
		}
		return nil, err
	}

	// Step 5: add the owners as Persons -----------------------------------
	owners, personIDs, personLogs := s.addOwnersAsPersons(ctx, connectAccountID, cmd, mainOwner != nil)

	// Step 6: bank account ------------------------------------------------
	bank, err := s.createBankAccount(ctx, connectAccountID, rid, in, cmd)
	if err != nil {
		return nil, err
	}

	// Step 7: build the document ------------------------------------------
	account := s.buildAccountDocument(in, cmd, connectAccountID, owners, bank, personLogs)

	// Step 8: persist ------------------------------------------------------
	if err := s.persistDocument(ctx, account, owners, bank); err != nil {
		return nil, err
	}

	// Step 9: attestations --------------------------------------------------
	// Attestations are submitted only for a company that has persons on the
	// account; an individual's declarations were sent during creation.
	//
	// Like step 10, this is best effort: the account and its rows already
	// exist, so an attestation rejection is recorded in the activity log
	// rather than surfaced as a failed create. Returning an error here would
	// invite a client retry that provisions a second account.
	isCompany := cmd.BusinessType == domain.BusinessTypeCompany
	if isCompany && len(personIDs) > 0 {
		s.runConfigStep(ctx, connectAccountID, in, "submit_attestations", "attestations",
			func(ctx context.Context, id string) error {
				return s.stripe.UpdateAccount(ctx, id, "", s.buildAttestationsPayload(cmd))
			})
	}

	// Step 10: post-creation configuration ----------------------------------
	// Best effort: the account and every row already exist, so a Stripe
	// rejection here is recorded in the activity log rather than thrown away
	// as a failed request.
	s.configureAccount(ctx, connectAccountID, in)

	s.log.Info("stripe account created",
		"rid", rid,
		"account_id", connectAccountID,
		"business_type", cmd.BusinessType,
	)

	out := &domain.CreateAccountResult{
		AccountID:  connectAccountID,
		Account:    account,
		PersonIDs:  personIDs,
		BankDetail: bank,
	}
	return out, nil
}

// decryptInboundFields reverses the encryption the dashboard applied on the way
// out. DecryptIfCiphertext passes plaintext through, so payloads from clients
// that never encrypt keep working.
func (s *AccountService) decryptInboundFields(req *CreateAccountRequest) {
	if s.crypto == nil {
		return
	}

	for _, owner := range req.DirectorsData {
		if owner == nil {
			continue
		}
		owner.Dob = s.crypto.DecryptIfCiphertext(owner.Dob)
	}

	// Every spelling is decoded, not just the resolved one, so the accessors
	// see plaintext whichever key the client used.
	if bank := req.bankDetails(); bank != nil {
		bank.AccountNumber = s.crypto.DecryptIfCiphertext(bank.AccountNumber)
		bank.BankAccountNumber = s.crypto.DecryptIfCiphertext(bank.BankAccountNumber)
		bank.SortCode = s.crypto.DecryptIfCiphertext(bank.SortCode)
		bank.BankSortCode = s.crypto.DecryptIfCiphertext(bank.BankSortCode)
		bank.RoutingNumber = s.crypto.DecryptIfCiphertext(bank.RoutingNumber)
		bank.AccountHolderName = s.crypto.DecryptIfCiphertext(bank.AccountHolderName)
	}
}

// addOwnersAsPersons registers each owner on the Stripe account and returns the
// owner list, the Person ids that were created, and one activity-log entry per
// attempted person so the document records who was pushed to Stripe.
//
// Stripe Persons exist only for companies: an individual's owner is embedded in
// identity.individual during creation. A Person failure is logged and skipped
// rather than aborting the account — the owner row is still persisted.
func (s *AccountService) addOwnersAsPersons(ctx context.Context, connectAccountID string,
	cmd *domain.CreateAccountCommand, hasMain bool) ([]domain.Owner, []string, []domain.ActivityLogEntry) {

	owners := ownerList(hasMain, cmd)
	personIDs := make([]string, 0, len(owners))
	logs := make([]domain.ActivityLogEntry, 0, len(owners))
	isCompany := cmd.BusinessType == domain.BusinessTypeCompany

	for i := range owners {
		owner := owners[i]
		owner.StripeAccountID = connectAccountID
		owner.IsMainOwner = i == 0
		// Roles are synthesised: the main owner is the sole representative,
		// executive and CEO.
		owner.Relationship = synthesizedRelationship(owner.IsMainOwner, owner.Percentage)

		if isCompany {
			personID, err := s.stripe.CreatePerson(ctx, connectAccountID, &owner)
			if err != nil {
				s.log.Error("stripe person creation failed",
					"account_id", connectAccountID,
					"owner", owner.FullName(),
					"error", err.Error(),
				)
				logs = append(logs, s.personActivity(cmd, owner, "", err))
			} else {
				owner.StripePersonID = personID
				personIDs = append(personIDs, personID)
				logs = append(logs, s.personActivity(cmd, owner, personID, nil))
			}
		}

		owners[i] = owner
	}
	return owners, personIDs, logs
}

// personActivity renders the per-person log entry: a success carries the Person
// id, a failure carries the upstream message.
func (s *AccountService) personActivity(cmd *domain.CreateAccountCommand, owner domain.Owner,
	personID string, cause error) domain.ActivityLogEntry {

	role := "director"
	if owner.IsMainOwner {
		role = "main owner"
	}
	entry := domain.ActivityLogEntry{
		Action:    fmt.Sprintf("Person created: %s (%s)", owner.FullName(), role),
		Status:    domain.ActivityStatusSuccess,
		ActorID:   cmd.UserID,
		Rid:       cmd.Rid,
		IP:        cmd.RequestIP,
		UserAgent: cmd.UserAgent,
		CreatedAt: s.clock.Now(),
		Details: map[string]any{
			"person_id":  personID,
			"is_main":    owner.IsMainOwner,
			"percentage": owner.Percentage,
		},
	}
	if cause != nil {
		entry.Action = fmt.Sprintf("Person creation failed: %s", owner.FullName())
		entry.Status = domain.ActivityStatusFailed
		entry.Message = cause.Error()
		entry.Details = map[string]any{"is_main": owner.IsMainOwner}
	}
	return entry
}

// createBankAccount attaches a bank account to the new account and returns the
// row to persist. It returns nil when the request carried no bank details.
//
// The raw account numbers reach Stripe only through a one-use token, so the
// plaintext exists in this process and at the token endpoint, never on the
// account object itself.
func (s *AccountService) createBankAccount(ctx context.Context, connectAccountID, rid string,
	in CreateInput, cmd *domain.CreateAccountCommand) (*domain.BankDetail, error) {

	bankReq := in.Request.bankDetails()
	if bankReq == nil {
		return nil, nil
	}

	sortCode := bankReq.sortCode()
	accountNumber := bankReq.accountNumber()
	country := firstNonEmpty(strings.TrimSpace(bankReq.Country), cmd.CompanyDetails.Country)
	currency := firstNonEmpty(strings.TrimSpace(bankReq.Currency), cmd.CompanyDetails.Currency, "GBP")
	holderType := firstNonEmpty(strings.TrimSpace(bankReq.AccountHolderType), "individual")

	bankTokenID, err := s.stripe.CreateBankToken(ctx, country, currency,
		bankReq.AccountHolderName, holderType, sortCode, accountNumber)
	if err != nil {
		return nil, err
	}

	externalAccountID, err := s.stripe.AttachExternalAccount(ctx, connectAccountID, bankTokenID, bankReq.Metadata)
	if err != nil {
		return nil, err
	}

	return &domain.BankDetail{
		StripeAccountID:     connectAccountID,
		Rid:                 rid,
		UserID:              in.UserID,
		SortCode:            sortCode,
		AccountNumber:       accountNumber,
		AccountHolderName:   bankReq.AccountHolderName,
		AccCountry:          strings.ToUpper(country),
		AccCurrency:         strings.ToUpper(currency),
		StripeBankAccountID: externalAccountID,
		IsDefault:           bankReq.IsDefault,
		DateAdded:           s.nowISO(),
		Metadata:            bankReq.Metadata,
		BankName:            bankReq.BankName,
	}, nil
}

// buildAccountDocument assembles the document the legacy service saved: every
// column the schema carries is set here, in one place, instead of being left
// for the mapper to guess at.
//
// Nothing is encrypted in this function. dob and account_type are encrypted by
// the repository on the way to the database, which keeps a single owner for the
// at-rest cipher.
func (s *AccountService) buildAccountDocument(in CreateInput, cmd *domain.CreateAccountCommand,
	connectAccountID string, owners []domain.Owner, bank *domain.BankDetail,
	personLogs []domain.ActivityLogEntry) *domain.Account {

	now := s.clock.Now()
	main := cmd.MainOwner
	company := cmd.CompanyDetails

	account := &domain.Account{
		// The primary key `id` is the Stripe account id, so it must be set
		// before the insert or every row collides on "".
		ID:                  connectAccountID,
		AccountID:           connectAccountID,
		Rid:                 cmd.Rid,
		UserID:              cmd.UserID,
		WalletID:            in.Request.WalletID,
		AccountType:         string(cmd.BusinessType),
		BusinessType:        cmd.BusinessType,
		BusinessName:        company.Name,
		LegalBusinessName:   company.LegalBusinessName,
		BusinessTaxID:       company.BusinessTaxID,
		BusinessVatID:       company.BusinessVatID,
		CompanyNumber:       company.CompanyNumber,
		ShortDesc:           company.ShortDesc,
		FullDesc:            company.FullDesc,
		BusinessURL:         company.CompanyURL,
		SupportEmail:        firstNonEmpty(in.Request.SupportEmail, main.Email),
		SupportPhone:        company.CompanyPhone,
		Mcc:                 firstNonEmpty(company.Mcc, "5812"),
		Country:             company.Country,
		Currency:            company.Currency,
		Dob:                 main.Dob,
		StatementDescriptor: company.StatementDescriptor,
		// Accounts start as custom/pending; webhooks promote the status later.
		ConnectAccountType: "custom",
		OnboardingSource:   "stripe_connect",
		Status:             domain.StatusPending,

		// The cached Stripe document. Only the id is known at this point; the
		// webhook and the retrieve endpoint overwrite it with the full document.
		StripeData:  map[string]any{"id": connectAccountID},
		LegalEntity: legalEntity(main, company),

		// Flattened legacy columns.
		IP:                 in.RequestIP,
		Date:               now.Unix(),
		CreatedDate:        formatLegacyTime(now),
		UpdatedDate:        formatLegacyTime(now),
		Name:               firstNonEmpty(company.Name, company.LegalBusinessName, main.FullName()),
		Type:               "custom",
		FirstName:          main.FirstName,
		LastName:           main.LastName,
		PersonalAddr:       main.Address,
		BusinessAddr:       company.Address,
		BusinessEmail:      firstNonEmpty(in.Request.SupportEmail, main.Email),
		BusinessPhone:      company.CompanyPhone,
		BusinessProfileURL: company.CompanyURL,
	}

	// connect_account_persons tracks who was pushed to Stripe. dob is cleared
	// because the column is plain JSONB, not an encrypted column.
	persons := make([]domain.Owner, len(owners))
	for i, owner := range owners {
		owner.Dob = ""
		persons[i] = owner
	}
	account.ConnectAccountPersons = persons
	account.Owners = owners
	if bank != nil {
		account.BankDetails = []domain.BankDetail{*bank}
	}

	account.ActivityLogs = s.seedActivityLog(in, cmd, owners, bank, personLogs)
	return account
}

// seedActivityLog records the steps that already happened, so the document
// carries its own history from the first insert.
func (s *AccountService) seedActivityLog(in CreateInput, cmd *domain.CreateAccountCommand,
	owners []domain.Owner, bank *domain.BankDetail,
	personLogs []domain.ActivityLogEntry) []domain.ActivityLogEntry {

	now := s.clock.Now()
	base := func(action string) domain.ActivityLogEntry {
		return domain.ActivityLogEntry{
			Action:    action,
			Status:    domain.ActivityStatusSuccess,
			ActorID:   cmd.UserID,
			Rid:       cmd.Rid,
			IP:        in.RequestIP,
			UserAgent: in.UserAgent,
			CreatedAt: now,
		}
	}

	entries := []domain.ActivityLogEntry{
		func() domain.ActivityLogEntry {
			e := base("create_stripe_account")
			e.Details = map[string]any{"business_type": string(cmd.BusinessType)}
			return e
		}(),
		func() domain.ActivityLogEntry {
			e := base("add_owners")
			e.Details = map[string]any{"count": len(owners)}
			return e
		}(),
	}
	// One entry per attempted person, in creation order, between the owner
	// summary and the bank step.
	entries = append(entries, personLogs...)
	if bank != nil {
		e := base("create_bank_account")
		e.Details = map[string]any{
			"stripe_bank_account_id": bank.StripeBankAccountID,
			"is_default":             bank.IsDefault,
		}
		entries = append(entries, e)
	}
	return entries
}

// persistDocument writes the aggregate: the account row first, because both
// owners and bank details reference it, then its children.
func (s *AccountService) persistDocument(ctx context.Context, account *domain.Account,
	owners []domain.Owner, bank *domain.BankDetail) error {

	if err := s.repo.Create(ctx, account); err != nil {
		return err
	}

	for i := range owners {
		if err := s.repo.AddOwner(ctx, &owners[i]); err != nil {
			return err
		}
	}

	if bank != nil {
		if err := s.repo.CreateBankDetail(ctx, bank); err != nil {
			return err
		}
	}

	// Adopt the stored owners and bank row so the result reflects what was
	// actually persisted (ids, timestamps, ciphertext-free reads).
	account.Owners = owners
	if bank != nil {
		account.BankDetails = []domain.BankDetail{*bank}
	}
	return nil
}

// configureAccount applies the two post-creation settings the legacy service
// performed: manual payouts and the issuing program.
//
// Both are best effort. A failure is logged and appended to the activity log
// with status=failed; it never turns a created account into a 500.
func (s *AccountService) configureAccount(ctx context.Context, connectAccountID string, in CreateInput) {
	s.runConfigStep(ctx, connectAccountID, in, "config_manual_payouts",
		"manual payouts", s.stripe.ConfigureManualPayouts)
	s.runConfigStep(ctx, connectAccountID, in, "enable_issuing_program",
		"issuing program", s.stripe.EnableIssuingProgram)
}

// runConfigStep executes one configuration call and records its outcome.
type configCall func(ctx context.Context, connectAccountID string) error

func (s *AccountService) runConfigStep(ctx context.Context, connectAccountID string, in CreateInput,
	action, label string, call configCall) {

	entry := domain.ActivityLogEntry{
		Action:    action,
		Status:    domain.ActivityStatusSuccess,
		ActorID:   in.UserID,
		Rid:       firstNonEmpty(in.Rid, in.Request.Rid),
		IP:        in.RequestIP,
		UserAgent: in.UserAgent,
		CreatedAt: s.clock.Now(),
	}

	if err := call(ctx, connectAccountID); err != nil {
		s.log.Error(label+" configuration failed",
			"account_id", connectAccountID,
			"error", err.Error(),
		)
		entry.Status = domain.ActivityStatusFailed
		entry.Message = err.Error()
	} else {
		s.log.Info(label+" configured", "account_id", connectAccountID)
	}

	// Logging must not undo a successful create, so an append failure is
	// reported and swallowed.
	if err := s.repo.AppendActivityLog(ctx, connectAccountID, &entry); err != nil {
		s.log.Error("append activity log failed",
			"account_id", connectAccountID,
			"error", err.Error(),
		)
	}
}

// validateBankDetails rejects a bank object that cannot become a Stripe token.
// It runs before any side effect, so a malformed bank never strands an
// already-created account.
func validateBankDetails(bank *BankDetailsRequest) error {
	if bank == nil {
		return nil
	}

	country := strings.TrimSpace(bank.Country)
	if country == "" {
		return apperr.Validation("stripe_bank_details.country is required", nil)
	}
	if bank.AccountHolderName == "" {
		return apperr.Validation("stripe_bank_details.account_holder_name is required", nil)
	}
	if bank.accountNumber() == "" {
		return apperr.Validation("stripe_bank_details.account_number is required", nil)
	}
	// GB accounts are identified by sort code; other countries vary too much
	// to demand one here, so Stripe rejects the token if it is missing.
	if strings.EqualFold(country, "GB") && bank.sortCode() == "" {
		return apperr.Validation("stripe_bank_details.sort_code is required for GB accounts", nil)
	}
	return nil
}

// nowISO renders the timestamp shape the legacy document used.
func (s *AccountService) nowISO() string {
	return formatLegacyTime(s.clock.Now())
}

// formatLegacyTime renders UTC with millisecond precision and a Z suffix.
func formatLegacyTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// legalEntity builds the legacy legal_entity block from the main owner and the
// company. dob is deliberately absent: the column is unencrypted JSONB.
func legalEntity(main domain.Owner, company domain.CompanyDetails) map[string]any {
	entityType := company.BusinessType
	if entityType == "" {
		entityType = domain.BusinessTypeIndividual
	}
	entity := map[string]any{
		"type":  string(entityType),
		"name":  firstNonEmpty(company.LegalBusinessName, company.Name, main.FullName()),
		"email": main.Email,
		"phone": firstNonEmpty(main.Phone, company.CompanyPhone),
	}
	if !main.Address.IsZero() {
		entity["address"] = main.Address
	}
	if company.BusinessTaxID != "" {
		entity["tax_id"] = company.BusinessTaxID
	}
	return entity
}

// firstNonEmpty returns the first non-blank candidate.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// buildAttestationsPayload assembles the post-creation update body: the
// directorship and ownership declarations plus the persons_provided flags. The
// account payload itself was already sent during creation.
func (s *AccountService) buildAttestationsPayload(cmd *domain.CreateAccountCommand) map[string]any {
	return map[string]any{
		"identity": map[string]any{
			"attestations": map[string]any{
				"directorship_declaration": cmd.Declaration,
				"ownership_declaration":    cmd.Declaration,
				"persons_provided": map[string]any{
					"directors":  true,
					"executives": true,
					"owners":     true,
				},
			},
		},
	}
}

// buildDeclaration renders the ToS/ownership declaration Stripe records.
func (s *AccountService) buildDeclaration(cmd *domain.CreateAccountCommand) map[string]any {
	return map[string]any{
		"date":       s.clock.Now().Format("2006-01-02T15:04:05.000Z07:00"),
		"ip":         cmd.RequestIP,
		"user_agent": nilIfEmpty(cmd.UserAgent),
	}
}

// ownerList returns owners in main-first order; empty when none were supplied.
func ownerList(hasMain bool, cmd *domain.CreateAccountCommand) []domain.Owner {
	owners := make([]domain.Owner, 0, len(cmd.OtherOwners)+1)
	if hasMain {
		owners = append(owners, cmd.MainOwner)
	}
	owners = append(owners, cmd.OtherOwners...)
	return owners
}

// synthesizedRelationship derives roles from the main-owner flag rather than
// trusting the request: every owner is a director/owner, only the main owner is
// the representative/executive and holds the CEO title. Percent defaults to "0".
func synthesizedRelationship(isMain bool, percentage string) domain.Relationship {
	title := "Director"
	if isMain {
		title = "CEO"
	}
	if percentage == "" {
		percentage = "0"
	}
	return domain.Relationship{
		Title:            title,
		Director:         true,
		Owner:            true,
		Representative:   isMain,
		Executive:        isMain,
		PercentOwnership: domain.PercentOwnership(percentage),
	}
}

// mergeMetadata folds the account reference ids into the metadata.
func mergeMetadata(metadata map[string]string, rid, userID string) map[string]string {
	out := map[string]string{}
	for k, v := range metadata {
		out[k] = v
	}
	if rid != "" {
		out["rid"] = rid
	}
	if userID != "" {
		out["userId"] = userID
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// nilIfEmpty maps an empty string to nil so Stripe receives null rather than "".
func nilIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// errValidationFailed is the sentinel ValidationError unwraps to so callers can
// use errors.Is. Prefer IsValidationFailure when the full result is needed.
var errValidationFailed = apperr.Validation("validation failed", nil)

// ValidationError carries the full validation result for the handler to return.
type ValidationError struct {
	Result validation.Result
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("validation failed with %d error(s)", e.Result.ErrorCount)
}

// Unwrap maps the failure onto the shared error taxonomy.
func (e *ValidationError) Unwrap() error {
	return errValidationFailed
}

// IsValidationFailure reports whether err came from failed validation.
func IsValidationFailure(err error) (*validation.Result, bool) {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return &ve.Result, true
	}
	return nil, false
}

// isIdempotencyConflict detects a Stripe idempotency collision, which means the
// same request was already processed.
func (s *AccountService) isIdempotencyConflict(err error) bool {
	var stripeErr domain.StripeStatusError
	if errors.As(err, &stripeErr) {
		return stripeErr.HTTPStatus() == 409 || stripeErr.StripeErrorCode() == "idempotency_key_in_use"
	}
	return false
}
