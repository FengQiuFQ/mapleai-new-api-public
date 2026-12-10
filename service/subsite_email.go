package service

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

func sendSubsiteOpeningEmail(ctx context.Context, site model.Subsite, owner model.User, publicURL string) error {
	lang := owner.GetSetting().Language
	data := map[string]any{"SiteName": site.SiteName, "ManagementURL": strings.TrimRight(system_setting.ServerAddress, "/") + "/subsite-admin"}
	subject := i18n.Translate(lang, i18n.MsgEmailSubsiteOpenedSubject, data)
	content, err := RenderAccountEmail(lang, common.EmailTemplate{Title: subject,
		Intro:       i18n.Translate(lang, i18n.MsgEmailSubsiteOpenedIntro, data),
		ActionLabel: i18n.Translate(lang, i18n.MsgEmailSubsiteOpenedAction), ActionURL: publicURL,
		LinkHint:   i18n.Translate(lang, i18n.MsgEmailActionFallback),
		Paragraphs: []string{i18n.Translate(lang, i18n.MsgEmailSubsiteOpenedManagement, data), i18n.Translate(lang, i18n.MsgEmailSubsiteOpenedAccount)},
	})
	if err != nil {
		return errors.Join(common.ErrEmailNotStarted, err)
	}
	mailCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return common.SendEmailContext(mailCtx, subject, owner.Email, content)
}

func SendAccountEmail(ctx context.Context, subject, receiver, content string) error {
	return SendEmailForTenant(SubsiteTenantID(ctx), subject, receiver, content)
}

func SendEmailForUser(userID int, subject, receiver, content string) error {
	var user model.User
	if err := model.DB.Select("subsite_id").First(&user, userID).Error; err != nil {
		return err
	}
	return SendEmailForTenant(user.SubsiteID, subject, receiver, content)
}

func SendEmailForTenant(siteID int, subject, receiver, content string) error {
	if siteID == 0 {
		return common.SendEmail(subject, receiver, content)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	settings, secrets, err := loadSubsiteSecurity(ctx, siteID)
	if err != nil {
		return ErrSubsiteSecurityInvalid
	}
	if settings.AdminDisabledSMTP || settings.SMTP.Mode == SubsiteSecurityDisabled {
		return common.NewMessage("Email delivery is disabled for this site")
	}
	if settings.SMTP.Mode == SubsiteSecurityInherit {
		return common.SendEmail(subject, receiver, content)
	}
	from := (&mail.Address{Name: settings.SMTP.FromName, Address: settings.SMTP.FromEmail}).String()
	if settings.SMTP.Provider == "resend" {
		return common.SendResendEmail(secrets.SMTP, from, subject, receiver, content)
	}
	return sendSubsiteSMTP(ctx, settings.SMTP, secrets.SMTP, subject, receiver, content)
}

func sendSubsiteSMTP(ctx context.Context, config SubsiteSMTPConfig, password, subject, receiver, content string) error {
	if strings.ContainsAny(subject+receiver, "\r\n\x00") {
		return ErrSubsiteSecurityInvalid
	}
	recipient, err := mail.ParseAddress(receiver)
	if err != nil {
		return ErrSubsiteSecurityInvalid
	}
	connection, err := subsiteSMTPDial(ctx, "tcp", subsiteSMTPAddress(config))
	if err != nil {
		return common.NewMessage("Email delivery failed")
	}
	defer connection.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := connection.SetDeadline(deadline); err != nil {
			return err
		}
	}
	tlsConfig := &tls.Config{ServerName: config.Host, MinVersion: tls.VersionTLS12}
	if config.SSL {
		tlsConnection := tls.Client(connection, tlsConfig)
		if err := tlsConnection.HandshakeContext(ctx); err != nil {
			return common.NewMessage("Email delivery failed")
		}
		connection = tlsConnection
	}
	client, err := smtp.NewClient(connection, config.Host)
	if err != nil {
		return common.NewMessage("Email delivery failed")
	}
	defer client.Close()
	if config.StartTLS {
		if err := client.StartTLS(tlsConfig); err != nil {
			return common.NewMessage("Email delivery failed")
		}
	}
	if config.Username != "" {
		if err := client.Auth(common.AutoSMTPAuthForServer(config.Username, password, config.Host)); err != nil {
			return common.NewMessage("Email delivery failed")
		}
	}
	if err := client.Mail(config.FromEmail); err != nil {
		return common.NewMessage("Email delivery failed")
	}
	if err := client.Rcpt(recipient.Address); err != nil {
		return common.NewMessage("Email delivery failed")
	}
	writer, err := client.Data()
	if err != nil {
		return common.NewMessage("Email delivery failed")
	}
	from := (&mail.Address{Name: config.FromName, Address: config.FromEmail}).String()
	message := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: =?UTF-8?B?%s?=\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n%s", from, recipient.String(), base64.StdEncoding.EncodeToString([]byte(subject)), time.Now().Format(time.RFC1123Z), content)
	if _, err := writer.Write([]byte(message)); err != nil {
		return common.NewMessage("Email delivery failed")
	}
	if err := writer.Close(); err != nil {
		return common.NewMessage("Email delivery failed")
	}
	if err := client.Quit(); err != nil {
		return common.NewMessage("Email delivery failed")
	}
	return nil
}
