// Package validation implements the pre-flight validator for the Stripe
// Connect account payload. The rules, message strings and error shape are
// preserved so the existing frontend keeps working unchanged.
//
// One deviation from the original: create requests reject only when validation
// actually fails (the original returned 400 unconditionally).
package validation

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Patterns ported verbatim from the JavaScript schema.
var (
	patternE164Phone = regexp.MustCompile(`^\+[1-9]\d{1,14}$`)
	patternEmail     = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	patternHTTPURL   = regexp.MustCompile(`(?i)^https?://[\w\-]+(\.[\w\-]+)*\.[a-zA-Z]{2,}(:\d+)?(/[^\s]*)?$`)
	// Tolerant of a missing space, matching the original.
	patternGBPostcode  = regexp.MustCompile(`(?i)^[A-Z]{1,2}[0-9R][0-9A-Z]? ?[0-9][A-Z]{2}$`)
	patternISOCountry  = regexp.MustCompile(`^[A-Z]{2}$`)
	patternISOCurrency = regexp.MustCompile(`^[A-Za-z]{3}$`)
	patternMCC         = regexp.MustCompile(`^[0-9]{4}$`)
	// Stripe caps the statement descriptor at 22 characters.
	patternStatementDescriptor = regexp.MustCompile(`^[A-Za-z0-9 *\-./]{1,22}$`)
	// GB Companies House numbers vary from 6 to 8 characters.
	patternGBCompanyNumber = regexp.MustCompile(`(?i)^[A-Z0-9]{6,8}$`)
	patternHasLetter       = regexp.MustCompile(`[A-Za-z]`)
	patternDate            = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)
)

// phoneMaxLen is Stripe's documented limit on contact and support phone strings.
const phoneMaxLen = 20

// postCodeMaxLen bounds postcode input.
const postCodeMaxLen = 20

// minOwnerAge is the minimum age for an account owner. The legacy validator
// gated on age < 15 while reporting "at least 16"; both are part of the
// published API contract. Do not "fix" the threshold to 16 without a version
// bump: clients may rely on the exact message text.
const minOwnerAge = 15

// minOwnerAgeMessage is the legacy wording reported for an underage owner.
const minOwnerAgeMessage = "owner must be at least 16 years old"

// Rule kinds, used to name the failure that occurred.
const (
	ruleRequired   = "required"
	ruleNotBlank   = "not_blank"
	ruleType       = "type"
	ruleEnum       = "enum"
	ruleMinLength  = "min_length"
	ruleMaxLength  = "max_length"
	rulePattern    = "pattern"
	ruleCustom     = "custom"
	ruleValueRange = "value_range"
)

// Rule is one declarative field check.
type Rule struct {
	Field          string
	SourceDBPath   string
	NormalizedPath string
	StripePaths    []string
	// BusinessTypes restricts a rule to specific entity types. Empty means the
	// rule applies to all of them.
	BusinessTypes []string

	Required  bool
	NotBlank  bool
	Type      string
	Enum      []string
	MinLength *int
	MaxLength *int
	Pattern   *regexp.Regexp
	// PatternMessage overrides the default message for a pattern failure.
	PatternMessage string
	Message        string

	// Custom returns true when the value passes, or an error message.
	Custom func(value any, full any, ctx Context) (bool, string)
}

// Context carries values a custom rule needs beyond the field itself.
type Context struct {
	// AccountCountry selects country-specific rules such as the postcode format.
	AccountCountry string

	// Now is the reference time for age checks. Zero means time.Now.
	Now time.Time
}

// now returns the injected reference time, defaulting to the wall clock.
func (c Context) now() time.Time {
	if c.Now.IsZero() {
		return time.Now()
	}
	return c.Now
}

func intPtr(v int) *int { return &v }

// AccountSchema is the ordered set of account-level rules; order only affects
// output stability.
func AccountSchema() []Rule {
	return []Rule{
		{
			Field: "rid", SourceDBPath: "business_detail.sn", NormalizedPath: "rid",
			StripePaths:   []string{"metadata.rid"},
			BusinessTypes: []string{"company", "individual"},
			Required:      true, Type: "string", NotBlank: true,
			Message: "Business reference id (rid) is required",
		},
		{
			Field: "country", SourceDBPath: `(hardcoded "GB" in generate_connect_account_payload)`,
			NormalizedPath: "country",
			StripePaths: []string{
				"identity.country",
				"identity.business_details.address.country",
				"configuration.merchant.support.address.country",
			},
			Required: true, Type: "string",
			Pattern:        patternISOCountry,
			PatternMessage: `must be a 2-letter ISO country code (e.g. "GB")`,
		},
		{
			Field: "currency", SourceDBPath: `(hardcoded "GBP" in generate_connect_account_payload)`,
			NormalizedPath: "currency", StripePaths: []string{"defaults.currency"},
			Required: true, Type: "string",
			Pattern:        patternISOCurrency,
			PatternMessage: `must be a 3-letter ISO currency code (e.g. "gbp")`,
		},
		{
			Field: "company_type", SourceDBPath: "business_company_info.companyInfo.type",
			NormalizedPath: "company_type", StripePaths: []string{"identity.entity_type"},
			Required: true, Type: "string",
			Enum: []string{"company", "individual"},
		},
		{
			Field:          "business_name",
			SourceDBPath:   "business_company_info.companyInfo.trading_name (or business_detail.business_name)",
			NormalizedPath: "business_name",
			StripePaths:    []string{"defaults.profile.doing_business_as", "display_name (fallback)"},
			Required:       true, Type: "string", NotBlank: true,
			MaxLength: intPtr(100),
			Message:   "Trading / display name is required",
		},
		{
			Field:          "company_legal_business_name",
			SourceDBPath:   "business_company_info.companyInfo.name",
			NormalizedPath: "company_legal_business_name",
			StripePaths: []string{
				"identity.business_details.registered_name",
				"display_name (when business_name missing)",
			},
			BusinessTypes: []string{"company"},
			Required:      true, Type: "string", NotBlank: true,
			MaxLength: intPtr(100),
			Message:   "Registered legal business name is required for companies",
		},
		{
			Field: "company_number", SourceDBPath: "business_company_info.companyInfo.companyNumber",
			NormalizedPath: "company_number",
			StripePaths:    []string{"identity.business_details.id_numbers[0].value"},
			BusinessTypes:  []string{"company"},
			Required:       true, Type: "string", NotBlank: true,
			Pattern:        patternGBCompanyNumber,
			PatternMessage: "UK company number must be 6–8 alphanumeric characters",
		},
		{
			Field: "company_phone", SourceDBPath: "business_company_info.companyInfo.phone",
			NormalizedPath: "company_phone",
			StripePaths: []string{
				"identity.business_details.phone",
				"configuration.merchant.support.phone",
			},
			Required: true, Type: "string", NotBlank: true,
			MaxLength:      intPtr(phoneMaxLen),
			Pattern:        patternE164Phone,
			PatternMessage: `must be in international E.164 format (e.g. "+447123456789")`,
		},
		{
			Field: "company_url", SourceDBPath: "business_company_info.companyInfo.url",
			NormalizedPath: "company_url",
			StripePaths: []string{
				"configuration.merchant.support.url",
				"defaults.profile.business_url",
			},
			Required: false, NotBlank: false, Type: "string",
			MaxLength:      intPtr(500),
			Pattern:        patternHTTPURL,
			PatternMessage: "must be a valid URL starting with http:// or https://",
		},
		{
			Field: "company_address", SourceDBPath: "business_company_info.companyInfo.address",
			NormalizedPath: "company_address",
			StripePaths: []string{
				"identity.business_details.address",
				"configuration.merchant.support.address",
			},
			Required: true, Type: "object",
			Message: "Company address object is required",
		},
		{
			Field:          "company_address.address_line_1",
			SourceDBPath:   "business_company_info.companyInfo.address.address_line_1",
			NormalizedPath: "company_address.address_line_1",
			StripePaths: []string{
				"identity.business_details.address.line1",
				"configuration.merchant.support.address.line1",
			},
			Required: true, Type: "string", NotBlank: true,
			MaxLength: intPtr(200),
		},
		{
			Field: "company_address.city", SourceDBPath: "business_company_info.companyInfo.address.city",
			NormalizedPath: "company_address.city",
			StripePaths: []string{
				"identity.business_details.address.city",
				"configuration.merchant.support.address.city",
			},
			Required: true, Type: "string", NotBlank: true,
			MaxLength: intPtr(100),
		},
		{
			Field:          "company_address.postcode",
			SourceDBPath:   "business_company_info.companyInfo.address.postcode",
			NormalizedPath: "company_address.postcode",
			StripePaths: []string{
				"identity.business_details.address.postal_code",
				"configuration.merchant.support.address.postal_code",
			},
			Required: true, Type: "string", NotBlank: true,
			MaxLength: intPtr(postCodeMaxLen),
			Custom:    gbPostcodeRule,
		},
		{
			Field: "mcc", SourceDBPath: "business_company_info.companyInfo.treasury_merchant_category",
			NormalizedPath: "mcc", StripePaths: []string{"configuration.merchant.mcc"},
			Required: true, Type: "string",
			Pattern:        patternMCC,
			PatternMessage: `MCC must be exactly 4 digits (e.g. "5812")`,
		},
		{
			Field:          "statement_descriptor",
			SourceDBPath:   "business_company_info.companyInfo.statement_descriptor",
			NormalizedPath: "statement_descriptor",
			StripePaths:    []string{"configuration.merchant.statement_descriptor.descriptor"},
			Required:       true, Type: "string", NotBlank: true,
			MaxLength:      intPtr(22),
			Pattern:        patternStatementDescriptor,
			PatternMessage: "must be ≤22 chars; only letters, numbers, spaces and *-./",
			Custom: func(value any, _ any, _ Context) (bool, string) {
				s, ok := value.(string)
				if !ok {
					return true, ""
				}
				// A purely numeric descriptor is rejected by Stripe.
				if !patternHasLetter.MatchString(s) {
					return false, "must contain at least one letter"
				}
				return true, ""
			},
		},
		{
			Field:          "product_description",
			SourceDBPath:   "business_company_info.companyInfo.product_description",
			NormalizedPath: "product_description",
			StripePaths:    []string{"defaults.profile.product_description"},
			Required:       true, Type: "string", NotBlank: true,
			MinLength: intPtr(1), MaxLength: intPtr(40000),
		},
		{
			Field: "company_vat_id", SourceDBPath: "business_company_info.companyInfo.vat_number",
			NormalizedPath: "company_vat_id",
			StripePaths:    []string{"(passed via metadata / additional id_numbers if used)"},
			BusinessTypes:  []string{"company"},
			Required:       false, Type: "string",
			MaxLength: intPtr(32),
		},
		{
			Field: "directors_data", SourceDBPath: "business_company_info.owners",
			NormalizedPath: "directors_data",
			StripePaths:    []string{"v2/core/accounts/{id}/persons (per owner)"},
			BusinessTypes:  []string{"company"},
			Required:       true, Type: "array",
			MinLength: intPtr(1),
			Message:   "At least one director/owner is required for a company account",
		},
	}
}

// PersonSchema is the ordered set of owner-level rules.
func PersonSchema() []Rule {
	return []Rule{
		{
			Field: "fname", SourceDBPath: "business_company_info.owners[{i}].fname",
			NormalizedPath: "fname", StripePaths: []string{"given_name"},
			Required: true, Type: "string", NotBlank: true,
			MaxLength: intPtr(100),
			Message:   "First name is required",
		},
		{
			Field: "lname", SourceDBPath: "business_company_info.owners[{i}].lname",
			NormalizedPath: "lname", StripePaths: []string{"surname"},
			Required: true, Type: "string", NotBlank: true,
			MaxLength: intPtr(100),
			Message:   "Last name is required",
		},
		{
			Field: "email", SourceDBPath: "business_company_info.owners[{i}].email",
			NormalizedPath: "email",
			StripePaths: []string{
				"email", "contact_email (main owner only)",
				"configuration.merchant.support.email (main owner only)",
			},
			Required: true, Type: "string", NotBlank: true,
			MaxLength:      intPtr(254),
			Pattern:        patternEmail,
			PatternMessage: "must be a valid email address",
		},
		{
			Field: "phone_number", SourceDBPath: "business_company_info.owners[{i}].phone_number",
			NormalizedPath: "phone_number", StripePaths: []string{"phone"},
			Required: true, Type: "string", NotBlank: true,
			MaxLength:      intPtr(phoneMaxLen),
			Pattern:        patternE164Phone,
			PatternMessage: `must be in international E.164 format (e.g. "+447123456789")`,
		},
		{
			Field: "dob", SourceDBPath: "business_company_info.owners[{i}].DOB",
			NormalizedPath: "dob", StripePaths: []string{"date_of_birth"},
			Required: true, Type: "string", NotBlank: true,
			Custom: dobRule,
		},
		{
			Field: "percentage", SourceDBPath: "business_company_info.owners[{i}].percentage",
			NormalizedPath: "percentage", StripePaths: []string{"relationship.percent_ownership"},
			Required: true,
			Custom:   percentageRule,
		},
		{
			Field: "address", SourceDBPath: "business_company_info.owners[{i}].address",
			NormalizedPath: "address", StripePaths: []string{"address"},
			Required: true, Type: "object",
			Message: "Owner address object is required",
		},
		{
			Field:          "address.address_line_1",
			SourceDBPath:   "business_company_info.owners[{i}].address.address_line_1",
			NormalizedPath: "address.address_line_1",
			StripePaths:    []string{"address.line1"},
			Required:       true, Type: "string", NotBlank: true,
			MaxLength: intPtr(200),
		},
		{
			Field:          "address.city",
			SourceDBPath:   "business_company_info.owners[{i}].address.city",
			NormalizedPath: "address.city",
			StripePaths:    []string{"address.city"},
			Required:       true, Type: "string", NotBlank: true,
			MaxLength: intPtr(100),
		},
		{
			Field:          "address.postcode",
			SourceDBPath:   "business_company_info.owners[{i}].address.postcode",
			NormalizedPath: "address.postcode",
			StripePaths:    []string{"address.postal_code"},
			Required:       true, Type: "string", NotBlank: true,
			MaxLength: intPtr(postCodeMaxLen),
			Custom:    gbPostcodeRule,
		},
	}
}

// gbPostcodeRule enforces the UK postcode format for GB accounts only; other
// countries are left for Stripe to judge.
func gbPostcodeRule(value any, _ any, ctx Context) (bool, string) {
	country := strings.ToUpper(ctx.AccountCountry)
	if country == "" {
		country = "GB"
	}
	if country != "GB" {
		return true, ""
	}
	s, ok := value.(string)
	if !ok {
		return true, ""
	}
	if !patternGBPostcode.MatchString(s) {
		return false, `must be a valid UK postcode (e.g. "HS1 2NF")`
	}
	return true, ""
}

// dobRule accepts a decrypted YYYY-MM-DD date, tolerating a still-encrypted
// value because validation runs before decryption.
func dobRule(value any, _ any, ctx Context) (bool, string) {
	s, ok := value.(string)
	if !ok {
		return true, ""
	}

	// A long non-date string is presumed to be ciphertext, decrypted later in
	// the pipeline.
	if len(s) > 32 && !patternDate.MatchString(s) {
		return true, ""
	}

	m := patternDate.FindStringSubmatch(s)
	if m == nil {
		return false, "must be in YYYY-MM-DD format"
	}

	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])

	if month < 1 || month > 12 {
		return false, "month must be 1–12"
	}
	if day < 1 || day > 31 {
		return false, "day must be 1–31"
	}

	now := ctx.now()
	age := now.Year() - year
	if now.Month() < time.Month(month) ||
		(now.Month() == time.Month(month) && now.Day() < day) {
		age--
	}
	if age < minOwnerAge {
		return false, minOwnerAgeMessage
	}
	if year < 1900 {
		return false, "year must be 1900 or later"
	}
	return true, ""
}

// percentageRule accepts a numeric string or number in the inclusive range
// 0..100.
func percentageRule(value any, _ any, _ Context) (bool, string) {
	switch v := value.(type) {
	case nil:
		return false, "ownership percentage is required"
	case string:
		if strings.TrimSpace(v) == "" {
			return false, "ownership percentage is required"
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return false, "must be a number between 0 and 100"
		}
		if n < 0 || n > 100 {
			return false, "must be between 0 and 100"
		}
		return true, ""
	case float64:
		if v < 0 || v > 100 {
			return false, "must be between 0 and 100"
		}
		return true, ""
	case int:
		if v < 0 || v > 100 {
			return false, "must be between 0 and 100"
		}
		return true, ""
	default:
		return false, "must be a number between 0 and 100"
	}
}
