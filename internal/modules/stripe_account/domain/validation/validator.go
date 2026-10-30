package validation

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Failure is a single rule violation.
type Failure struct {
	Field           string   `json:"field"`
	SourceDBPath    string   `json:"source_db_path"`
	NormalizedKey   string   `json:"normalized_key"`
	StripePaths     []string `json:"stripe_paths"`
	OwnerID         *string  `json:"owner_id"`
	OwnerTempUserID *string  `json:"owner_temp_user_id_flag"`
	OwnerName       *string  `json:"owner_name"`
	OwnerEmail      *string  `json:"owner_email"`
	OwnerIndex      *int     `json:"owner_index"`
	Rule            string   `json:"rule"`
	Message         string   `json:"message"`
	// Value is omitted when the field was absent, so the key stays out of the
	// response.
	Value *string `json:"value,omitempty"`
}

// Result mirrors the validator's response shape.
type Result struct {
	Valid      bool       `json:"valid"`
	ErrorCount int        `json:"error_count"`
	Errors     []*Failure `json:"errors"`
}

// Payload is the validated subject, a generic map so the validator stays
// independent of the presentation DTOs. It is an alias, not a defined type:
// getByPath asserts to map[string]any, which a distinct type would fail.
type Payload = map[string]any

// OwnerPayload is one entry of directors_data.
type OwnerPayload = map[string]any

// maxValueLen truncates the echoed offending value so a large payload cannot
// bloat the response.
const maxValueLen = 120

// truncate renders a value for the error response. Non-strings are JSON-encoded
// rather than formatted with %v, so objects and arrays render as JSON instead of
// Go map syntax. nil becomes "null".
func truncate(value any) string {
	var s string
	switch v := value.(type) {
	case nil:
		s = "null"
	case string:
		s = v
	case json.RawMessage:
		s = string(v)
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			s = fmt.Sprintf("%v", v)
		} else {
			s = string(encoded)
		}
	}
	if utf8.RuneCountInString(s) > maxValueLen {
		return string([]rune(s)[:maxValueLen]) + "…"
	}
	return s
}

// getByPath resolves a dotted path.
func getByPath(obj any, path string) any {
	if obj == nil || path == "" {
		return nil
	}
	var current any = obj
	for _, key := range strings.Split(path, ".") {
		m, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current, ok = m[key]
		if !ok {
			return nil
		}
	}
	return current
}

func isPresent(value any) bool {
	if value == nil {
		return false
	}
	// Only nil is absent; a typed nil inside an interface counts as present.
	return true
}

// isBlankString reports a whitespace-only string.
func isBlankString(value any) bool {
	s, ok := value.(string)
	return ok && strings.TrimSpace(s) == ""
}

// typeName reports the JavaScript-equivalent typeof for a value.
func typeName(value any) string {
	switch value.(type) {
	case nil:
		return "undefined"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, float32, int, int32, int64:
		return "number"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	default:
		return "object"
	}
}

// runRule evaluates one rule and returns the first failure.
func runRule(rule Rule, value any, full any, ctx Context) *Failure {
	if rule.Required && !isPresent(value) {
		return newFailure(rule, ruleRequired,
			orDefault(rule.Message, rule.Field+" is required"))
	}
	// An absent, non-required value short-circuits the remaining checks.
	if !isPresent(value) {
		return nil
	}

	if rule.NotBlank && isBlankString(value) {
		return newFailure(rule, ruleNotBlank,
			orDefault(rule.Message, rule.Field+" cannot be empty or whitespace"))
	}

	if rule.Type != "" {
		expected := rule.Type
		actual := typeName(value)

		typeOK := false
		switch expected {
		case "array":
			typeOK = actual == "array"
		case "object":
			typeOK = actual == "object"
		case "string":
			typeOK = actual == "string"
		case "number":
			typeOK = actual == "number"
		case "boolean":
			typeOK = actual == "boolean"
		}
		if !typeOK {
			return newFailure(rule, ruleType, orDefault(rule.Message,
				fmt.Sprintf("%s must be of type %s (got %s)", rule.Field, expected, actual)))
		}
	}

	if len(rule.Enum) > 0 && !contains(rule.Enum, fmt.Sprintf("%v", value)) {
		return newFailure(rule, ruleEnum, orDefault(rule.Message,
			fmt.Sprintf("%s must be one of: %s", rule.Field, strings.Join(rule.Enum, ", "))))
	}

	length, hasLength := valueLength(value)
	if rule.MinLength != nil && hasLength && length < *rule.MinLength {
		return newFailure(rule, ruleMinLength, orDefault(rule.Message,
			fmt.Sprintf("%s must be at least %d characters", rule.Field, *rule.MinLength)))
	}
	if rule.MaxLength != nil && hasLength && length > *rule.MaxLength {
		return newFailure(rule, ruleMaxLength, orDefault(rule.Message,
			fmt.Sprintf("%s must be at most %d characters", rule.Field, *rule.MaxLength)))
	}

	if rule.Pattern != nil {
		if s, ok := value.(string); ok && !rule.Pattern.MatchString(s) {
			return newFailure(rule, rulePattern,
				orDefault(rule.PatternMessage, orDefault(rule.Message,
					rule.Field+" format is invalid")))
		}
	}

	// Custom runs last so the cheaper checks short-circuit first.
	if rule.Custom != nil {
		ok, message := rule.Custom(value, full, ctx)
		if !ok {
			return newFailure(rule, ruleCustom,
				orDefault(message, orDefault(rule.Message, rule.Field+" is invalid")))
		}
	}

	return nil
}

func newFailure(rule Rule, kind, message string) *Failure {
	return &Failure{
		Field:         rule.Field,
		SourceDBPath:  rule.SourceDBPath,
		NormalizedKey: rule.NormalizedPath,
		StripePaths:   rule.StripePaths,
		Rule:          kind,
		Message:       message,
	}
}

// valueLength returns the length used by min/max checks for strings and arrays.
func valueLength(value any) (int, bool) {
	switch v := value.(type) {
	case string:
		return utf8.RuneCountInString(v), true
	case []any:
		return len(v), true
	default:
		return 0, false
	}
}

func orDefault(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// buildFailure attaches the owner context and the offending value.
func buildFailure(rule Rule, value any, failure *Failure, ownerIndex *int, identity ownerIdentity) *Failure {
	if ownerIndex == nil {
		setFailureValue(failure, value)
		return failure
	}

	idx := *ownerIndex
	sourcePath := strings.ReplaceAll(rule.SourceDBPath, "{i}", fmt.Sprintf("%d", idx))
	normalizedKey := fmt.Sprintf("directors_data[%d].%s", idx, rule.NormalizedPath)

	failure.SourceDBPath = sourcePath
	failure.NormalizedKey = normalizedKey
	failure.OwnerIndex = &idx
	setFailureValue(failure, value)

	// owner_id prefers the temp user id, then the email.
	if identity.TempUserID != "" || identity.Email != "" {
		failure.OwnerID = strPtr(firstNonEmpty(identity.TempUserID, identity.Email))
	}
	if identity.TempUserID != "" {
		failure.OwnerTempUserID = strPtr(identity.TempUserID)
	}
	if identity.Name != "" {
		failure.OwnerName = strPtr(identity.Name)
	}
	if identity.Email != "" {
		failure.OwnerEmail = strPtr(identity.Email)
	}
	return failure
}

// setFailureValue records the value, leaving it absent when the field was
// missing.
func setFailureValue(failure *Failure, value any) {
	if value == nil {
		return
	}
	failure.Value = strPtr(truncate(value))
}

type ownerIdentity struct {
	TempUserID string
	Name       string
	Email      string
}

func strPtr(s string) *string { return &s }

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// extractOwnerIdentity derives identifiers for the frontend to locate the right
// owner row.
func extractOwnerIdentity(owner OwnerPayload) ownerIdentity {
	if owner == nil {
		return ownerIdentity{}
	}
	identity := ownerIdentity{
		TempUserID: stringOf(owner["temp_user_id_flag"]),
		Email:      stringOf(owner["email"]),
	}
	if name := stringOf(owner["name"]); name != "" {
		identity.Name = name
	} else {
		// Synthesise the name from the parts.
		identity.Name = strings.TrimSpace(strings.Join([]string{
			stringOf(owner["fname"]), stringOf(owner["lname"]),
		}, " "))
	}
	return identity
}

func stringOf(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}

// Validate runs the full account and owner rule set, collecting all failures so
// the frontend can highlight every bad field in one pass.
func Validate(payload Payload, now time.Time) Result {
	if now.IsZero() {
		now = time.Now()
	}

	if payload == nil {
		return Result{
			Valid:      false,
			ErrorCount: 1,
			Errors: []*Failure{{
				Field: "(payload)", SourceDBPath: "(none)", NormalizedKey: "(root)",
				StripePaths: []string{}, Rule: ruleRequired,
				Message: "Payload is missing or not an object",
				Value:   strPtr(truncate(payload)),
			}},
		}
	}

	businessType := stringOf(payload["company_type"])
	if businessType == "" {
		businessType = stringOf(payload["business_type"])
	}
	if businessType == "" {
		businessType = "individual"
	}

	ctx := Context{AccountCountry: stringOf(payload["country"]), Now: now}
	if ctx.AccountCountry == "" {
		ctx.AccountCountry = "GB"
	}

	// Non-nil so the JSON contract is [] rather than null, matching the
	// original response.
	failures := []*Failure{}

	// Account-level rules.
	for _, rule := range AccountSchema() {
		if len(rule.BusinessTypes) > 0 && !contains(rule.BusinessTypes, businessType) {
			continue
		}
		value := getByPath(payload, rule.NormalizedPath)
		if failure := runRule(rule, value, payload, ctx); failure != nil {
			failures = append(failures, buildFailure(rule, value, failure, nil, ownerIdentity{}))
		}
	}

	directors, _ := payload["directors_data"].([]any)

	switch businessType {
	case "company":
		for i, raw := range directors {
			owner, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			idx := i
			identity := extractOwnerIdentity(owner)
			for _, rule := range PersonSchema() {
				value := getByPath(owner, rule.NormalizedPath)
				if failure := runRule(rule, value, owner, ctx); failure != nil {
					failures = append(failures, buildFailure(rule, value, failure, &idx, identity))
				}
			}
		}

	case "individual":
		// For an individual account the main owner becomes identity.individual.
		var mainOwner map[string]any
		for _, raw := range directors {
			owner, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if isMain, ok := owner["main_owner"].(bool); ok && isMain {
				mainOwner = owner
				break
			}
			if mainOwner == nil {
				mainOwner = owner
			}
		}
		if mainOwner == nil {
			failures = append(failures, &Failure{
				Field:         "directors_data",
				SourceDBPath:  "business_company_info.owners",
				NormalizedKey: "directors_data",
				StripePaths:   []string{"identity.individual"},
				Rule:          ruleRequired,
				Message:       "Individual account requires at least one owner record",
			})
		} else {
			identity := extractOwnerIdentity(mainOwner)
			zero := 0
			for _, rule := range PersonSchema() {
				value := getByPath(mainOwner, rule.NormalizedPath)
				if failure := runRule(rule, value, mainOwner, ctx); failure != nil {
					failures = append(failures, buildFailure(rule, value, failure, &zero, identity))
				}
			}
		}
	}

	return Result{
		Valid:      len(failures) == 0,
		ErrorCount: len(failures),
		Errors:     failures,
	}
}

// Fields returns the distinct field names that failed, for logging.
func (r Result) Fields() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range r.Errors {
		if !seen[f.Field] {
			seen[f.Field] = true
			out = append(out, f.Field)
		}
	}
	return out
}

// HasField reports whether a specific field failed.
func (r Result) HasField(field string) bool {
	for _, f := range r.Errors {
		if f.Field == field {
			return true
		}
	}
	return false
}
