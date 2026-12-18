package system_setting

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLegalDocumentsRequireOptInAndKeepConfiguredContent(t *testing.T) {
	settings := LegalSettings{PrivacyPolicy: "  Custom privacy  "}
	if ids := settings.EnabledDocuments(); len(ids) != 1 || ids[0] != "privacy" {
		t.Fatalf("only configured privacy should be enabled: %v", ids)
	}
	settings.DefaultDocumentsEnabled = true
	for _, language := range []string{"zhCN", "zhTW", "en", "fr", "ja", "ru", "vi"} {
		document, ok := settings.Document("privacy", language)
		if !ok || document.Content != "Custom privacy" || document.Builtin || document.UpdatedAt != "" {
			t.Fatalf("custom policy lost priority for %s", language)
		}
	}
}

func TestLegalDocumentCatalogHasBothLanguagesAndSafeResolution(t *testing.T) {
	settings := LegalSettings{DefaultDocumentsEnabled: true}
	if len(settings.EnabledDocuments()) != 8 {
		t.Fatal("all eight built-in documents must be available")
	}
	for _, id := range settings.EnabledDocuments() {
		updatedAt := "2026-12-12"
		if id == "supported-regions" {
			updatedAt = "2026-12-18"
		}
		for _, language := range []string{"zh", "en"} {
			t.Run(id+"/"+language, func(t *testing.T) {
				document, ok := settings.Document(id, language)
				if !ok || document.ID != id || document.Locale != language || !document.Builtin || document.UpdatedAt != updatedAt {
					t.Fatalf("missing catalog document: %s/%s", id, language)
				}
				if !strings.Contains(document.Content, "@MapleAI_Dev") || !strings.Contains(document.Content, "## ") {
					t.Fatal("document needs actual sections and a support contact")
				}
			})
		}
	}
	for _, id := range []string{"../legal.go", "terms.en.md", "unknown", "", "TERMS"} {
		if _, ok := settings.Document(id, "zh"); ok {
			t.Fatalf("unexpected catalog entry accepted: %q", id)
		}
	}
	for alias, canonical := range map[string]string{"user-agreement": "terms", "terms-of-service": "terms", "privacy-policy": "privacy", "refund-policy": "refund", "acceptable-use-policy": "aup"} {
		document, ok := settings.Document(alias, "en")
		if !ok || document.ID != canonical {
			t.Fatalf("legacy alias not resolved: %s", alias)
		}
	}
	if document, _ := settings.Document("terms", "fr"); document.Locale != "en" {
		t.Fatal("non-Chinese locales must receive the English document")
	}
}

func TestLegalSupportedRegionsExplicitlyListsExclusionsAndRejectedRequests(t *testing.T) {
	settings := LegalSettings{DefaultDocumentsEnabled: true}
	for language, required := range map[string][]string{
		"zh": {"中国大陆", "中国香港", "中国澳门", "缅甸", "请求将被拒绝"},
		"en": {"Mainland China", "Hong Kong", "Macao", "Myanmar", "will be rejected"},
	} {
		document, ok := settings.Document("supported-regions", language)
		require.True(t, ok, "supported region policy is missing for %s", language)
		for _, phrase := range required {
			assert.Contains(t, document.Content, phrase, "%s policy is missing %q", language, phrase)
		}
	}
}

func TestLegalSettingsRoundTripThroughExistingOptionRegistry(t *testing.T) {
	settings := LegalSettings{}
	manager := config.NewConfigManager()
	manager.Register("legal", &settings)
	if err := manager.LoadFromDB(map[string]string{"legal.default_documents_enabled": "true", "legal.refund_policy": "Custom refund"}); err != nil {
		t.Fatal(err)
	}
	if !settings.DefaultDocumentsEnabled || settings.RefundPolicy != "Custom refund" {
		t.Fatal("new settings must use the existing option persistence contract")
	}
	exported := manager.ExportAllConfigs()
	if exported["legal.default_documents_enabled"] != "true" || exported["legal.refund_policy"] != "Custom refund" {
		t.Fatal("legal settings export did not retain the custom content")
	}
}
