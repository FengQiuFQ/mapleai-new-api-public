package controller

import (
	"encoding/base64"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

func TestTokenSecretHTTPExactProofAndOneTimeLifecycle(t *testing.T) {
	require.NoError(t, common.ConfigureAuthDataKey("1919191919191919191919191919191919191919191919191919191919191919"))
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}, &model.TeamToken{}, &model.TokenSecret{}, &model.TokenCreateVerificationPreference{}))
	raw := "legacy-http-secret-random-fixture"
	token := model.Token{UserId: user.Id, Name: "legacy", Key: raw, Status: 1, UnlimitedQuota: true, ExpiredTime: -1}
	require.NoError(t, model.DB.Create(&token).Error)
	require.NoError(t, model.MigrateTokenCredentials(model.DB))
	base := "/api/token/" + strconv.Itoa(token.Id)
	response := securityEnrollmentRequest(http.MethodPost, base+"/key", "{}", "", identity, withAccessTokenID(GetTokenKey, token.Id))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), raw)
	operation := service.TokenSecretOperation(token.Id, 1, "claim", []byte(`{}`))
	proof := issueSecurityEnrollmentProof(t, identity, operation, service.VerificationMethodPassword)
	response = securityEnrollmentRequest(http.MethodPost, base+"/key", "{}", proof, identity, withAccessTokenID(GetTokenKey, token.Id))
	require.Contains(t, response.Body.String(), raw)
	response = securityEnrollmentRequest(http.MethodPost, base+"/key", "{}", proof, identity, withAccessTokenID(GetTokenKey, token.Id))
	require.Equal(t, http.StatusForbidden, response.Code)
	require.NotContains(t, response.Body.String(), raw)
	envelope := model.TokenSecretEnvelope{Version: 1, KDF: model.TokenSecretKDF{Algo: "PBKDF2-SHA256", Iterations: 310000, Salt: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))}, Sealed: base64.StdEncoding.EncodeToString(make([]byte, 96))}
	encoded, err := common.Marshal(envelope)
	require.NoError(t, err)
	operation = service.TokenSecretOperation(token.Id, 1, "seal", encoded)
	proof = issueSecurityEnrollmentProof(t, identity, operation, service.VerificationMethodPassword)
	response = securityEnrollmentRequest(http.MethodPut, base+"/secret", string(encoded)+" ", proof, identity, withAccessTokenID(SaveTokenSecret, token.Id))
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	response = securityEnrollmentRequest(http.MethodPut, base+"/secret", string(encoded), proof, identity, withAccessTokenID(SaveTokenSecret, token.Id))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"success":true`)
	require.NotContains(t, response.Body.String(), envelope.Sealed)
	response = securityEnrollmentRequest(http.MethodPost, base+"/secret/read", "{}", proof, identity, withAccessTokenID(ReadTokenSecret, token.Id))
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	operation = service.TokenSecretOperation(token.Id, 1, "read", []byte(`{}`))
	proof = issueSecurityEnrollmentProof(t, identity, operation, service.VerificationMethodPassword)
	response = securityEnrollmentRequest(http.MethodPost, base+"/secret/read", "{}", proof, identity, withAccessTokenID(ReadTokenSecret, token.Id))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), envelope.Sealed)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	operation = service.TokenCreateOperation("rotate", []int{token.Id}, 0, []byte(`{}`), 1)
	proof = issueSecurityEnrollmentProof(t, identity, operation, service.VerificationMethodPassword)
	response = securityEnrollmentRequest(http.MethodPost, base+"/rotate", "{}", proof, identity, withAccessTokenID(RotateTokenSecret, token.Id))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var result struct {
		Success bool        `json:"success"`
		Data    model.Token `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success)
	require.NotEmpty(t, result.Data.Key)
	require.NotEqual(t, raw, result.Data.Key)
	_, err = model.ValidateUserToken(raw)
	require.Error(t, err)
	_, err = model.ValidateUserToken(result.Data.Key)
	require.NoError(t, err)
	response = securityEnrollmentRequest(http.MethodGet, base, "", "", identity, withAccessTokenID(GetToken, token.Id))
	require.NotContains(t, response.Body.String(), result.Data.Key)
	response = securityEnrollmentRequest(http.MethodPost, "/api/token/batch/keys", `{"ids":[`+strconv.Itoa(token.Id)+`]}`, "", identity, GetTokenKeysBatch)
	require.Equal(t, http.StatusConflict, response.Code)
	require.NotContains(t, response.Body.String(), result.Data.Key)
	// Audit data names actions and versions, never the raw credential or seal.
	var audit []model.AuditLog
	require.NoError(t, model.LOG_DB.Find(&audit).Error)
	auditJSON, _ := common.Marshal(audit)
	require.NotContains(t, string(auditJSON), raw)
	require.NotContains(t, string(auditJSON), result.Data.Key)
	require.NotContains(t, string(auditJSON), envelope.Sealed)
}

func TestOrdinaryTokenEndpointsRejectActiveAndRevokedTeamBindings(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(strconv.FormatBool(revoked), func(t *testing.T) {
			db := setupTokenControllerTestDB(t)
			token := seedToken(t, db, 1, "team-bound", "team-secret-fixture")
			require.NoError(t, db.Create(&model.TeamToken{TeamID: 7, TokenID: token.Id, UserID: 1, Revoked: revoked}).Error)
			for _, operation := range []string{"get", "key", "update", "delete", "batch"} {
				ctx, rec := newAuthenticatedContext(t, http.MethodPost, "/api/token/", nil, 1)
				ctx.Params = append(ctx.Params, struct{ Key, Value string }{Key: "id", Value: strconv.Itoa(token.Id)})
				switch operation {
				case "get":
					GetToken(ctx)
				case "key":
					GetTokenKey(ctx)
				case "delete":
					DeleteToken(ctx)
				case "update":
					ctx.Request.Body = http.NoBody
					body := `{"id":` + strconv.Itoa(token.Id) + `,"name":"hijack","unlimited_quota":true,"expired_time":-1}`
					ctx.Request.Body = io.NopCloser(strings.NewReader(body))
					UpdateToken(ctx)
				case "batch":
					ctx.Request.Body = io.NopCloser(strings.NewReader(`{"ids":[` + strconv.Itoa(token.Id) + `]}`))
					DeleteTokenBatch(ctx)
				}
				require.NotContains(t, rec.Body.String(), token.Key, operation)
				var result struct{ Success bool }
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
				require.False(t, result.Success, operation)
			}
			var preserved model.Token
			require.NoError(t, db.First(&preserved, token.Id).Error)
			require.Equal(t, "team-bound", preserved.Name)
		})
	}
}
