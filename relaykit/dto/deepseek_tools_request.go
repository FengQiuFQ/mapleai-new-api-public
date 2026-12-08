package dto

import (
	"encoding/json"
	"net/http"

	"github.com/QuantumNous/new-api/relaykit/types"
)

// DeepSeekToolsRequest carries a native DeepSeek tool request. Model holds the
// selected routing and billing name. RawBody preserves JSON fields, while
// multipart media uploads stay in the host's body storage.
type DeepSeekToolsRequest struct {
	Model   string          `json:"model,omitempty"`
	RawBody json.RawMessage `json:"-"`
	// Media endpoints carry measured units, not estimated token counts.
	MediaKind      string  `json:"-"`
	MediaUsageKey  string  `json:"-"`
	EstimatedUnits float64 `json:"-"`
}

func (r *DeepSeekToolsRequest) GetTokenCountMeta() *types.TokenCountMeta {
	if r.MediaKind != "" {
		return &types.TokenCountMeta{}
	}
	return &types.TokenCountMeta{
		CombineText: string(r.RawBody),
		TokenType:   types.TokenTypeTokenizer,
	}
}

func (r *DeepSeekToolsRequest) IsStream(_ *http.Request) bool {
	return false
}

func (r *DeepSeekToolsRequest) SetModelName(modelName string) {
	if modelName != "" {
		r.Model = modelName
	}
}
