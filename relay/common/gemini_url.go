package common

import (
	"errors"
	"fmt"
	"strings"
)

// NormalizeGeminiBaseURL removes a configured protocol endpoint while keeping
// a relay's deployment prefix. The caller appends the selected API version once.
func NormalizeGeminiBaseURL(raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	for _, suffix := range []string{"/v1beta/models", "/v1beta", "/v1alpha/models", "/v1alpha", "/v1/models", "/v1/responses", "/v1/chat/completions", "/v1"} {
		if strings.HasSuffix(base, suffix) {
			return strings.TrimRight(strings.TrimSuffix(base, suffix), "/")
		}
	}
	return base
}

// IsSafeGeminiModelPathSegment accepts one inert upstream path segment. Models
// come from the request or channel mapping, so escaping an arbitrary path is not
// sufficient: the upstream may decode it before routing.
func IsSafeGeminiModelPathSegment(segment string) bool {
	segment = strings.TrimSpace(segment)
	if len(segment) == 0 || len(segment) > 128 {
		return false
	}
	dotsOnly := true
	for i := range len(segment) {
		b := segment[i]
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-' || b == '.') {
			return false
		}
		if b != '.' {
			dotsOnly = false
		}
	}
	return !dotsOnly
}

// BuildGeminiModelActionURL keeps MapleAI's configured model API version and
// embedding/Imagen endpoints while applying the native URL path guard.
func BuildGeminiModelActionURL(baseURL, version, model, action string, stream bool) (string, error) {
	base := NormalizeGeminiBaseURL(baseURL)
	if base == "" {
		return "", errors.New("gemini base url is required")
	}
	version = strings.TrimSpace(version)
	model = strings.TrimSpace(model)
	if !IsSafeGeminiModelPathSegment(version) || !IsSafeGeminiModelPathSegment(model) {
		return "", errors.New("invalid gemini version or model for upstream url path")
	}
	switch action {
	case "generateContent", "streamGenerateContent", "countTokens", "embedContent", "batchEmbedContents", "predict":
	default:
		return "", errors.New("unsupported gemini action")
	}
	fullURL := fmt.Sprintf("%s/%s/models/%s:%s", base, version, model, action)
	if stream {
		fullURL += "?alt=sse"
	}
	return fullURL, nil
}
