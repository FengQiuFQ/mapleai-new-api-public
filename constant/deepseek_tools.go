package constant

import "strings"

const (
	DeepSeekToolsSearchModel = "deepseek-tools-search"
	DeepSeekToolsFetchModel  = "deepseek-tools-fetch"
)

// CanonicalDeepSeekToolModel names the endpoint for display without changing a
// stored channel route, Key allowlist, or its existing billing configuration.
func CanonicalDeepSeekToolModel(model string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case DeepSeekSearchModel, DeepSeekToolsSearchModel:
		return DeepSeekToolsSearchModel, true
	case DeepSeekFetchModel, DeepSeekToolsFetchModel:
		return DeepSeekToolsFetchModel, true
	case "deepseek-asr", DeepSeekASRModel:
		return DeepSeekASRModel, true
	case "deepseek-tts", DeepSeekTTSModel:
		return DeepSeekTTSModel, true
	case "deepseek-ocr", DeepSeekOCRModel:
		return DeepSeekOCRModel, true
	default:
		return model, false
	}
}

func DeepSeekToolModelAliases(model string) []string {
	canonical, ok := CanonicalDeepSeekToolModel(model)
	if !ok {
		return []string{model}
	}
	switch canonical {
	case DeepSeekToolsSearchModel:
		return []string{canonical, DeepSeekSearchModel}
	case DeepSeekToolsFetchModel:
		return []string{canonical, DeepSeekFetchModel}
	case DeepSeekASRModel:
		return []string{canonical, "deepseek-asr"}
	case DeepSeekTTSModel:
		return []string{canonical, "deepseek-tts"}
	case DeepSeekOCRModel:
		return []string{canonical, "deepseek-ocr"}
	default:
		return []string{canonical}
	}
}
