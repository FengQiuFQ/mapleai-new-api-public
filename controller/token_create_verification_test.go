package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type tokenCreateHTTPWitness struct {
	ID     int
	UserID int
}

func setupTokenCreateHTTP(t *testing.T) (*model.User, service.AuthIdentity) {
	t.Helper()
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.TokenCreateVerificationPreference{}, &tokenCreateHTTPWitness{}))
	previous := common.PasswordLoginEnabled
	common.PasswordLoginEnabled = true
	t.Cleanup(func() { common.PasswordLoginEnabled = previous })
	return user, identity
}

func tokenCreateHTTPMutation(body string) gin.HandlerFunc {
	return func(c *gin.Context) {
		authorization, ok := RequireTokenCreateVerification(c, []byte(body))
		if !ok {
			return
		}
		if err := model.WithTokenCreateVerification(c.Request.Context(), authorization, func(tx *gorm.DB) error {
			return tx.Create(&tokenCreateHTTPWitness{UserID: authorization.Identity.UserID}).Error
		}); err != nil {
			tokenCreateVerificationError(c, err)
			return
		}
		c.JSON(http.StatusCreated, gin.H{"success": true})
	}
}

func TestTokenCreateVerificationHTTPPolicyProofAndReplay(t *testing.T) {
	user, identity := setupTokenCreateHTTP(t)
	body := `{"name":"http-fixture","request_id":"fixed-fixture"}`
	response := securityEnrollmentRequest("POST", "/api/token", body, "", identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	response = securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"on","expected_version":0}`, "", identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	response = securityEnrollmentRequest("POST", "/api/token", body, "", identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusForbidden, response.Code)
	proof := issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("create", nil, 1, []byte(body)), "password")
	response = securityEnrollmentRequest("POST", "/api/token", body, proof, identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	response = securityEnrollmentRequest("POST", "/api/token", body, proof, identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusForbidden, response.Code)
	var count int64
	require.NoError(t, model.DB.Model(&tokenCreateHTTPWitness{}).Where("user_id = ?", user.Id).Count(&count).Error)
	require.Equal(t, int64(2), count)
}

func TestTokenCreateVerificationHTTPExactBodyAndPreferenceBinding(t *testing.T) {
	_, identity := setupTokenCreateHTTP(t)
	response := securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"on","expected_version":0}`, "", identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusOK, response.Code)
	body := `{"name":"fixture"}`
	proof := issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("create", nil, 1, []byte(body)), "password")
	changed := `{ "name":"fixture"}`
	response = securityEnrollmentRequest("POST", "/api/token", changed, proof, identity, tokenCreateHTTPMutation(changed))
	require.Equal(t, http.StatusForbidden, response.Code)
	response = securityEnrollmentRequest("POST", "/api/token", body, proof, identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusCreated, response.Code, "wrong body must not consume a proof for its original body")
	response = securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"off","expected_version":1}`, "", identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusForbidden, response.Code)
	proof = issueSecurityEnrollmentProof(t, identity, service.TokenCreatePreferenceOperation("off", 1), "password")
	response = securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"auto","expected_version":1}`, proof, identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusForbidden, response.Code)
	response = securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"off","expected_version":1}`, proof, identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	response = securityEnrollmentRequest("POST", "/api/token", body, "invalid-proof", identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusForbidden, response.Code, "off must still reject an explicitly supplied invalid proof")
	response = securityEnrollmentRequest("POST", "/api/token", body, "", identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusCreated, response.Code)
	response = securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"on","expected_version":1}`, "", identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusConflict, response.Code)
}

func TestTokenCreateVerificationHTTPPrepareHasNoMutation(t *testing.T) {
	_, identity := setupTokenCreateHTTP(t)
	body := `{"name":"fixture","custom_key":"test-only-body"}`
	response := securityEnrollmentRequest("POST", "/api/token/prepare-create", body, "", identity, PrepareTokenCreateVerification)
	require.Equal(t, http.StatusOK, response.Code)
	require.NotContains(t, response.Body.String(), "test-only-body")
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			State     model.TokenCreateVerificationState `json:"state"`
			Operation service.VerificationOperation      `json:"operation"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	require.False(t, payload.Data.State.Required)
	binding, err := service.BindVerificationOperation(payload.Data.Operation)
	require.NoError(t, err)
	want, err := service.BindVerificationOperation(service.TokenCreateOperation("create", nil, 0, []byte(body)))
	require.NoError(t, err)
	require.Equal(t, want, binding)
	var count int64
	require.NoError(t, model.DB.Model(&tokenCreateHTTPWitness{}).Count(&count).Error)
	require.Zero(t, count)
	for _, invalid := range []string{`[]`, `null`, `{`, ``} {
		response = securityEnrollmentRequest("POST", "/api/token/prepare-create", invalid, "", identity, PrepareTokenCreateVerification)
		var result struct {
			Success bool `json:"success"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		require.False(t, result.Success)
	}
}

func TestTokenCreateVerificationHTTPPATScopesPreserveVerificationPolicy(t *testing.T) {
	user, identity := setupTokenCreateHTTP(t)
	reader, _ := createScopedAccessToken(t, user.Id, 0, "api_key:read")
	writer, writerRow := createScopedAccessToken(t, user.Id, 0, "api_key:write")
	router := gin.New()
	router.GET("/api/token/verification", middleware.UserAuth(), GetTokenCreateVerification)
	router.PUT("/api/token/verification", middleware.UserAuth(), UpdateTokenCreateVerification)
	router.POST("/api/token/prepare-create", middleware.UserAuth(), PrepareTokenCreateVerification)
	router.POST("/api/token/", middleware.UserAuth(), tokenCreateHTTPMutation(`{"name":"pat-fixture"}`))
	request := func(method, path, body, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	require.Equal(t, http.StatusOK, request("GET", "/api/token/verification", "", reader).Code)
	require.Equal(t, http.StatusForbidden, request("GET", "/api/token/verification", "", writer).Code)
	require.Equal(t, http.StatusForbidden, request("POST", "/api/token/prepare-create", `{}`, reader).Code)
	require.Equal(t, http.StatusOK, request("POST", "/api/token/prepare-create", `{}`, writer).Code)
	response := request("PUT", "/api/token/verification", `{"mode":"off","expected_version":0}`, writer)
	require.Equal(t, http.StatusForbidden, response.Code)
	state, err := model.GetTokenCreateVerificationState(t.Context(), identity, service.TokenCreateVerificationAvailability())
	require.NoError(t, err)
	require.Equal(t, "auto", state.Mode)
	require.Zero(t, state.Version)
	proof := issueSecurityEnrollmentProof(t, identity, service.TokenCreatePreferenceOperation("off", 0), "password")
	authorization, err := service.PrepareOperationProof(proof, identity, service.TokenCreatePreferenceOperation("off", 0))
	require.NoError(t, err)
	_, err = model.SetTokenCreateVerificationPreference(t.Context(), identity, "off", 0, authorization, service.TokenCreateVerificationAvailability())
	require.NoError(t, err)
	response = request("POST", "/api/token/prepare-create", `{"name":"pat-fixture"}`, writer)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"mode":"off"`)
	require.Contains(t, response.Body.String(), `"required":false`)
	require.Equal(t, http.StatusCreated, request("POST", "/api/token/", `{"name":"pat-fixture"}`, writer).Code)
	require.Equal(t, http.StatusForbidden, request("POST", "/api/token/", `{"name":"pat-fixture"}`, reader).Code)
	response = request("PUT", "/api/token/verification", `{"mode":"on","expected_version":1}`, writer)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, http.StatusForbidden, request("POST", "/api/token/", `{"name":"pat-fixture"}`, writer).Code)
	patIdentity := service.AuthIdentity{UserID: user.Id, SessionID: model.AccessTokenSessionID(writerRow.Id), UserAuthVersion: user.AuthVersion, SessionVersion: model.AccessTokenSessionVersion}
	_, err = service.GetVerificationRequirements(patIdentity, service.VerificationScopeTokenCreate)
	require.Error(t, err, "PAT route scopes must not grant a browser-only identity proof ceremony")
}

func TestTokenCreateVerificationHTTPFailedMutationRetainsProof(t *testing.T) {
	user, identity := setupTokenCreateHTTP(t)
	response := securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"on","expected_version":0}`, "", identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusOK, response.Code)
	body := `{"name":"rollback-fixture"}`
	proof := issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("create", nil, 1, []byte(body)), "password")
	failed := func(c *gin.Context) {
		authorization, ok := RequireTokenCreateVerification(c, []byte(body))
		if !ok {
			return
		}
		err := model.WithTokenCreateVerification(c.Request.Context(), authorization, func(tx *gorm.DB) error {
			if err := tx.Create(&tokenCreateHTTPWitness{UserID: user.Id}).Error; err != nil {
				return err
			}
			return errors.New("fixture insertion rejected")
		})
		tokenCreateVerificationError(c, err)
	}
	response = securityEnrollmentRequest("POST", "/api/token", body, proof, identity, failed)
	require.Equal(t, http.StatusInternalServerError, response.Code)
	var count int64
	require.NoError(t, model.DB.Model(&tokenCreateHTTPWitness{}).Where("user_id = ?", user.Id).Count(&count).Error)
	require.Zero(t, count)
	response = securityEnrollmentRequest("POST", "/api/token", body, proof, identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	response = securityEnrollmentRequest("POST", "/api/token", body, proof, identity, tokenCreateHTTPMutation(body))
	require.Equal(t, http.StatusForbidden, response.Code)
	require.NoError(t, model.DB.Model(&tokenCreateHTTPWitness{}).Where("user_id = ?", user.Id).Count(&count).Error)
	require.EqualValues(t, 1, count)
}
