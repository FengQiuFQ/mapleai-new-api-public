package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const VerificationScopeAppDeviceAuthorize = model.AppDeviceAuthorizeScope

type AppDeviceAuthorizeContext struct {
	RequestID string `json:"request_id"`
}

type AppDeviceCode struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int64  `json:"expires_in"`
	Interval                int64  `json:"interval"`
}

func AppDeviceHash(value string) string {
	return common.GenerateHMACWithKey(authSigningKey("app-device"), value)
}

func NormalizeAppDeviceUserCode(raw string) string {
	raw = strings.ToUpper(strings.TrimSpace(raw))
	raw = strings.ReplaceAll(raw, "-", "")
	if len(raw) != 8 {
		return ""
	}
	for _, ch := range raw {
		if !strings.ContainsRune("ABCDEFGHJKLMNPQRSTUVWXYZ23456789", ch) {
			return ""
		}
	}
	return raw[:4] + "-" + raw[4:]
}

func CreateAppDeviceCode(ctx context.Context, client, deviceName string) (*AppDeviceCode, error) {
	deviceName = strings.TrimSpace(deviceName)
	if client != "maple_code" || deviceName == "" || len(deviceName) > 128 || strings.ContainsAny(deviceName, "\r\n\x00") {
		return nil, model.ErrAppDeviceInvalid
	}
	base := strings.TrimRight(system_setting.ServerAddress, "/")
	if tenant, ok := SubsiteTenantFromContext(ctx); ok {
		base = "https://" + tenant.Domain
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrVerificationUnavailable
	}
	random := make([]byte, 40)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	deviceCode := base64.RawURLEncoding.EncodeToString(random[:32])
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	code := make([]byte, 8)
	for i := range code {
		code[i] = alphabet[int(random[32+i])%len(alphabet)]
	}
	userCode := string(code[:4]) + "-" + string(code[4:])
	now := time.Now().Unix()
	row := &model.AppDeviceAuthorization{DeviceHash: AppDeviceHash(deviceCode), UserCodeHash: AppDeviceHash(userCode), SubsiteID: SubsiteTenantID(ctx), Client: client, DeviceName: deviceName, Status: model.AppDevicePending, CreatedAt: now, ExpiresAt: now + 600, PollInterval: 5}
	if err := model.CreateAppDeviceAuthorization(row); err != nil {
		return nil, err
	}
	verificationURI := base + "/device"
	return &AppDeviceCode{DeviceCode: deviceCode, UserCode: userCode, VerificationURI: verificationURI, VerificationURIComplete: verificationURI + "?code=" + url.QueryEscape(userCode), ExpiresIn: 600, Interval: 5}, nil
}

func AppDeviceApprovalOperation(requestID string) VerificationOperation {
	context, _ := common.Marshal(AppDeviceAuthorizeContext{RequestID: requestID})
	return VerificationOperation{Scope: VerificationScopeAppDeviceAuthorize, Context: context}
}

func bindAppDeviceOperation(operation VerificationOperation, fields map[string]json.RawMessage) (any, error) {
	var input AppDeviceAuthorizeContext
	if len(fields) != 1 || fields["request_id"] == nil || common.Unmarshal(operation.Context, &input) != nil || len(input.RequestID) != 64 {
		return nil, ErrVerificationContextInvalid
	}
	decoded, err := hex.DecodeString(input.RequestID)
	if err != nil || len(decoded) != 32 || input.RequestID != strings.ToLower(input.RequestID) {
		return nil, ErrVerificationContextInvalid
	}
	return input, nil
}

func DecideAppDevice(requestID string, identity AuthIdentity, approve bool, proof *model.AuthFlowAuthorization) error {
	if approve {
		binding, err := BindVerificationOperation(AppDeviceApprovalOperation(requestID))
		if err != nil {
			return err
		}
		if proof == nil || proof.Scope != binding.Scope || proof.AuthSessionIdentity != identity || !hmac.Equal([]byte(proof.ContextHash), []byte(binding.ContextHash)) {
			return ErrProofContext
		}
	}
	return model.DecideAppDeviceAuthorization(requestID, identity, approve, proof, time.Now().Unix())
}

func PollAppDevice(deviceCode string, subsiteID int, ip, userAgent string) (*model.AppDevicePollResult, *AuthBundle, error) {
	if len(deviceCode) != 43 {
		return &model.AppDevicePollResult{Error: "expired_token"}, nil, nil
	}
	var refreshSecret string
	result, err := model.RedeemAppDeviceAuthorization(AppDeviceHash(deviceCode), subsiteID, time.Now().Unix(), func(user *model.User) (*model.UserSession, error) {
		session, secret, err := newLoginSession(user.Id, user.AuthVersion, "device", ip, userAgent)
		if err != nil {
			return nil, err
		}
		session.SubsiteID, refreshSecret = user.SubsiteID, secret
		return session, nil
	})
	if err != nil || result.Error != "" {
		return result, nil, err
	}
	bundle, err := issueAuthBundle(result.Session, result.Session.SID+"."+refreshSecret, true)
	if err != nil {
		_, _ = model.RevokeUserSession(result.User.Id, result.Session.SID, "token_issue_failed")
	}
	return result, bundle, err
}
