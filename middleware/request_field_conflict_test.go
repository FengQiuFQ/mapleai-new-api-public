package middleware

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelayRequestControlFieldsHaveOneMeaning(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		rejected   bool
	}{
		{"normal", `{"model":"m","service_tier":"priority","reasoning":{"effort":"high"}}`, false},
		{"duplicate model", `{"model":"cheap","model":"expensive"}`, true},
		{"case variant model", `{"model":"cheap","Model":"expensive"}`, true},
		{"single case variant", `{"MODEL":"expensive"}`, true},
		{"unicode fold variant", `{"model":"m","ſervice_tier":"priority"}`, true},
		{"escaped unicode fold variant", `{"model":"m","\u017ftream":true}`, true},
		{"escaped duplicate", `{"model":"cheap","\u006dodel":"expensive"}`, true},
		{"escaped valid", `{"\u006dodel":"m","reasoning":{"\u0065ffort":"high"}}`, false},
		{"duplicate tier", `{"model":"m","service_tier":"default","\u0073ervice_tier":"priority"}`, true},
		{"same value tier", `{"model":"m","service_tier":"priority","service_tier":"priority"}`, true},
		{"nested effort", `{"model":"m","reasoning":{"effort":"low","effort":"high"}}`, true},
		{"duplicate reasoning object", `{"model":"m","reasoning":{"effort":"low"},"reasoning":{"effort":"high"}}`, true},
		{"nested output effort", `{"model":"m","output_config":{"effort":"low","EFFORT":"high"}}`, true},
		{"nested image count", `{"model":"m","parameters":{"sampleCount":1,"sampleCount":8}}`, true},
		{"gemini count", `{"generationConfig":{"maxOutputTokens":8,"maxOutputTokens":8000}}`, true},
		{"gemini thinking", `{"generationConfig":{"thinkingConfig":{"thinkingBudget":8,"thinkingBudget":8000}}}`, true},
		{"gemini envelope model", `{"generateContentRequest":{"model":"models/a","\u006dodel":"models/b"}}`, true},
		{"gemini envelope case", `{"generateContentRequest":{"Model":"models/a"}}`, true},
		{"gemini envelope thinking", `{"generateContentRequest":{"generationConfig":{"thinkingConfig":{"thinkingBudget":8,"thinkingBudget":8000}}}}`, true},
		{"WS wrapper", `{"type":"response.create","response":{"model":"m","service_tier":"default","service_tier":"priority"}}`, true},
		{"WS duplicate wrapper", `{"type":"response.create","response":{"model":"cheap"},"response":{"model":"expensive"}}`, true},
		{"tool argument JSON", `{"model":"m","input":[{"arguments":{"model":"a","model":"b","service_tier":"x","service_tier":"y"}}]}`, false},
		{"message JSON", `{"model":"m","messages":[{"content":"model","model":"x"},{"content":{"reasoning":{"effort":"a","effort":"b"}}}]}`, false},
		{"long unrelated key", `{"` + strings.Repeat("x", 2048) + `":"value","model":"m"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, chunkSize := range []int{1, 7, len(tc.body)} {
				var observer relayRequestKeyCounter
				for start := 0; start < len(tc.body); start += chunkSize {
					n, err := observer.Write([]byte(tc.body[start:min(start+chunkSize, len(tc.body))]))
					require.NoError(t, err)
					require.Positive(t, n)
				}
				assert.Equal(t, tc.rejected, observer.err != nil, "chunk size %d: %v", chunkSize, observer.err)
			}
		})
	}
}
