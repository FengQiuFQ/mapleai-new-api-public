package system_setting

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type TencentCaptchaSettings struct {
	Enabled        bool   `json:"enabled"`
	AppID          string `json:"app_id"`
	AppSecretKey   string `json:"app_secret_key"`
	CloudSecretID  string `json:"cloud_secret_id"`
	CloudSecretKey string `json:"cloud_secret_key"`
	Region         string `json:"region"`
}

type AliyunCaptchaSettings struct {
	Enabled         bool   `json:"enabled"`
	AccessKeyID     string `json:"access_key_id"`
	AccessKeySecret string `json:"access_key_secret"`
	SceneID         string `json:"scene_id"`
	Prefix          string `json:"prefix"`
	Region          string `json:"region"`
}

var tencentCaptchaSettings = TencentCaptchaSettings{Region: "cn"}
var aliyunCaptchaSettings = AliyunCaptchaSettings{Region: "cn"}

func init() {
	config.GlobalConfig.Register("tencent_captcha", &tencentCaptchaSettings)
	config.GlobalConfig.Register("aliyun_captcha", &aliyunCaptchaSettings)
}

func ExternalCaptchaSettingsSnapshot() (TencentCaptchaSettings, AliyunCaptchaSettings) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return tencentCaptchaSettings, aliyunCaptchaSettings
}

func TencentCaptchaConfigured(s TencentCaptchaSettings) bool {
	appID, err := strconv.ParseUint(strings.TrimSpace(s.AppID), 10, 64)
	return err == nil && appID > 0 && strings.TrimSpace(s.AppSecretKey) != "" && strings.TrimSpace(s.CloudSecretID) != "" && strings.TrimSpace(s.CloudSecretKey) != "" && (s.Region == "cn" || s.Region == "intl")
}

func AliyunCaptchaConfigured(s AliyunCaptchaSettings) bool {
	return strings.TrimSpace(s.AccessKeyID) != "" && strings.TrimSpace(s.AccessKeySecret) != "" && strings.TrimSpace(s.SceneID) != "" && strings.TrimSpace(s.Prefix) != "" && (s.Region == "cn" || s.Region == "sgp")
}

func IsExternalCaptchaSecretOption(key string) bool {
	switch key {
	case "tencent_captcha.app_secret_key", "tencent_captcha.cloud_secret_id", "tencent_captcha.cloud_secret_key", "aliyun_captcha.access_key_id", "aliyun_captcha.access_key_secret":
		return true
	}
	return false
}

func ValidateExternalCaptchaOption(key, value string) error {
	tencent, aliyun := ExternalCaptchaSettingsSnapshot()
	switch key {
	case "tencent_captcha.enabled":
		if value == "true" && !TencentCaptchaConfigured(tencent) {
			return common.NewMessage("Configure all Tencent Captcha credentials before enabling it")
		}
	case "aliyun_captcha.enabled":
		if value == "true" && !AliyunCaptchaConfigured(aliyun) {
			return common.NewMessage("Configure all Aliyun Captcha credentials before enabling it")
		}
	case "tencent_captcha.region":
		if value != "cn" && value != "intl" {
			return common.NewMessage("Invalid captcha region")
		}
	case "aliyun_captcha.region":
		if value != "cn" && value != "sgp" {
			return common.NewMessage("Invalid captcha region")
		}
	case "tencent_captcha.app_id":
		if value != "" {
			if id, err := strconv.ParseUint(value, 10, 64); err != nil || id == 0 {
				return common.NewMessage("Invalid Tencent Captcha app ID")
			}
		}
	}
	if (strings.HasPrefix(key, "tencent_captcha.") || strings.HasPrefix(key, "aliyun_captcha.")) && (len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00")) {
		return common.NewMessage("Invalid captcha configuration")
	}
	return nil
}
