package router

import (
	"bytes"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func installDeepSeekMediaPrices(t *testing.T) {
	t.Helper()
	previous := ratio_setting.ModelPrice2JSONString()
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"deepseek-tools-asr":3600,"deepseek-tools-tts":1000000,"deepseek-tools-ocr":1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previous)) })
}

func deepSeekMediaUpload(t *testing.T, data []byte, files int) (string, string) {
	t.Helper()
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	for range files {
		part, err := writer.CreateFormFile("file", "fixture.bin")
		require.NoError(t, err)
		_, err = part.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, writer.WriteField("language", "zh"))
	require.NoError(t, writer.Close())
	return writer.FormDataContentType(), buffer.String()
}

func TestDeepSeekMediaUsesActualUnitsAndSelectedChannelCredentials(t *testing.T) {
	for _, test := range []struct {
		name, model, contentType, body, response, responseType, unit string
		units                                                        int
	}{
		{name: "asr", model: constant.DeepSeekASRModel, responseType: "application/json", response: `{"text":"recognized","duration_ms":1001}`, unit: "seconds", units: 2},
		{name: "tts", model: constant.DeepSeekTTSModel, contentType: "application/json", body: `{"text":"你好A","voice_id":"tide","model":"ignored"}`, responseType: "audio/mpeg", response: "audio-fixture", unit: "characters", units: 5},
		{name: "ocr", model: constant.DeepSeekOCRModel, responseType: "application/json", response: "\n\n" + `{"id":"ocr-fixture","object":"ocr.result","page_count":3,"pages":[]}`, unit: "pages", units: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newRelayHarness(t)
			installDeepSeekMediaPrices(t)
			channel := harness.newChannel(constant.ChannelTypeDeepSeek, "media-upstream-key")
			channel.Models = test.model
			harness.install(t, channel)
			if test.name != "tts" {
				test.contentType, test.body = deepSeekMediaUpload(t, []byte("\x89PNG\r\n\x1a\nfixture"), 1)
			}
			harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
				assert.Equal(t, "/v1/tools/"+test.name, request.URL)
				assert.Equal(t, "Bearer media-upstream-key", request.Header.Get("Authorization"))
				assert.Equal(t, test.contentType, request.Header.Get("Content-Type"))
				assert.Equal(t, "application/json, audio/*", request.Header.Get("Accept"))
				assert.Equal(t, test.body, request.Body)
				w.Header().Set("Content-Type", test.responseType)
				_, _ = io.WriteString(w, test.response)
			}
			outcome := harness.send(t, "/v1/tools/"+test.name, test.contentType, test.body)
			require.Equal(t, http.StatusOK, outcome.status, outcome.body)
			assert.Equal(t, test.response, outcome.body)
			assert.Equal(t, int(math.Round(common.QuotaPerUnit*float64(test.units))), outcome.quota)
			assert.Equal(t, test.model, outcome.log.ModelName)
			assert.Zero(t, outcome.log.PromptTokens)
			assert.Zero(t, outcome.log.CompletionTokens)
			assert.Equal(t, int64(test.units), gjson.Get(outcome.log.Other, "usage_facts."+test.unit).Int())
			require.Len(t, harness.upstream.captured(), 1)
		})
	}
}

func TestDeepSeekMediaLegacyRoutePreservesItsConfiguredPrice(t *testing.T) {
	for _, test := range []struct{ kind, model, reply, contentType string }{
		{"asr", "deepseek-asr", `{"text":"fixture","duration_ms":1000}`, "application/json"},
		{"tts", "deepseek-tts", "audio-fixture", "audio/mpeg"},
		{"ocr", "deepseek-ocr", `{"page_count":1,"pages":[]}`, "application/json"},
	} {
		t.Run(test.kind, func(t *testing.T) {
			h := newRelayHarness(t)
			// ASR reserves its bounded 120-second estimate before receiving the
			// measured one-second result; fund that real reservation as well.
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Update("quota", 1_000_000_000).Error)
			require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", h.tokenID).Update("remain_quota", 1_000_000_000).Error)
			previous := ratio_setting.ModelPrice2JSONString()
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"deepseek-asr":7200,"deepseek-tts":2000000,"deepseek-ocr":2}`))
			t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previous)) })
			channel := h.newChannel(constant.ChannelTypeDeepSeek, "legacy-media-key")
			channel.Models = test.model
			h.install(t, channel)
			h.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
				assert.Equal(t, "Bearer legacy-media-key", request.Header.Get("Authorization"))
				w.Header().Set("Content-Type", test.contentType)
				_, _ = io.WriteString(w, test.reply)
			}
			contentType, body := "application/json", `{"text":"A"}`
			if test.kind != "tts" {
				contentType, body = deepSeekMediaUpload(t, []byte("\x89PNG\r\n\x1a\nfixture"), 1)
			}
			outcome := h.send(t, "/v1/tools/"+test.kind, contentType, body)
			require.Equal(t, http.StatusOK, outcome.status, outcome.body)
			assert.Equal(t, test.model, outcome.log.ModelName)
			assert.Equal(t, int(2*common.QuotaPerUnit), outcome.quota)
			require.Len(t, h.upstream.captured(), 1)
		})
	}
}

func TestDeepSeekMediaRejectsInvalidInputBeforeSubmission(t *testing.T) {
	harness := newRelayHarness(t)
	installDeepSeekMediaPrices(t)
	channel := harness.newChannel(constant.ChannelTypeDeepSeek, "media-upstream-key")
	channel.Models = strings.Join([]string{constant.DeepSeekASRModel, constant.DeepSeekTTSModel, constant.DeepSeekOCRModel}, ",")
	harness.install(t, channel)
	for _, body := range []string{
		`{"text":"a","text":"b"}`, `{"text":"a","TEXT":"b"}`, `{"text":123}`, `{"text":" "}`,
		`{"text":"` + strings.Repeat("中", 5001) + `"}`,
	} {
		outcome := harness.send(t, "/v1/tools/tts", "application/json", body)
		assert.Equal(t, http.StatusBadRequest, outcome.status, outcome.body)
		assert.Zero(t, outcome.quota)
	}
	for _, files := range []int{0, 2} {
		contentType, body := deepSeekMediaUpload(t, []byte("audio"), files)
		outcome := harness.send(t, "/v1/tools/asr", contentType, body)
		assert.Equal(t, http.StatusBadRequest, outcome.status, outcome.body)
		assert.Zero(t, outcome.quota)
	}
	assert.Empty(t, harness.upstream.captured())
}

func TestDeepSeekMediaRequiresExplicitPriceAndValidSuccess(t *testing.T) {
	harness := newRelayHarness(t)
	installDeepSeekMediaPrices(t)
	channel := harness.newChannel(constant.ChannelTypeDeepSeek, "media-upstream-key")
	channel.Models = constant.DeepSeekTTSModel
	harness.install(t, channel)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{}`))
	outcome := harness.post(t, "/v1/tools/tts", `{"text":"hello"}`)
	assert.Equal(t, http.StatusBadRequest, outcome.status, outcome.body)
	assert.Zero(t, outcome.quota)
	assert.Empty(t, harness.upstream.captured())
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"deepseek-tools-tts":1000000}`))
	for _, response := range []struct{ contentType, body string }{
		{"application/json", `{"error":{"message":"provider failed"}}`},
		{"audio/mpeg", ""},
	} {
		harness.upstream.reset()
		harness.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
			w.Header().Set("Content-Type", response.contentType)
			_, _ = io.WriteString(w, response.body)
		}
		outcome := harness.post(t, "/v1/tools/tts", `{"text":"hello"}`)
		assert.GreaterOrEqual(t, outcome.status, http.StatusBadRequest, outcome.body)
		assert.Zero(t, outcome.quota)
		require.Len(t, harness.upstream.captured(), 1, "a failed paid submission is not replayed")
	}
}

func TestDeepSeekTTSRevalidatesAndReservesOverriddenText(t *testing.T) {
	harness := newRelayHarness(t)
	installDeepSeekMediaPrices(t)
	channel := harness.newChannel(constant.ChannelTypeSub2API, "media-upstream-key")
	channel.Models = constant.DeepSeekTTSModel
	override := `{"text":"你好A"}`
	channel.ParamOverride = &override
	harness.install(t, channel)
	harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
		assert.Equal(t, "你好A", gjson.Get(request.Body, "text").String())
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "audio-fixture")
	}
	outcome := harness.post(t, "/v1/tools/tts", `{"text":"a"}`)
	require.Equal(t, http.StatusOK, outcome.status, outcome.body)
	assert.Equal(t, int(math.Round(5*common.QuotaPerUnit)), outcome.quota)
	assert.Equal(t, int64(5), gjson.Get(outcome.log.Other, "usage_facts.characters").Int())
}

func TestDeepSeekTTSPricesTheFinalOutboundBody(t *testing.T) {
	harness := newRelayHarness(t)
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error { saved[key] = value; return nil }))
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	expressions, err := common.Marshal(map[string]map[string]string{"default": {
		constant.DeepSeekTTSModel: `param("voice_id") == "paid" ? tier("paid", u("characters") * 2) : tier("base", u("characters"))`,
	}})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_setting.group_billing_expr": string(expressions)}))
	channel := harness.newChannel(constant.ChannelTypeDeepSeek, "final-body-key")
	channel.Models = constant.DeepSeekTTSModel
	override := `{"text":"你好A","voice_id":"paid"}`
	channel.ParamOverride = &override
	harness.install(t, channel)
	harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
		assert.Equal(t, "你好A", gjson.Get(request.Body, "text").String())
		assert.Equal(t, "paid", gjson.Get(request.Body, "voice_id").String())
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "audio-fixture")
	}
	outcome := harness.post(t, "/v1/tools/tts", `{"text":"A","voice_id":"base"}`)
	require.Equal(t, http.StatusOK, outcome.status, outcome.body)
	assert.Equal(t, int(10*common.QuotaPerUnit), outcome.quota)
	assert.Equal(t, "paid", gjson.Get(outcome.log.Other, "matched_tier").String())
	assert.Equal(t, int64(5), gjson.Get(outcome.log.Other, "usage_facts.characters").Int())
	require.Len(t, harness.upstream.captured(), 1)
}

func TestDeepSeekTTSRejectsInvalidOverridesBeforeSubmission(t *testing.T) {
	for _, test := range []struct{ name, override string }{
		{"too-many-characters", `{"text":"` + strings.Repeat("中", 5001) + `"}`},
		{"too-large-body", `{"extra":"` + strings.Repeat("x", 64<<10) + `"}`},
		{"empty-text", `{"text":" "}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newRelayHarness(t)
			installDeepSeekMediaPrices(t)
			channel := harness.newChannel(constant.ChannelTypeDeepSeek, "invalid-override-key")
			channel.Models = constant.DeepSeekTTSModel
			channel.ParamOverride = &test.override
			harness.install(t, channel)
			outcome := harness.post(t, "/v1/tools/tts", `{"text":"A"}`)
			assert.Equal(t, http.StatusBadRequest, outcome.status, outcome.body)
			assert.Zero(t, outcome.quota)
			assert.Zero(t, outcome.log.Id)
			assert.Empty(t, harness.upstream.captured())
		})
	}
}

func TestDeepSeekMediaRejectsInvalidMeasuredUnitsWithoutCharging(t *testing.T) {
	for _, test := range []struct{ kind, model, prefix string }{
		{"asr", constant.DeepSeekASRModel, `{"text":"recognized","duration_ms":`},
		{"ocr", constant.DeepSeekOCRModel, `{"pages":[],"page_count":`},
	} {
		t.Run(test.kind, func(t *testing.T) {
			harness := newRelayHarness(t)
			installDeepSeekMediaPrices(t)
			channel := harness.newChannel(constant.ChannelTypeDeepSeek, "invalid-measurement-key")
			channel.Models = test.model
			harness.install(t, channel)
			contentType, body := deepSeekMediaUpload(t, []byte("\x89PNG\r\n\x1a\nfixture"), 1)
			units := []string{"0", "-1", `"1"`, "null", "1e309"}
			if test.kind == "ocr" {
				units = append(units, "1.5", "9007199254740994")
			}
			for _, unit := range units {
				harness.upstream.reset()
				harness.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, test.prefix+unit+"}")
				}
				outcome := harness.send(t, "/v1/tools/"+test.kind, contentType, body)
				assert.GreaterOrEqual(t, outcome.status, http.StatusBadRequest, outcome.body)
				assert.Zero(t, outcome.quota, "invalid measured unit %s", unit)
				assert.Zero(t, outcome.log.Id)
				require.Len(t, harness.upstream.captured(), 1, "a paid submission is not replayed")
			}
		})
	}
}

func TestDeepSeekMediaAliasSelectionIsScopedToTheCurrentTenant(t *testing.T) {
	harness := newRelayHarness(t)
	previous := ratio_setting.ModelPrice2JSONString()
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"deepseek-tts":2000000,"deepseek-tools-tts":1000000}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previous)) })
	legacy := harness.newChannel(constant.ChannelTypeDeepSeek, "root-legacy-key")
	legacy.Models = "deepseek-tts"
	harness.install(t, legacy)
	otherTenant := harness.newChannel(constant.ChannelTypeDeepSeek, "tenant-canonical-key")
	otherTenant.Models, otherTenant.SubsiteID = constant.DeepSeekTTSModel, 77
	require.NoError(t, otherTenant.Insert())
	model.InitChannelCache()
	harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
		assert.Equal(t, "Bearer root-legacy-key", request.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "audio-fixture")
	}
	outcome := harness.post(t, "/v1/tools/tts", `{"text":"A"}`)
	require.Equal(t, http.StatusOK, outcome.status, outcome.body)
	assert.Equal(t, "deepseek-tts", outcome.log.ModelName)
	assert.Equal(t, int(2*common.QuotaPerUnit), outcome.quota)
	require.Len(t, harness.upstream.captured(), 1)
}
