package controller

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

func TestConsoleDirectKeyCreationAndCopy(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	migrateTokenControllerTestDB(t, model.DB)
	require.NoError(t, common.ConfigureAuthDataKey(strings.Repeat("19", 32)))
	require.NoError(t, model.DB.AutoMigrate(&model.TokenCreateVerificationPreference{}, &model.TokenCreationRequest{}))
	require.NoError(t, model.DB.Create(&model.TokenCreateVerificationPreference{UserID: user.Id, Mode: "on", Version: 1}).Error)
	body := `{"name":"direct-copy","request_id":"direct-copy-fixture","expired_time":-1,"unlimited_quota":true}`
	created := securityEnrollmentRequest(http.MethodPost, "/api/token/", body, "", identity, AddToken)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	var receipt struct {
		Success bool        `json:"success"`
		Data    model.Token `json:"data"`
	}
	require.NoError(t, common.Unmarshal(created.Body.Bytes(), &receipt))
	require.True(t, receipt.Success, created.Body.String())
	require.NotEmpty(t, receipt.Data.Key)
	id, raw := receipt.Data.Id, receipt.Data.Key
	for range 2 {
		copy := securityEnrollmentRequest(http.MethodPost, "/api/token/"+strconv.Itoa(id)+"/key", `{}`, "", identity, withAccessTokenID(GetTokenKey, id))
		require.Equal(t, http.StatusOK, copy.Code, copy.Body.String())
		require.Equal(t, "no-store", copy.Header().Get("Cache-Control"))
		require.Contains(t, copy.Body.String(), raw)
	}
	var sealed model.TokenSecret
	require.NoError(t, model.DB.First(&sealed, "token_id = ?", id).Error)
	require.Equal(t, "session", sealed.AuthFactor)
	require.NotContains(t, sealed.Envelope, raw)
	metadata := securityEnrollmentRequest(http.MethodGet, "/api/token/"+strconv.Itoa(id), "", "", identity, withAccessTokenID(GetToken, id))
	require.NotContains(t, metadata.Body.String(), raw)
	_, err := model.GetTokenByKey(raw, false)
	require.NoError(t, err)
}

func TestConsoleHistoricalKeyCopyRecoversOnAuthenticationWithoutRotation(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	migrateTokenControllerTestDB(t, model.DB)
	require.NoError(t, common.ConfigureAuthDataKey(strings.Repeat("19", 32)))
	raw := "restore-fixture-original-key-value"
	token := model.Token{UserId: identity.UserID, Key: raw, Name: "old", Status: 1, ExpiredTime: -1, UnlimitedQuota: true}
	require.NoError(t, model.PrepareTokenCredential(&token, raw))
	require.NoError(t, model.DB.Create(&token).Error)
	path := "/api/token/" + strconv.Itoa(token.Id) + "/key"
	request := func(body string, actor service.AuthIdentity) string {
		return securityEnrollmentRequest(http.MethodPost, path, body, "", actor, withAccessTokenID(GetTokenKey, token.Id)).Body.String()
	}
	require.Contains(t, request(`{}`, identity), "TOKEN_KEY_COPY_UNAVAILABLE")
	require.NotContains(t, request(`{"key":"wrong-key"}`, identity), raw)
	other := identity
	other.UserID++
	require.NotContains(t, request(`{"key":"sk-`+raw+`"}`, other), raw)
	current, err := model.GetTokenByKey(raw, false)
	require.NoError(t, err)
	require.Contains(t, request(`{}`, identity), raw)
	require.Contains(t, request(`{}`, identity), raw)
	require.EqualValues(t, 1, current.CredentialVersion)
	wrongTenant := identity
	wrongTenant.SubsiteID = 99
	_, _, err = model.ReadTokenCopy(context.Background(), wrongTenant, token.Id, 1, "")
	require.Error(t, err)
	var original model.Token
	require.NoError(t, model.DB.First(&original, token.Id).Error)
	require.Equal(t, token.KeyHash, original.KeyHash)
}
