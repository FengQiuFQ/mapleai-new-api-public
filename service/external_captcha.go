// Provider behavior adapted from kiss-kedaya/sub2api at
// 77003c18e57a67d0236a7d418f176df52feb1c98 (AGPL-3.0).
package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/setting/system_setting"
	aliyun "github.com/alibabacloud-go/captcha-20230305/client"
	openapiutil "github.com/alibabacloud-go/darabonba-openapi/v2/utils"
	"github.com/alibabacloud-go/tea/dara"
	tencent "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/captcha/v20190722"
	tencentcommon "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
)

var ErrExternalCaptchaUnavailable = errors.New("Human verification is temporarily unavailable, please try again later")
var ErrExternalCaptchaRejected = errors.New("Human verification failed, please try again")

type ExternalCaptchaConfig struct {
	Provider string
	Tencent  system_setting.TencentCaptchaSettings
	Aliyun   system_setting.AliyunCaptchaSettings
}

// ResolveExternalCaptchaSettings is called only when Turnstile is disabled.
// An enabled but incomplete provider remains selected and fails closed.
func ResolveExternalCaptchaSettings() *ExternalCaptchaConfig {
	tencent, aliyun := system_setting.ExternalCaptchaSettingsSnapshot()
	if tencent.Enabled {
		return &ExternalCaptchaConfig{Provider: "tencent", Tencent: tencent}
	}
	if aliyun.Enabled {
		return &ExternalCaptchaConfig{Provider: "aliyun", Aliyun: aliyun}
	}
	return nil
}

func ExternalCaptchaPublicConfig(config *ExternalCaptchaConfig) map[string]any {
	result := map[string]any{"tencent_captcha_enabled": false, "aliyun_captcha_enabled": false}
	if config == nil {
		return result
	}
	if config.Provider == "tencent" {
		result["tencent_captcha_enabled"] = true
		result["tencent_captcha_app_id"] = config.Tencent.AppID
		result["tencent_captcha_region"] = config.Tencent.Region
	} else if config.Provider == "aliyun" {
		result["aliyun_captcha_enabled"] = true
		result["aliyun_captcha_scene_id"] = config.Aliyun.SceneID
		result["aliyun_captcha_prefix"] = config.Aliyun.Prefix
		result["aliyun_captcha_region"] = config.Aliyun.Region
	}
	return result
}

type tencentCaptchaAPI interface {
	DescribeCaptchaResultWithContext(context.Context, *tencent.DescribeCaptchaResultRequest) (*tencent.DescribeCaptchaResultResponse, error)
}

var newTencentCaptchaClient = func(config system_setting.TencentCaptchaSettings) (tencentCaptchaAPI, error) {
	p := profile.NewClientProfile()
	p.HttpProfile.Endpoint = "captcha.tencentcloudapi.com"
	if config.Region == "intl" {
		p.HttpProfile.Endpoint = "captcha.intl.tencentcloudapi.com"
	}
	p.HttpProfile.ReqMethod = "POST"
	p.HttpProfile.ReqTimeout = 10
	return tencent.NewClient(tencentcommon.NewCredential(config.CloudSecretID, config.CloudSecretKey), "", p)
}

type aliyunCaptchaAPI interface {
	VerifyIntelligentCaptchaWithContext(context.Context, *aliyun.VerifyIntelligentCaptchaRequest, *dara.RuntimeOptions) (*aliyun.VerifyIntelligentCaptchaResponse, error)
}

var newAliyunCaptchaClient = func(config system_setting.AliyunCaptchaSettings) (aliyunCaptchaAPI, error) {
	endpoint := "captcha.cn-shanghai.aliyuncs.com"
	if config.Region == "sgp" {
		endpoint = "captcha.ap-southeast-1.aliyuncs.com"
	}
	return aliyun.NewClient(&openapiutil.Config{AccessKeyId: dara.String(config.AccessKeyID), AccessKeySecret: dara.String(config.AccessKeySecret), Endpoint: dara.String(endpoint), Protocol: dara.String("HTTPS"), ConnectTimeout: dara.Int(10000), ReadTimeout: dara.Int(10000)})
}

func VerifyExternalCaptcha(ctx context.Context, config *ExternalCaptchaConfig, token, randstr, remoteIP string) error {
	if config == nil {
		return ErrExternalCaptchaUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if len(token) == 0 || len(token) > 8192 || strings.ContainsAny(token, "\r\n\x00") {
		return ErrExternalCaptchaRejected
	}
	switch config.Provider {
	case "tencent":
		if !system_setting.TencentCaptchaConfigured(config.Tencent) {
			return ErrExternalCaptchaUnavailable
		}
		if strings.TrimSpace(randstr) == "" || len(randstr) > 1024 || strings.ContainsAny(randstr, "\r\n\x00") || strings.HasPrefix(token, "trerror_") {
			return ErrExternalCaptchaRejected
		}
		client, err := newTencentCaptchaClient(config.Tencent)
		if err != nil {
			return ErrExternalCaptchaUnavailable
		}
		appID, _ := strconv.ParseUint(config.Tencent.AppID, 10, 64)
		request := tencent.NewDescribeCaptchaResultRequest()
		request.CaptchaType = tencentcommon.Uint64Ptr(9)
		request.Ticket = tencentcommon.StringPtr(token)
		request.Randstr = tencentcommon.StringPtr(randstr)
		request.UserIp = tencentcommon.StringPtr(remoteIP)
		request.CaptchaAppId = tencentcommon.Uint64Ptr(appID)
		request.AppSecretKey = tencentcommon.StringPtr(config.Tencent.AppSecretKey)
		response, err := client.DescribeCaptchaResultWithContext(ctx, request)
		if err != nil {
			return ErrExternalCaptchaUnavailable
		}
		if response == nil || response.Response == nil || response.Response.CaptchaCode == nil || *response.Response.CaptchaCode != 1 {
			return ErrExternalCaptchaRejected
		}
		return nil
	case "aliyun":
		if !system_setting.AliyunCaptchaConfigured(config.Aliyun) {
			return ErrExternalCaptchaUnavailable
		}
		client, err := newAliyunCaptchaClient(config.Aliyun)
		if err != nil {
			return ErrExternalCaptchaUnavailable
		}
		response, err := client.VerifyIntelligentCaptchaWithContext(ctx, &aliyun.VerifyIntelligentCaptchaRequest{CaptchaVerifyParam: dara.String(token), SceneId: dara.String(config.Aliyun.SceneID)}, &dara.RuntimeOptions{Autoretry: dara.Bool(false)})
		if err != nil {
			return ErrExternalCaptchaUnavailable
		}
		if response == nil || response.Body == nil || response.Body.Result == nil || !dara.BoolValue(response.Body.Result.VerifyResult) {
			return ErrExternalCaptchaRejected
		}
		return nil
	default:
		return ErrExternalCaptchaUnavailable
	}
}
