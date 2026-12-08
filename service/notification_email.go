package service

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
)

type NotificationEmailFlow struct {
	FlowToken string `json:"flow_token"`
	Email     string `json:"email"`
	ExpiresAt int64  `json:"expires_at"`
	ResendAt  int64  `json:"resend_at"`
}

func StartNotificationEmail(identity AuthIdentity, email, lang string) (*NotificationEmailFlow, error) {
	email, err := ValidateAccountEmail(email)
	if err != nil {
		return nil, err
	}
	codes, err := generateEmailBindingCodes(false)
	if err != nil {
		return nil, err
	}
	token, flow, err := model.StartNotificationEmailVerification(identity, email, codes.NewHash)
	if err != nil {
		return nil, err
	}
	brand, err := accountMailBrand(identity.SubsiteID)
	if err != nil {
		return nil, err
	}
	subject := i18n.Translate(lang, "email.notification_verification.subject", map[string]any{"SystemName": brand})
	content, err := RenderAccountEmail(lang, common.EmailTemplate{Title: subject,
		Intro: i18n.Translate(lang, "email.notification_verification.intro"), Code: codes.New,
		Validity: i18n.Translate(lang, i18n.MsgEmailVerificationValidity, map[string]any{"Minutes": int(model.EmailBindingTTL / time.Minute)}),
	}, identity.SubsiteID)
	if err == nil {
		err = SendEmailForTenant(identity.SubsiteID, subject, email, content)
	}
	if err != nil {
		_, _ = model.ConsumeAuthFlow(token, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeNotificationEmail, UserId: identity.UserID, SessionId: identity.SessionID, SubsiteID: &identity.SubsiteID})
		return nil, ErrEmailBindingDelivery
	}
	return &NotificationEmailFlow{FlowToken: token, Email: email, ExpiresAt: flow.ExpiresAt.Unix(), ResendAt: time.Now().Add(time.Minute).Unix()}, nil
}
