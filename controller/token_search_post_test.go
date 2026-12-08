package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestSearchTokensPOSTBodyMasksAndFilters(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	raw := strings.Repeat("S", 48)
	token := &model.Token{UserId: 1, Key: raw, Name: "body-match", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true, Group: "default"}
	require.NoError(t, token.Insert())
	seedToken(t, db, 2, "other-user", strings.Repeat("O", 48))
	ctx, recorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/search?token=ignored-query-secret&keyword=no-match", map[string]any{"token": "sk-" + raw, "keyword": "body-match", "p": 1, "size": 10, "status": common.TokenStatusEnabled, "group": "default"}, 1)
	ctx.Set("group", "default")
	SearchTokens(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	response := decodeAPIResponse(t, recorder)
	require.True(t, response.Success, recorder.Body.String())
	var page struct {
		Total    int                 `json:"total"`
		Page     int                 `json:"page"`
		PageSize int                 `json:"page_size"`
		Items    []tokenResponseItem `json:"items"`
	}
	require.NoError(t, common.Unmarshal(response.Data, &page))
	require.Equal(t, 1, page.Total)
	require.Equal(t, 1, page.Page)
	require.Equal(t, 10, page.PageSize)
	require.Len(t, page.Items, 1)
	require.Equal(t, token.Id, page.Items[0].ID)
	require.Equal(t, token.GetMaskedKey(), page.Items[0].Key)
	require.NotContains(t, recorder.Body.String(), raw)
	require.NotContains(t, ctx.Request.URL.String(), raw, "POST body must stay out of the request URI")
	ctx, recorder = newAuthenticatedContext(t, http.MethodPost, "/api/token/search", map[string]any{"p": 0, "size": 500, "group": ""}, 1)
	ctx.Set("group", "default")
	SearchTokens(ctx)
	response = decodeAPIResponse(t, recorder)
	require.True(t, response.Success)
	require.NoError(t, common.Unmarshal(response.Data, &page))
	require.Equal(t, 1, page.Page)
	require.Equal(t, 100, page.PageSize)
}

func TestSearchTokensPOSTRejectsMalformedAndOversizedBodies(t *testing.T) {
	setupTokenControllerTestDB(t)
	for _, body := range []string{"", `null`, `[]`, `{`, `{} {}`, `{"status":0}`, `{"status":"enabled"}`, `{"p":9223372036854775807,"size":100}`, `{"keyword":"` + strings.Repeat("x", 17<<10) + `"}`} {
		ctx, recorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/search", nil, 1)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/token/search", strings.NewReader(body))
		SearchTokens(ctx)
		require.Equal(t, http.StatusBadRequest, recorder.Code)
		response := decodeAPIResponse(t, recorder)
		require.False(t, response.Success)
	}
}
