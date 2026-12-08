package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func runModelPreview(t *testing.T, request fetchModelsRequest) (bool, string, []string) {
	t.Helper()
	body, err := common.Marshal(request)
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	FetchModels(ctx)
	var response struct {
		Success bool     `json:"success"`
		Message string   `json:"message"`
		Data    []string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.NotContains(t, recorder.Body.String(), "stored-preview-key")
	return response.Success, response.Message, response.Data
}

func TestFetchModelsOrdinaryEditUsesUnsavedConnectionWithoutSaving(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	headers := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers <- r.Header.Clone()
		_, _ = w.Write([]byte(`{"data":[{"id":"edited-model"}]}`))
	}))
	defer server.Close()
	originalURL := "http://127.0.0.1:1"
	originalHeader := `{"X-Previous":"old"}`
	saved := &model.Channel{Type: constant.ChannelTypeOpenAI, Name: "preview", Key: "stored-preview-key", BaseURL: &originalURL, HeaderOverride: &originalHeader, Models: "original-model", Group: "default"}
	saved.SetSetting(dto.ChannelSettings{Proxy: "http://127.0.0.1:1"})
	require.NoError(t, db.Create(saved).Error)
	previewURL := server.URL
	previewHeader := `{"X-Preview":"new"}`
	empty := ""
	success, message, models := runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id, Type: constant.ChannelTypeOpenAI, Key: "typed-preview-key", BaseURL: &previewURL, HeaderOverride: &previewHeader, Proxy: &empty})
	require.True(t, success, message)
	require.Equal(t, []string{"edited-model"}, models)
	received := <-headers
	require.Equal(t, "Bearer typed-preview-key", received.Get("Authorization"))
	require.Equal(t, "new", received.Get("X-Preview"))
	require.Empty(t, received.Get("X-Previous"))
	var stored model.Channel
	require.NoError(t, db.First(&stored, saved.Id).Error)
	require.Equal(t, "stored-preview-key", stored.Key)
	require.Equal(t, originalURL, stored.GetBaseURL())
	require.Equal(t, originalHeader, *stored.HeaderOverride)
	require.Equal(t, "http://127.0.0.1:1", stored.GetSetting().Proxy)
	require.Equal(t, "original-model", stored.Models)
}

func TestFetchModelsEditReusesSavedKeyOnlyForSameDestination(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, "Bearer stored-preview-key", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":[{"id":"saved-model"}]}`))
	}))
	defer server.Close()
	savedURL := server.URL
	saved := &model.Channel{Type: constant.ChannelTypeOpenAI, Name: "preview", Key: "stored-preview-key", BaseURL: &savedURL, Models: "original-model", Group: "default"}
	require.NoError(t, db.Create(saved).Error)
	success, message, models := runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id, Type: constant.ChannelTypeOpenAI, BaseURL: &savedURL})
	require.True(t, success, message)
	require.Equal(t, []string{"saved-model"}, models)
	require.EqualValues(t, 1, calls.Load())
	changedURL := "http://127.0.0.1:2"
	success, message, _ = runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id, Type: constant.ChannelTypeOpenAI, BaseURL: &changedURL})
	require.False(t, success)
	require.Contains(t, message, "API key")
	require.EqualValues(t, 1, calls.Load())
	success, message, _ = runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id, Type: constant.ChannelTypeAnthropic, BaseURL: &savedURL})
	require.False(t, success)
	require.Contains(t, message, "API key")
	require.EqualValues(t, 1, calls.Load())
}

func TestModelPreviewDestinationMatchesOnlyTheSameEndpoint(t *testing.T) {
	base, err := modelPreviewDestination("https://UPSTREAM.example/v1/", constant.ChannelTypeOpenAI, "")
	require.NoError(t, err)
	same, err := modelPreviewDestination("https://upstream.example:443/v1", constant.ChannelTypeOpenAI, "")
	require.NoError(t, err)
	require.Equal(t, base, same)
	for _, changed := range []string{"http://upstream.example/v1", "https://upstream.example:8443/v1", "https://upstream.example/other-tenant", "https://upstream.example/v1?tenant=other"} {
		destination, err := modelPreviewDestination(changed, constant.ChannelTypeOpenAI, "")
		require.NoError(t, err)
		require.NotEqual(t, base, destination)
	}
	for _, invalid := range []string{"/v1", "https://user:password@upstream.example/v1", "file:///etc/hosts", "://"} {
		_, err := modelPreviewDestination(invalid, constant.ChannelTypeOpenAI, "")
		require.Error(t, err)
	}
}

func TestFetchModelsSavedMultiKeyPreviewDoesNotAdvancePolling(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer enabled-preview-key", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":[{"id":"saved-model"}]}`))
	}))
	defer server.Close()
	baseURL := server.URL
	saved := &model.Channel{Type: constant.ChannelTypeOpenAI, Name: "multi preview", Key: "disabled-preview-key\nenabled-preview-key", BaseURL: &baseURL, Models: "original-model", Group: "default"}
	saved.ChannelInfo = model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling, MultiKeyPollingIndex: 0, MultiKeyStatusList: map[int]int{0: common.ChannelStatusManuallyDisabled, 1: common.ChannelStatusEnabled}}
	require.NoError(t, db.Create(saved).Error)
	success, message, _ := runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id, Type: constant.ChannelTypeOpenAI, BaseURL: &baseURL})
	require.True(t, success, message)
	var stored model.Channel
	require.NoError(t, db.First(&stored, saved.Id).Error)
	require.Equal(t, saved.ChannelInfo, stored.ChannelInfo)
	require.Equal(t, saved.Key, stored.Key)
}

func TestChannelModelPreviewRejectsInvalidUnsavedOverrides(t *testing.T) {
	setupModelListControllerTestDB(t)
	badHeader, badProxy := `["not-an-object"]`, "file:///proxy"
	_, err := buildChannelModelPreviewChannel(fetchModelsRequest{Type: constant.ChannelTypeOpenAI, Key: "typed-key", HeaderOverride: &badHeader})
	require.ErrorContains(t, err, "header_override")
	_, err = buildChannelModelPreviewChannel(fetchModelsRequest{Type: constant.ChannelTypeOpenAI, Key: "typed-key", Proxy: &badProxy})
	require.ErrorContains(t, err, "proxy")
	_, err = buildChannelModelPreviewChannel(fetchModelsRequest{ChannelID: 999999})
	require.Error(t, err)
	// Codex credentials are a whole JSON document, rather than key lines.
	credential := "{\n  \"access_token\": \"typed-token\"\n}"
	preview, err := buildChannelModelPreviewChannel(fetchModelsRequest{Type: constant.ChannelTypeCodex, Key: credential})
	require.NoError(t, err)
	require.Equal(t, credential, preview.Key)
}

func TestChannelModelPreviewPreservesSavedPluginDestination(t *testing.T) {
	setupChannelGapsTest(t)
	registerChannelGapsPlugin(t, "gaps-saved-preview", `export const meta = {apiVersion: 1, key: "%KEY%", name: "Preview", version: "1.0.0", author: {name: "Test"}, baseUrl: "https://plugin-preview.example", models: ["plugin-model"], relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/chat"}]};`)
	saved := &model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "plugin preview", Key: "stored-preview-key", Group: "default", Models: "original-model"}
	saved.SetSetting(dto.ChannelSettings{TaskPluginKey: "gaps-saved-preview"})
	require.NoError(t, model.DB.Create(saved).Error)
	preview, err := buildChannelModelPreviewChannel(fetchModelsRequest{ChannelID: saved.Id})
	require.NoError(t, err)
	require.Equal(t, "https://plugin-preview.example", preview.GetBaseURL())
	require.Equal(t, "stored-preview-key", preview.Key)
	require.Equal(t, "gaps-saved-preview", preview.GetSetting().TaskPluginKey)
}

func TestFetchModelsAdvancedPreviewCannotRedirectStoredKeyThroughRouteOrHost(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	var callsA, callsB atomic.Int32
	serverA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsA.Add(1)
		require.Equal(t, "Bearer stored-preview-key", r.Header.Get("Authorization"))
		require.Equal(t, "separate-stored-header-secret", r.Header.Get("X-Private-Token"))
		_, _ = w.Write([]byte(`{"data":[{"id":"original-model"}]}`))
	}))
	defer serverA.Close()
	serverB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsB.Add(1)
		require.Equal(t, "Bearer typed-preview-key", r.Header.Get("Authorization"))
		require.Empty(t, r.Header.Get("X-Private-Token"))
		_, _ = w.Write([]byte(`{"data":[{"id":"new-model"}]}`))
	}))
	defer serverB.Close()
	saved := newAdvancedCustomModelListChannel(serverA.URL, "stored-preview-key", "/models", nil)
	saved.Name, saved.Group, saved.Models = "preview route", "default", "original-model"
	storedHeader := `{"X-Private-Token":"separate-stored-header-secret"}`
	saved.HeaderOverride = &storedHeader
	require.NoError(t, db.Create(saved).Error)
	originalSettings := saved.OtherSettings
	success, message, _ := runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id})
	require.True(t, success, message)
	require.EqualValues(t, 1, callsA.Load())
	changed := dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{IncomingPath: dto.AdvancedCustomModelListPath, UpstreamPath: serverB.URL + "/models", Converter: "none"}}}
	raw, err := common.Marshal(changed)
	require.NoError(t, err)
	previewConfig := string(raw)
	success, message, _ = runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id, AdvancedCustom: &previewConfig})
	require.False(t, success)
	require.Contains(t, message, "API key")
	require.Zero(t, callsB.Load(), "the changed model route must receive no stored credential")
	changedHost := `{"Host":"other-tenant.example"}`
	success, message, _ = runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id, HeaderOverride: &changedHost})
	require.False(t, success)
	require.Contains(t, message, "API key")
	require.EqualValues(t, 1, callsA.Load(), "a changed effective Host must not reuse the stored credential")
	success, message, models := runModelPreview(t, fetchModelsRequest{ChannelID: saved.Id, AdvancedCustom: &previewConfig, Key: "typed-preview-key"})
	require.True(t, success, message)
	require.Equal(t, []string{"new-model"}, models)
	require.EqualValues(t, 1, callsB.Load())
	var stored model.Channel
	require.NoError(t, db.First(&stored, saved.Id).Error)
	require.Equal(t, originalSettings, stored.OtherSettings)
	require.Equal(t, "stored-preview-key", stored.Key)
	require.Equal(t, storedHeader, *stored.HeaderOverride)
	require.Equal(t, "original-model", stored.Models)
}

func TestChannelModelPreviewDoesNotRepairMalformedPersistedSettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	baseURL := "https://preview.example"
	for _, field := range []string{"setting", "settings"} {
		t.Run(field, func(t *testing.T) {
			saved := &model.Channel{Type: constant.ChannelTypeOpenAI, Name: "malformed preview", Key: "stored-preview-key", BaseURL: &baseURL, Group: "default"}
			require.NoError(t, db.Create(saved).Error)
			require.NoError(t, db.Model(saved).Update(field, "malformed-json").Error)
			_, err := buildChannelModelPreviewChannel(fetchModelsRequest{ChannelID: saved.Id})
			require.Error(t, err)
			var stored string
			require.NoError(t, db.Model(&model.Channel{}).Select(field).Where("id = ?", saved.Id).Scan(&stored).Error)
			require.Equal(t, "malformed-json", stored)
		})
	}
}
