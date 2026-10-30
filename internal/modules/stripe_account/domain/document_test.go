package domain

import (
	"testing"
)

func TestResolveDocType(t *testing.T) {
	tests := []struct {
		name         string
		businessType BusinessType
		step         string
		face         string
		expected     string
	}{
		{
			name:         "individual photo id front",
			businessType: BusinessTypeIndividual,
			step:         "Photo Id",
			face:         "front",
			expected:     "identity_document_front",
		},
		{
			name:         "individual photo id back",
			businessType: BusinessTypeIndividual,
			step:         "Photo Id",
			face:         "back",
			expected:     "identity_document_back",
		},
		{
			name:         "individual proof of address",
			businessType: BusinessTypeIndividual,
			step:         "Proof of address",
			face:         "",
			expected:     "address_document_front",
		},
		{
			name:         "company photo id front maps to person identity doc",
			businessType: BusinessTypeCompany,
			step:         "Photo Id",
			face:         "front",
			expected:     "person_identity_document_front",
		},
		{
			name:         "company proof of address back maps to person address back",
			businessType: BusinessTypeCompany,
			step:         "Proof of address",
			face:         "back",
			expected:     "person_address_document_back",
		},
		{
			name:         "company business document",
			businessType: BusinessTypeCompany,
			step:         "business_document",
			face:         "front",
			expected:     "company_document_front",
		},
		{
			name:         "company proof of registration",
			businessType: BusinessTypeCompany,
			step:         "proof_of_registration",
			face:         "",
			expected:     "company_document_front",
		},
		{
			name:         "unknown step",
			businessType: BusinessTypeCompany,
			step:         "Unknown Step",
			face:         "front",
			expected:     "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveDocType(tc.businessType, tc.step, tc.face)
			if got != tc.expected {
				t.Fatalf("expected %q, got %q", tc.expected, got)
			}
		})
	}
}

func TestBuildTrackerKey(t *testing.T) {
	entryOwner := UploadTrackerEntry{
		DocumentType:              "person_identity_document_front",
		SourceOwnerStripePersonID: "person_123",
	}
	if got := BuildTrackerKey(entryOwner); got != "person_identity_document_front::owner::person_123" {
		t.Fatalf("unexpected key for owner: %s", got)
	}

	entryTemp := UploadTrackerEntry{
		DocumentType:          "person_identity_document_front",
		SourceOwnerTempUserID: "tmp_456",
	}
	if got := BuildTrackerKey(entryTemp); got != "person_identity_document_front::owner::temp::tmp_456" {
		t.Fatalf("unexpected key for temp owner: %s", got)
	}

	entryCompany := UploadTrackerEntry{
		DocumentType:        "company_document_front",
		SourceCompanyDocKey: "certificate_of_incorporation",
	}
	if got := BuildTrackerKey(entryCompany); got != "company_document_front::company" {
		t.Fatalf("unexpected key for company doc: %s", got)
	}

	entryPath := UploadTrackerEntry{
		DocumentType: "generic_doc",
		FilePath:     "uploads/test.pdf",
	}
	if got := BuildTrackerKey(entryPath); got != "generic_doc::uploads/test.pdf" {
		t.Fatalf("unexpected key for file path: %s", got)
	}
}

func TestFlatToNested(t *testing.T) {
	flat := map[string]any{
		"identity.business_details.documents.primary_verification.front_back.front": "file_123",
		"identity.business_details.documents.primary_verification.type":             "front_back",
		"person.documents.primary_verification.front_back.front":                    "file_456",
	}

	nested := FlatToNested(flat)

	identity, ok := nested["identity"].(map[string]any)
	if !ok {
		t.Fatalf("expected identity map")
	}
	bDetails, ok := identity["business_details"].(map[string]any)
	if !ok {
		t.Fatalf("expected business_details map")
	}
	docs, ok := bDetails["documents"].(map[string]any)
	if !ok {
		t.Fatalf("expected documents map")
	}
	pv, ok := docs["primary_verification"].(map[string]any)
	if !ok {
		t.Fatalf("expected primary_verification map")
	}
	if pv["type"] != "front_back" {
		t.Errorf("expected type front_back, got %v", pv["type"])
	}
	fb, ok := pv["front_back"].(map[string]any)
	if !ok || fb["front"] != "file_123" {
		t.Errorf("expected front file_123, got %v", fb["front"])
	}

	person, ok := nested["person"].(map[string]any)
	if !ok {
		t.Fatalf("expected person map")
	}
	pDocs := person["documents"].(map[string]any)["primary_verification"].(map[string]any)["front_back"].(map[string]any)
	if pDocs["front"] != "file_456" {
		t.Errorf("expected person front file_456, got %v", pDocs["front"])
	}
}
