package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/setting/system_setting"
	aliyun "github.com/alibabacloud-go/captcha-20230305/client"
	openapiutil "github.com/alibabacloud-go/darabonba-openapi/v2/utils"
	"github.com/alibabacloud-go/tea/dara"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tencent "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/captcha/v20190722"
	tencentcommon "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
)

func TestExternalCaptchaTencentSignsAndVerifiesAtProviderBoundary(t *testing.T) {
	config := &ExternalCaptchaConfig{Provider: "tencent", Tencent: system_setting.TencentCaptchaSettings{Enabled: true, AppID: "123456789", AppSecretKey: "fixture-app-secret", CloudSecretID: "fixture-id", CloudSecretKey: "fixture-cloud-secret", Region: "intl"}}
	var calls int
	code := int64(1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		assert.Contains(t, r.Header.Get("Authorization"), "TC3-HMAC-SHA256 Credential=fixture-id/")
		assert.Equal(t, "DescribeCaptchaResult", r.Header.Get("X-TC-Action"))
		assert.Equal(t, "2019-07-22", r.Header.Get("X-TC-Version"))
		assert.Equal(t, http.MethodPost, r.Method)
		var body struct {
			CaptchaAppId                          uint64
			Ticket, Randstr, UserIp, AppSecretKey string
			CaptchaType                           uint64
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, uint64(123456789), body.CaptchaAppId)
		assert.Equal(t, uint64(9), body.CaptchaType)
		assert.Equal(t, "ticket-one", body.Ticket)
		assert.Equal(t, "rand-one", body.Randstr)
		assert.Equal(t, "203.0.113.2", body.UserIp)
		assert.Equal(t, "fixture-app-secret", body.AppSecretKey)
		if code == 1 {
			_, _ = w.Write([]byte(`{"Response":{"CaptchaCode":1,"RequestId":"fixture"}}`))
		} else {
			_, _ = w.Write([]byte(`{"Response":{"CaptchaCode":0}}`))
		}
	}))
	defer server.Close()
	previous := newTencentCaptchaClient
	t.Cleanup(func() { newTencentCaptchaClient = previous })
	newTencentCaptchaClient = func(c system_setting.TencentCaptchaSettings) (tencentCaptchaAPI, error) {
		assert.Equal(t, "intl", c.Region)
		p := profile.NewClientProfile()
		p.HttpProfile.Endpoint = strings.TrimPrefix(server.URL, "http://")
		p.HttpProfile.Scheme = "HTTP"
		p.HttpProfile.ReqTimeout = 2
		return tencent.NewClient(tencentcommon.NewCredential(c.CloudSecretID, c.CloudSecretKey), "", p)
	}
	require.NoError(t, VerifyExternalCaptcha(context.Background(), config, "ticket-one", "rand-one", "203.0.113.2"))
	code = 0
	require.ErrorIs(t, VerifyExternalCaptcha(context.Background(), config, "ticket-one", "rand-one", "203.0.113.2"), ErrExternalCaptchaRejected)
	require.ErrorIs(t, VerifyExternalCaptcha(context.Background(), config, "trerror_fixture", "rand-one", "203.0.113.2"), ErrExternalCaptchaRejected)
	require.ErrorIs(t, VerifyExternalCaptcha(context.Background(), config, "ticket-one", "", "203.0.113.2"), ErrExternalCaptchaRejected)
	assert.Equal(t, 2, calls)
}

func TestExternalCaptchaAliyunSignsAndRequiresPositiveResult(t *testing.T) {
	config := &ExternalCaptchaConfig{Provider: "aliyun", Aliyun: system_setting.AliyunCaptchaSettings{Enabled: true, AccessKeyID: "fixture-id", AccessKeySecret: "fixture-secret", SceneID: "fixture-scene", Prefix: "fixture-prefix", Region: "sgp"}}
	result := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.Header.Get("Authorization"), "Credential=fixture-id")
		assert.Equal(t, "VerifyIntelligentCaptcha", r.Header.Get("x-acs-action"))
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "fixture-param", r.Form.Get("CaptchaVerifyParam"))
		assert.Equal(t, "fixture-scene", r.Form.Get("SceneId"))
		w.Header().Set("Content-Type", "application/json")
		if result {
			_, _ = w.Write([]byte(`{"Code":"Success","Result":{"VerifyResult":true,"VerifyCode":"PASS"}}`))
		} else {
			_, _ = w.Write([]byte(`{"Code":"Success","Result":{"VerifyResult":false,"VerifyCode":"FAIL"}}`))
		}
	}))
	defer server.Close()
	previous := newAliyunCaptchaClient
	t.Cleanup(func() { newAliyunCaptchaClient = previous })
	newAliyunCaptchaClient = func(c system_setting.AliyunCaptchaSettings) (aliyunCaptchaAPI, error) {
		assert.Equal(t, "sgp", c.Region)
		return aliyun.NewClient(&openapiutil.Config{AccessKeyId: dara.String(c.AccessKeyID), AccessKeySecret: dara.String(c.AccessKeySecret), Endpoint: dara.String(strings.TrimPrefix(server.URL, "http://")), Protocol: dara.String("HTTP"), ConnectTimeout: dara.Int(2000), ReadTimeout: dara.Int(2000)})
	}
	require.NoError(t, VerifyExternalCaptcha(context.Background(), config, "fixture-param", "", "203.0.113.2"))
	result = false
	require.ErrorIs(t, VerifyExternalCaptcha(context.Background(), config, "fixture-param", "", "203.0.113.2"), ErrExternalCaptchaRejected)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, VerifyExternalCaptcha(ctx, config, "fixture-param", "", "203.0.113.2"), ErrExternalCaptchaUnavailable)
	public := ExternalCaptchaPublicConfig(config)
	assert.NotContains(t, public, "access_key_secret")
	assert.NotContains(t, public, "access_key_id")
}
