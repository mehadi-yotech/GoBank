// Package domain holds the Stripe Connect Account business model: entities,
// invariants and the ports the application layer depends on.
//
// It imports no infrastructure; persistence and Stripe are referenced only
// through the interfaces declared here.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Sentinel errors returned by entities. Handlers map these to HTTP codes.
var (
	ErrNotFound   = errors.New("stripe account not found")
	ErrValidation = errors.New("validation failed")
)

// Status mirrors the Stripe Connect account lifecycle plus local onboarding
// states.
type Status string

const (
	StatusNone             Status = ""
	StatusPending          Status = "pending"
	StatusDetailsSubmitted Status = "details_submitted"
	StatusComplete         Status = "complete"
	StatusRestricted       Status = "restricted"
	StatusFailed           Status = "failed"
)

// BusinessType mirrors Stripe's v2 entity_type values.
type BusinessType string

const (
	BusinessTypeIndividual     BusinessType = "individual"
	BusinessTypeCompany        BusinessType = "company"
	BusinessTypeNonProfit      BusinessType = "non_profit"
	BusinessTypeGovernmentEnty BusinessType = "government_entity"
)

// PercentOwnership is a declared ownership fraction. Stripe represents it as a
// decimal string, so it is carried as a string to avoid float64 rounding.
type PercentOwnership string

// Address is a postal address in the shape Stripe v2 expects.
type Address struct {
	Line1      string `json:"line1,omitempty"`
	Line2      string `json:"line2,omitempty"`
	City       string `json:"city,omitempty"`
	State      string `json:"state,omitempty"`
	PostalCode string `json:"postal_code,omitempty"`
	Country    string `json:"country,omitempty"`
}

// IsZero reports whether every field is empty.
func (a Address) IsZero() bool {
	return a == Address{}
}

// Relationship groups the person roles, kept as a struct so adding a role needs
// no migration.
type Relationship struct {
	Title            string           `json:"title,omitempty"`
	Director         bool             `json:"director,omitempty"`
	Owner            bool             `json:"owner,omitempty"`
	PercentOwnership PercentOwnership `json:"percent_ownership,omitempty"`
	Representative   bool             `json:"representative,omitempty"`
	Executive        bool             `json:"executive,omitempty"`
}

// HasAnyRole reports whether any relationship role is set.
func (r Relationship) HasAnyRole() bool {
	return r.Director || r.Owner || r.Representative || r.Executive
}

// Owner is a person connected to a Stripe account. Dob is stored encrypted, so
// callers must go through the crypto port rather than reading the ciphertext.
type Owner struct {
	ID                   int64
	StripeAccountID      string       `bson:"stripe_account_id,omitempty"`
	FirstName            string       `bson:"fname"`
	LastName             string       `bson:"lname"`
	Email                string       `bson:"email"`
	Phone                string       `bson:"phone"`
	Dob                  string       `bson:"dob"`
	Address              Address      `bson:"address"`
	Percentage           string       `bson:"percentage"`
	IsMainOwner          bool         `bson:"is_main_owner"`
	StripePersonID       string       `bson:"stripe_person_id"`
	SourceTempUserIDFlag string       `bson:"source_temp_user_id_flag"`
	Relationship         Relationship `bson:"relationship"`
	CreatedAt            time.Time    `bson:"created_at,omitempty"`
	UpdatedAt            time.Time    `bson:"updated_at,omitempty"`
}

// StripeConnectPerson is the person shape returned by Stripe and persisted in
// the legacy connect_account_persons array. It is used as the Node-compatible
// fallback when an owner cannot be matched through stripe_account.owners.
type StripeConnectPerson struct {
	ID        string `bson:"id"`
	Phone     string `bson:"phone"`
	GivenName string `bson:"given_name"`
	Surname   string `bson:"surname"`
}

// FullName joins the name parts without emitting stray whitespace.
func (o Owner) FullName() string {
	return strings.TrimSpace(strings.TrimSpace(o.FirstName) + " " + strings.TrimSpace(o.LastName))
}

// BankDetail is a bank account attached to a connected account.
//
// SortCode, AccountNumber and AccountHolderName are encrypted at rest, so they
// must only be read through a decrypting repository.
type BankDetail struct {
	ID                     int64
	StripeAccountID        string
	Rid                    string
	SortCode               string
	AccountNumber          string
	AccountHolderName      string
	UserID                 string
	AccCountry             string
	AccCurrency            string
	StripeBankAccountID    string
	IsDefault              bool
	DateAdded              string
	Status                 string
	Metadata               map[string]string
	AvailablePayoutMethods []string
	BankName               string
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

// MaskedAccountNumber returns the last four digits only, for responses and logs
// that must not disclose the full account number.
func (b BankDetail) MaskedAccountNumber() string {
	digits := strings.ReplaceAll(b.AccountNumber, " ", "")
	if len(digits) <= 4 {
		return "****"
	}
	return "****" + digits[len(digits)-4:]
}

// ActivityLogEntry is one entry in the account's activity_logs array.
//
// The JSON tags are the persisted contract: entries written by this service are
// read back by the dashboard, so renaming a key silently orphans history.
type ActivityLogEntry struct {
	Action    string         `json:"action"`
	Status    string         `json:"status"`
	Message   string         `json:"message,omitempty"`
	ActorID   string         `json:"actor_id,omitempty"`
	Rid       string         `json:"rid,omitempty"`
	IP        string         `json:"ip,omitempty"`
	UserAgent string         `json:"user_agent,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// Activity statuses recorded on an entry.
const (
	ActivityStatusSuccess = "success"
	ActivityStatusFailed  = "failed"
)

// Account is the aggregate root: a Stripe Connect account plus its owners and
// bank details.
type Account struct {
	ID                string       `bson:"_id,omitempty"`
	Rid               string       `bson:"rid"`
	UserID            string       `bson:"user_id"`
	WalletID          string       `bson:"wallet_id"`
	AccountID         string       `bson:"account_id"`
	AccountType       string       `bson:"account_type"`
	BusinessType      BusinessType `bson:"business_type"`
	BusinessName      string
	LegalBusinessName string
	BusinessTaxID     string
	BusinessVatID     string
	CompanyNumber     string
	ShortDesc         string
	FullDesc          string
	BusinessURL       string
	SupportEmail      string
	SupportPhone      string
	Mcc               string
	Country           string
	Currency          string
	// Dob is the primary owner's date of birth, stored encrypted and never
	// returned in a response.
	Dob                   string
	StatementDescriptor   string
	ConnectAccountType    string
	OnboardingSource      string
	Status                Status
	SecretKey             string
	PublishKey            string
	StripeData            map[string]any
	LegalEntity           map[string]any
	PostActivationSetup   map[string]any
	FormattedRequirements map[string]any
	ConnectAccountPersons []Owner                `bson:"-"`
	StripeConnectPersons  []StripeConnectPerson  `bson:"connect_account_persons,omitempty" json:"-"`
	Owners                []Owner
	BankDetails           []BankDetail
	ActivityLogs          []ActivityLogEntry

	// Flattened legacy columns. The Mongo document kept these at the top level,
	// so they are carried here rather than derived in the mapper, keeping the
	// persisted shape visible on the aggregate. The field names keep the
	// column prefixes (b_* = business block, p_* = primary person block).
	IP            string
	Date          int64
	CreatedDate   string
	UpdatedDate   string
	Name          string
	Type          string
	PayInterval   string
	FirstName     string
	LastName      string
	BusinessAddr  Address
	BusinessEmail string
	BusinessPhone string
	// BusinessProfileURL feeds the b_url column, the legacy copy of the
	// business profile link; business_url is stored separately above.
	BusinessProfileURL string
	PersonalAddr       Address

	CreatedAt time.Time
	UpdatedAt time.Time
}

// ValidationError aggregates rule violations so the caller receives every
// problem at once.
type ValidationError struct {
	Errors map[string][]string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%d validation rule(s) failed", len(e.Errors))
}

// Add records a failure for a field.
func (e *ValidationError) Add(field, message string) {
	if e.Errors == nil {
		e.Errors = map[string][]string{}
	}
	e.Errors[field] = append(e.Errors[field], message)
}

// Fields returns the fields that failed, for stable error output.
func (e *ValidationError) Fields() []string {
	fields := make([]string, 0, len(e.Errors))
	for f := range e.Errors {
		fields = append(fields, f)
	}
	return fields
}

// Has reports whether any rule failed.
func (e *ValidationError) Has() bool { return e != nil && len(e.Errors) > 0 }

// AsValidationError unwraps err to a *ValidationError when possible.
func AsValidationError(err error) (*ValidationError, bool) {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve, true
	}
	return nil, false
}
