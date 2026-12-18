package system_setting

import (
	"embed"
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
)

type LegalSettings struct {
	DefaultDocumentsEnabled bool   `json:"default_documents_enabled"`
	UserAgreement           string `json:"user_agreement"`
	PrivacyPolicy           string `json:"privacy_policy"`
	AcceptableUsePolicy     string `json:"acceptable_use_policy"`
	RefundPolicy            string `json:"refund_policy"`
	Disclaimer              string `json:"disclaimer"`
	DataProcessing          string `json:"data_processing"`
	BusinessStatement       string `json:"business_statement"`
	SupportedRegions        string `json:"supported_regions"`
}

//go:embed legal/*.md
var legalDocuments embed.FS

var legalDocumentIDs = []string{"terms", "privacy", "aup", "refund", "disclaimer", "dpa", "compliance", "supported-regions"}

type LegalDocument struct {
	ID        string `json:"id"`
	Content   string `json:"content"`
	Locale    string `json:"locale"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Builtin   bool   `json:"builtin"`
}

// Document resolves only catalog entries; arbitrary paths never reach embed.FS.
// Existing configured documents remain authoritative in every language.
func (s *LegalSettings) Document(id, language string) (LegalDocument, bool) {
	var content string
	switch id {
	case "terms", "user-agreement", "terms-of-service":
		id, content = "terms", s.UserAgreement
	case "privacy", "privacy-policy":
		id, content = "privacy", s.PrivacyPolicy
	case "aup", "acceptable-use-policy":
		id, content = "aup", s.AcceptableUsePolicy
	case "refund", "refund-policy":
		id, content = "refund", s.RefundPolicy
	case "disclaimer":
		content = s.Disclaimer
	case "dpa":
		content = s.DataProcessing
	case "compliance":
		content = s.BusinessStatement
	case "supported-regions":
		content = s.SupportedRegions
	default:
		return LegalDocument{}, false
	}
	document := LegalDocument{ID: id, Content: strings.TrimSpace(content)}
	if document.Content != "" {
		return document, true
	}
	if !s.DefaultDocumentsEnabled {
		return LegalDocument{}, false
	}
	document.Locale = "en"
	if language == "" || strings.HasPrefix(strings.ToLower(language), "zh") {
		document.Locale = "zh"
	}
	body, err := legalDocuments.ReadFile("legal/" + id + "." + document.Locale + ".md")
	if err != nil {
		return LegalDocument{}, false
	}
	document.Content = strings.TrimSpace(string(body))
	document.Builtin = true
	document.UpdatedAt = "2026-12-12"
	if id == "supported-regions" {
		document.UpdatedAt = "2026-12-18"
	}
	return document, true
}

func (s *LegalSettings) EnabledDocuments() []string {
	ids := make([]string, 0, len(legalDocumentIDs))
	for _, id := range legalDocumentIDs {
		if _, ok := s.Document(id, "zh"); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

var defaultLegalSettings = LegalSettings{
	UserAgreement: "",
	PrivacyPolicy: "",
}

func init() {
	config.GlobalConfig.Register("legal", &defaultLegalSettings)
}

func GetLegalSettings() *LegalSettings {
	return &defaultLegalSettings
}
