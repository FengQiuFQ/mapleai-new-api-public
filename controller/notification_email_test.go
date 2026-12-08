package controller

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotificationEmailRequiresOwnershipAndBindsSessionTenantAndSingleUse(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.NotificationEmail{}))
	require.NoError(t, model.DB.Model(user).Update("email", "primary@example.com").Error)
	configureEmailDelivery(t, map[string]string{"EmailProvider": "resend", "ResendApiKey": "fixture-key", "ResendFrom": "sender@example.com"})
	var deliveredTo []string
	var code string
	failDelivery := false
	http.DefaultTransport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
		var payload struct {
			To   []string `json:"to"`
			HTML string   `json:"html"`
		}
		require.NoError(t, common.DecodeJson(request.Body, &payload))
		deliveredTo = append(deliveredTo, payload.To...)
		matches := regexp.MustCompile(`>\s*([0-9]{6})\s*<`).FindStringSubmatch(payload.HTML)
		if len(matches) == 2 {
			code = matches[1]
		}
		status := http.StatusOK
		if failDelivery {
			status = http.StatusBadGateway
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"fixture-mail"}`))}, nil
	})
	flow, err := service.StartNotificationEmail(identity, "extra@example.com", "en")
	require.NoError(t, err)
	require.NotEmpty(t, code)
	assert.Equal(t, []string{"extra@example.com"}, deliveredTo)
	rows, err := model.ResolveNotificationEmails(user.Id, "unverified-legacy@example.com")
	require.NoError(t, err)
	assert.Equal(t, []string{"primary@example.com"}, rows, "pending and arbitrary legacy addresses receive no notices")
	_, err = service.StartNotificationEmail(identity, "other@example.com", "en")
	assert.ErrorIs(t, err, model.ErrEmailBindingResendWait)
	wrong := identity
	wrong.SubsiteID++
	assert.Error(t, model.ConfirmNotificationEmail(wrong, flow.FlowToken, code))
	wrong = identity
	wrong.SessionID = "different-session"
	assert.Error(t, model.ConfirmNotificationEmail(wrong, flow.FlowToken, code))
	assert.ErrorIs(t, model.ConfirmNotificationEmail(identity, flow.FlowToken, "bad"), model.ErrEmailBindingCodeInvalid)
	require.NoError(t, model.ConfirmNotificationEmail(identity, flow.FlowToken, code))
	assert.ErrorIs(t, model.ConfirmNotificationEmail(identity, flow.FlowToken, code), model.ErrAuthFlowConsumed)
	rows, err = model.ResolveNotificationEmails(user.Id, "unverified-legacy@example.com")
	require.NoError(t, err)
	assert.Equal(t, []string{"primary@example.com", "extra@example.com"}, rows)
	views, err := model.ListNotificationEmails(user.Id)
	require.NoError(t, err)
	require.Len(t, views, 2)
	assert.Error(t, model.UpdateNotificationEmail(identity, 0, false, true), "the account email is never removable here")
	require.NoError(t, model.UpdateNotificationEmail(identity, 0, false, false))
	require.NoError(t, model.UpdateNotificationEmail(identity, views[1].ID, false, false))
	rows, err = model.ResolveNotificationEmails(user.Id, user.Email)
	require.NoError(t, err)
	assert.Empty(t, rows)
	require.NoError(t, model.UpdateNotificationEmail(identity, views[1].ID, false, true))

	// A send failure consumes its flow and does not create a recipient.
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeNotificationEmail).Update("created_at", time.Now().Add(-2*time.Minute)).Error)
	failDelivery = true
	_, err = service.StartNotificationEmail(identity, "failed@example.com", "en")
	assert.ErrorIs(t, err, service.ErrEmailBindingDelivery)
	var pending int64
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ? AND consumed_at IS NULL", model.AuthFlowPurposeNotificationEmail).Count(&pending).Error)
	assert.Zero(t, pending)
}

func TestNotificationEmailAttemptsExpiryAndRecipientLimit(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.NotificationEmail{}))
	hash, err := common.Password2Hash("123456")
	require.NoError(t, err)
	token, _, err := model.StartNotificationEmailVerification(identity, "locked@example.com", hash)
	require.NoError(t, err)
	for range 5 {
		assert.Error(t, model.ConfirmNotificationEmail(identity, token, "654321"))
	}
	assert.ErrorIs(t, model.ConfirmNotificationEmail(identity, token, "123456"), model.ErrEmailBindingLocked)
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeNotificationEmail).Update("created_at", time.Now().Add(-2*time.Minute)).Error)
	token, _, err = model.StartNotificationEmailVerification(identity, "expired@example.com", hash)
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeNotificationEmail).Updates(map[string]any{"expires_at": time.Now().Add(-time.Second), "created_at": time.Now().Add(-2 * time.Minute)}).Error)
	assert.ErrorIs(t, model.ConfirmNotificationEmail(identity, token, "123456"), model.ErrAuthFlowExpired)
	token, _, err = model.StartNotificationEmailVerification(identity, "limit@example.com", hash)
	require.NoError(t, err)
	for _, email := range []string{"one@example.com", "two@example.com", "three@example.com"} {
		require.NoError(t, model.DB.Create(&model.NotificationEmail{UserID: user.Id, Email: email, Enabled: true, VerifiedAt: time.Now()}).Error)
	}
	assert.ErrorIs(t, model.ConfirmNotificationEmail(identity, token, "123456"), model.ErrNotificationEmailLimit)
	_, _, err = model.StartNotificationEmailVerification(identity, "four@example.com", hash)
	assert.ErrorIs(t, err, model.ErrNotificationEmailLimit)
}
