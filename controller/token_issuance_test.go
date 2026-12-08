package controller

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

func TestTokenIssuanceHTTPReplayCustomKeyAndSecretLifetime(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	migrateTokenControllerTestDB(t, model.DB)
	require.NoError(t, model.DB.AutoMigrate(&model.TokenCreationRequest{}, &model.TokenCreateVerificationPreference{}))
	raw := "d7609c8b3e1f5a42-API-Fixture-83Qm"
	body := `{"name":"created","request_id":"fixture_one","custom_key":"sk-` + raw + `","expired_time":-1,"unlimited_quota":true}`
	first := securityEnrollmentRequest(http.MethodPost, "/api/token/", body, "", identity, AddToken)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, "no-store", first.Header().Get("Cache-Control"))
	var result struct {
		Success  bool        `json:"success"`
		Data     model.Token `json:"data"`
		Replayed bool        `json:"created_from_replay"`
	}
	require.NoError(t, common.Unmarshal(first.Body.Bytes(), &result))
	require.True(t, result.Success, first.Body.String())
	require.False(t, result.Replayed)
	require.Equal(t, raw, result.Data.Key)
	firstID := result.Data.Id
	authenticated, err := model.GetTokenByKey(raw, false)
	require.NoError(t, err)
	require.Equal(t, firstID, authenticated.Id)
	response := securityEnrollmentRequest(http.MethodPost, "/api/token/", body, "", identity, AddToken)
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	require.True(t, result.Replayed)
	require.Equal(t, firstID, result.Data.Id)
	require.NotContains(t, response.Body.String(), raw)
	response = securityEnrollmentRequest(http.MethodPost, "/api/token/", strings.Replace(body, `"created"`, `"different"`, 1), "", identity, AddToken)
	require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
	require.NotContains(t, response.Body.String(), raw)
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", user.Id).Count(&count).Error)
	require.EqualValues(t, 1, count)
	base := "/api/token/" + strconv.Itoa(firstID)
	response = securityEnrollmentRequest(http.MethodPost, base+"/rotate", `{}`, "", identity, withAccessTokenID(RotateTokenSecret, firstID))
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	require.NotEmpty(t, result.Data.Key)
	require.NotEqual(t, raw, result.Data.Key)
	_, err = model.GetTokenByKey(raw, false)
	require.Error(t, err)
	_, err = model.GetTokenByKey(result.Data.Key, false)
	require.NoError(t, err)
	// The auto preference permits this one-time issuance without a local proof,
	// but reading/sealing a secret retains its independent stepped-up contract.
	response = securityEnrollmentRequest(http.MethodPost, base+"/secret/read", `{}`, "", identity, withAccessTokenID(ReadTokenSecret, firstID))
	require.Equal(t, http.StatusForbidden, response.Code)
	require.NotContains(t, response.Body.String(), result.Data.Key)
}

func TestTokenIssuanceHTTPPreferenceProofBindsExactGrant(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	migrateTokenControllerTestDB(t, model.DB)
	require.NoError(t, model.DB.AutoMigrate(&model.TokenCreationRequest{}, &model.TokenCreateVerificationPreference{}))
	change, err := model.SetTokenCreateVerificationPreference(t.Context(), identity, "on", 0, nil, service.TokenCreateVerificationAvailability())
	require.NoError(t, err)
	body := `{"name":"verified","request_id":"verified_one","expired_time":-1,"unlimited_quota":true}`
	response := securityEnrollmentRequest(http.MethodPost, "/api/token/", body, "", identity, AddToken)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	proof := issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("create", nil, change.State.Version, []byte(body)), service.VerificationMethodPassword)
	response = securityEnrollmentRequest(http.MethodPost, "/api/token/", body+" ", proof, identity, AddToken)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	response = securityEnrollmentRequest(http.MethodPost, "/api/token/", body, proof, identity, AddToken)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"success":true`)
	response = securityEnrollmentRequest(http.MethodPost, "/api/token/", body, proof, identity, AddToken)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", user.Id).Count(&count).Error)
	require.EqualValues(t, 1, count)
	var token model.Token
	require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&token).Error)
	base := "/api/token/" + strconv.Itoa(token.Id)
	proof = issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("rotate", []int{token.Id}, change.State.Version, []byte(`{}`), token.CredentialVersion), service.VerificationMethodPassword)
	// An intervening rotation retires the version that the existing proof names.
	interveningProof := issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("rotate", []int{token.Id}, change.State.Version, []byte(`{}`), token.CredentialVersion), service.VerificationMethodPassword)
	response = securityEnrollmentRequest(http.MethodPost, base+"/rotate", `{}`, interveningProof, identity, withAccessTokenID(RotateTokenSecret, token.Id))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var intervening struct {
		Success bool        `json:"success"`
		Data    model.Token `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &intervening))
	require.True(t, intervening.Success, response.Body.String())
	response = securityEnrollmentRequest(http.MethodPost, base+"/rotate", `{}`, proof, identity, withAccessTokenID(RotateTokenSecret, token.Id))
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	current, err := model.GetTokenByKey(intervening.Data.Key, false)
	require.NoError(t, err)
	require.Equal(t, intervening.Data.CredentialVersion, current.CredentialVersion)
}

func TestTokenIssuanceHTTPRejectsWeakKeyWithoutMinting(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	migrateTokenControllerTestDB(t, model.DB)
	require.NoError(t, model.DB.AutoMigrate(&model.TokenCreationRequest{}, &model.TokenCreateVerificationPreference{}))
	raw := strings.Repeat("v", 30)
	body := `{"name":"weak","custom_key":"` + raw + `","expired_time":-1,"unlimited_quota":true}`
	response := securityEnrollmentRequest(http.MethodPost, "/api/token/", body, "", identity, AddToken)
	require.Contains(t, response.Body.String(), `"success":false`)
	require.NotContains(t, response.Body.String(), raw)
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", user.Id).Count(&count).Error)
	require.Zero(t, count)
}
