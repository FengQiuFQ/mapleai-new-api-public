package model

import "strings"

// Official publisher namespaces identify the model brand, rather than the
// platform hosting an OpenAI-compatible deployment. Values reuse pricing's
// public family and icon registry; no channel names or credentials are read.
var publicModelNamespaces = map[string]string{
	"openai":      "gpt",
	"anthropic":   "claude",
	"google":      "gemini",
	"minimaxai":   "minimax",
	"qwen":        "qwen",
	"deepseek-ai": "deepseek",
	"meta-llama":  "llama",
	"mistralai":   "mistral",
	"moonshotai":  "kimi",
	"thudm":       "chatglm",
	"zai-org":     "glm-",
	"cohereforai": "command",
	"01-ai":       "yi",
	"jinaai":      "jina",
}

// PublicModelVendor resolves only explicit publisher namespaces and public
// model-family prefixes. Unknown/private aliases remain unclassified. This is
// brand attribution, not evidence that a model revision or its specs exist.
func PublicModelVendor(modelName string) (Vendor, bool) {
	name := strings.ToLower(strings.TrimSpace(modelName))
	vendorName := ""
	if namespace, remainder, namespaced := strings.Cut(name, "/"); namespaced {
		if remainder == "" || strings.Contains(remainder, "/") {
			return Vendor{}, false
		}
		if namespace == "microsoft" {
			vendorName = "Microsoft"
		} else {
			vendorName = defaultVendorRules[publicModelNamespaces[namespace]]
		}
	} else {
		longest := 0
		for family, vendor := range defaultVendorRules {
			if len(family) <= longest || !strings.HasPrefix(name, family) {
				continue
			}
			// A family ends at a separator or numeric version. Arbitrary
			// substrings and names such as "my-gpt-proxy" are not brands.
			if len(name) > len(family) && !strings.HasSuffix(family, "-") {
				next := name[len(family)]
				if next != '-' && next != '_' && next != '.' && next != ':' && (next < '0' || next > '9') {
					continue
				}
			}
			vendorName, longest = vendor, len(family)
		}
	}
	if vendorName == "" {
		return Vendor{}, false
	}
	return Vendor{Name: vendorName, Icon: getDefaultVendorIcon(vendorName), Status: 1}, true
}
