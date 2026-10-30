package domain

import (
	"context"
	"time"
)

// CreateAccountCommand is the input to the create-account use case. Validation
// and the Stripe payload are both derived from it without re-parsing the body.
type CreateAccountCommand struct {
	BusinessType   BusinessType
	MainOwner      Owner
	OtherOwners    []Owner
	CompanyDetails CompanyDetails
	Metadata       map[string]string

	// Declaration is the ToS/ownership declaration Stripe records on the account
	// and persons: {date, ip, user_agent}. Built once and reused for the create
	// and attestation calls.
	Declaration map[string]any

	// RequestIP and UserAgent are recorded in the declaration and activity log.
	RequestIP      string
	UserAgent      string
	Rid            string
	UserID         string
	IdempotencyKey string
}

// CompanyDetails holds the business-level fields of an account.
type CompanyDetails struct {
	Name                string
	LegalBusinessName   string
	BusinessTaxID       string
	BusinessVatID       string
	CompanyNumber       string
	Mcc                 string
	Country             string
	Currency            string
	StatementDescriptor string
	ShortDesc           string
	FullDesc            string
	ProductDescription  string
	CompanyURL          string
	CompanyPhone        string
	Address             Address
	BusinessType        BusinessType

	// AnnualRevenue and EstimatedWorkerCount are optional v2 fields under
	// identity.business_details.
	AnnualRevenue        *AnnualRevenue
	EstimatedWorkerCount int64
}

// AnnualRevenue is the optional company revenue declaration.
type AnnualRevenue struct {
	Amount        int64
	Currency      string
	FiscalYearEnd string
}

// CreateAccountResult is returned after successful provisioning.
type CreateAccountResult struct {
	AccountID  string
	Account    *Account
	PersonIDs  []string
	BankDetail *BankDetail
}

// Repository is the persistence port. Implementations must return domain
// types, not sqlc rows.
type AccountRepository interface {
	Create(ctx context.Context, account *Account) error
	AddOwner(ctx context.Context, owner *Owner) error

	// CreateBankDetail inserts a bank account attached to the connected
	// account. It must run after Create: the row references stripe_accounts.
	CreateBankDetail(ctx context.Context, detail *BankDetail) error

	// AppendActivityLog appends one entry to the account's activity_logs
	// array. Entries are not trimmed: unlike webhook deliveries they are
	// bounded by account lifecycle events, not Stripe retries.
	AppendActivityLog(ctx context.Context, connectAccountID string, entry *ActivityLogEntry) error

	// FindAccountWithOwners retrieves the persisted account and its owner list.
	FindAccountWithOwners(ctx context.Context, accountID string) (*Account, []Owner, error)

	// Ping verifies connectivity for the health endpoint.
	Ping(ctx context.Context) error
}

// IdentityVerificationSessionRepository is the persistence port for identity
// sessions and documents stored in MongoDB.
//
// Node.js counterpart (migration reference):
//   - GetSingleIdentitySessionByID    ~ IdentityVerificationSessionDbServices.getSingleIdentitySessionByQuery({session_id})
//   - GetSingleBusinessCompanyInfo    ~ BusinessCompanyInfo.findOne({bid, session_id})
//   - GetGlobalDocumentsByFileIDs     ~ db1.db.collection("global_documents").find({_id: {$in: fileIds}})
//   - UpdateSessionUploadTracker      ~ IdentityVerificationSessionDbServices._updateSessionUploadTracker
//   - InsertActivityLog               ~ IdentityVerificationSessionDbServices.insertActivityLog
type IdentityVerificationSessionRepository interface {
	GetSingleIdentitySessionByID(ctx context.Context, sessionID string) (*IdentitySession, error)
	GetSingleBusinessCompanyInfo(ctx context.Context, bid, sessionID string) (*BusinessCompanyInfo, error)
	GetGlobalDocumentsByFileIDs(ctx context.Context, fileIDs []string) ([]GlobalDocument, error)
	UpdateSessionUploadTracker(ctx context.Context, sessionID string, newResults []UploadTrackerEntry, summary UploadSummary) error
	InsertActivityLog(ctx context.Context, sessionID string, entry SessionActivityLog) error
}

// StripeGateway is the outbound port to Stripe. Methods take a context and
// return typed errors so callers need not parse strings.
type StripeGateway interface {
	// CreateAccount creates a v2 core account and returns its id.
	CreateAccount(ctx context.Context, cmd *CreateAccountCommand, idempotencyKey string) (string, error)

	// CreatePerson adds an owner to an account.
	CreatePerson(ctx context.Context, connectAccountID string, owner *Owner) (string, error)

	// UpdateAccount applies the post-creation attestations or document updates.
	UpdateAccount(ctx context.Context, connectAccountID, apiVersion string, payload map[string]any) error

	// UpdatePerson updates a person's documents or information on a connected account.
	UpdatePerson(ctx context.Context, connectAccountID, personID, apiVersion string, payload map[string]any) error

	// UploadFile uploads a file to Stripe Files API (e.g. for identity or company verification).
	UploadFile(ctx context.Context, purpose, fileName, contentType string, content []byte) (string, error)

	// CreateBankToken wraps a bank account in a Stripe token so the raw
	// account numbers travel only over the token endpoint.
	CreateBankToken(ctx context.Context, country, currency, accountHolderName, accountHolderType,
		sortCode, accountNumber string) (string, error)

	// AttachExternalAccount links a bank token to the account and returns the
	// external account id. Metadata is omitted rather than sent empty when nil.
	AttachExternalAccount(ctx context.Context, connectAccountID, bankTokenID string, metadata map[string]string) (string, error)

	// ConfigureManualPayouts switches the account's payout schedule to
	// manual, so funds stay in the balance until the platform pays them out.
	ConfigureManualPayouts(ctx context.Context, connectAccountID string) error

	// EnableIssuingProgram requests the card_creator configuration, which is
	// what lets a connected account issue cards.
	EnableIssuingProgram(ctx context.Context, connectAccountID string) error
}

// StripeStatusError is implemented by transport errors exposing an HTTP status
// and provider error code, so the application can classify upstream failures
// without importing the platform package. The method names differ from the
// platform struct's field names because Go forbids a type having both.
type StripeStatusError interface {
	error
	HTTPStatus() int
	StripeErrorCode() string
}

// CryptoPort is the field-level encryption port, keeping the cipher format an
// infrastructure detail.
type CryptoPort interface {
	Encrypt(plaintext string) (string, error)
	Decrypt(ciphertext string) (string, error)
	DecryptIfCiphertext(value string) string
	EncryptIfPlaintext(value string) (string, error)
}

// Clock is injected so time-dependent behaviour stays testable.
type Clock interface {
	Now() time.Time
}

// ClockFunc adapts a function to Clock.
type ClockFunc func() time.Time

// Now implements Clock.
func (f ClockFunc) Now() time.Time { return f() }
