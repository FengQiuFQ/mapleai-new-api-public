package controller

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func multiPasskeyProof(t *testing.T, identity service.AuthIdentity, key *ecdsa.PrivateKey, operation service.VerificationOperation) string {
	t.Helper()
	request, err := common.Marshal(operation)
	require.NoError(t, err)
	begin := decodePasskeyDomainBegin(t, securityEnrollmentRequest(http.MethodPost, "/api/user/passkey/verify/begin", string(request), "", identity, PasskeyVerifyBegin))
	finish, err := common.Marshal(passkeyFinishRequest{FlowToken: begin.FlowToken, Credential: securityPasskeyResponse(t, key, begin.Options.PublicKey.Challenge, false, 0)})
	require.NoError(t, err)
	response := securityEnrollmentRequest(http.MethodPost, "/api/user/passkey/verify/finish", string(finish), "", identity, PasskeyVerifyFinish)
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	var proof service.SecurityProof
	require.NoError(t, common.Unmarshal(result.Data, &proof))
	return proof.ProofToken
}

func TestNamedPasskeyEnrollmentPreservesEveryCredential(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	keys := []*ecdsa.PrivateKey{}
	for _, name := range []string{"Phone", "Laptop"} {
		operation := service.VerificationOperation{Scope: "passkey.register"}
		proof := ""
		if len(keys) == 0 {
			proof = issueSecurityEnrollmentProof(t, identity, operation, "password")
		} else {
			proof = multiPasskeyProof(t, identity, keys[0], operation)
		}
		response := securityEnrollmentRequest(http.MethodPost, "/api/user/passkey/register/begin", "", proof, identity, PasskeyRegisterBegin)
		begin := decodePasskeyDomainBegin(t, response)
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		keys = append(keys, key)
		body, err := common.Marshal(passkeyFinishRequest{FlowToken: begin.FlowToken, Credential: securityPasskeyResponse(t, key, begin.Options.PublicKey.Challenge, true, 0), Name: name})
		require.NoError(t, err)
		response = securityEnrollmentRequest(http.MethodPost, "/api/user/passkey/register/finish", string(body), "", identity, PasskeyRegisterFinish)
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		require.True(t, result.Success, response.Body.String())
		var rotation struct {
			AccessToken string `json:"access_token"`
		}
		require.NoError(t, common.Unmarshal(result.Data, &rotation))
		identity, err = service.ParseAccessToken(rotation.AccessToken)
		require.NoError(t, err)
	}
	credentials, err := model.GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 2)
	assert.Equal(t, "Phone", credentials[0].Name)
	assert.Equal(t, "Laptop", credentials[1].Name)
	status := securityEnrollmentRequest(http.MethodGet, "/api/user/passkey", "", "", identity, PasskeyStatus)
	assert.Contains(t, status.Body.String(), `"name":"Phone"`)
	assert.Contains(t, status.Body.String(), `"name":"Laptop"`)
	assert.NotContains(t, status.Body.String(), "public_key")
	assert.NotContains(t, status.Body.String(), "credential_id")
	require.NoError(t, model.DB.First(user, user.Id).Error)
	for _, kind := range []string{"direct", "login factor", "step up"} {
		for index, key := range keys {
			t.Run(fmt.Sprintf("%s/%d", kind, index), func(t *testing.T) {
				beginPath, finishPath := "/api/user/passkey/login/begin", "/api/user/passkey/login/finish"
				beginHandler, finishHandler := PasskeyLoginBegin, PasskeyLoginFinish
				request := map[string]any{}
				if kind == "login factor" {
					pending, err := service.StartLoginVerification(user, "password", nil)
					require.NoError(t, err)
					request["flow_token"] = pending.FlowToken
					beginPath, finishPath = "/api/user/login/passkey/begin", "/api/user/login/passkey/finish"
					beginHandler, finishHandler = LoginPasskeyBegin, LoginPasskeyFinish
				} else if kind == "step up" {
					request["scope"] = service.VerificationScopePasskeyDelete
					request["context"] = map[string]any{"credential_id": credentials[index].ID}
					beginPath, finishPath = "/api/user/passkey/verify/begin", "/api/user/passkey/verify/finish"
					beginHandler, finishHandler = PasskeyVerifyBegin, PasskeyVerifyFinish
				}
				begin := decodePasskeyDomainBegin(t, passkeyDomainRequest(t, beginPath, request, identity, "https://example.com", beginHandler))
				counter := uint32(2)
				if kind == "step up" {
					counter = 3
				}
				assertion := securityPasskeyResponse(t, key, begin.Options.PublicKey.Challenge, false, counter)
				if kind == "direct" {
					encoded, err := common.Marshal(passkeyDomainAssertion(t, key, begin.Options.PublicKey.Challenge, "example.com", "https://example.com", user.Id, true))
					require.NoError(t, err)
					assertion = encoded
				}
				finish := map[string]any{"flow_token": begin.FlowToken, "credential": assertion}
				if kind == "login factor" {
					finish["flow_token"], finish["passkey_flow_token"] = request["flow_token"], begin.FlowToken
				}
				response := passkeyDomainRequest(t, finishPath, finish, identity, "https://example.com", finishHandler)
				var result securityEnrollmentResponse
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
				require.True(t, result.Success, response.Body.String())
			})
		}
	}
}

func TestPasskeyDeleteProofNamesExactlyOneCredential(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	key := newSecurityLoginPasskey(t, user.Id)
	newSecurityLoginPasskey(t, user.Id)
	credentials, err := model.GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 2)
	first, second := credentials[0], credentials[1]
	context, err := common.Marshal(service.PasskeyCredentialContext{CredentialID: first.ID})
	require.NoError(t, err)
	operation := service.VerificationOperation{Scope: "passkey.delete", Context: context}
	proof := multiPasskeyProof(t, identity, key, operation)
	handler := func(id int) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Params = gin.Params{{Key: "credential_id", Value: fmt.Sprint(id)}}
			PasskeyDelete(c)
		}
	}
	wrong := securityEnrollmentRequest(http.MethodDelete, "/api/user/passkey/second", "", proof, identity, handler(second.ID))
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(wrong.Body.Bytes(), &result))
	assert.False(t, result.Success)
	credentials, err = model.GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 2)
	// A mismatched proof may be consumed; obtain an independently authorized proof.
	proof = multiPasskeyProof(t, identity, key, operation)
	response := securityEnrollmentRequest(http.MethodDelete, "/api/user/passkey/first", "", proof, identity, handler(first.ID))
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	credentials, err = model.GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 1)
	assert.Equal(t, second.ID, credentials[0].ID)
}

func TestPasskeyRenameRejectsCrossAccountAndInvalidNames(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	owned := model.PasskeyCredential{UserID: user.Id, CredentialID: "rename-owned", PublicKey: "key", Name: "Owned"}
	other := model.PasskeyCredential{UserID: user.Id + 1, CredentialID: "rename-other", PublicKey: "key", Name: "Other"}
	require.NoError(t, model.DB.Create(&owned).Error)
	require.NoError(t, model.DB.Create(&other).Error)
	for _, test := range []struct {
		id      int
		name    string
		success bool
	}{{owned.ID, " New name ", true}, {other.ID, "Stolen", false}, {owned.ID, strings.Repeat("x", 101), false}, {owned.ID, "\n", false}} {
		body, err := common.Marshal(map[string]string{"name": test.name})
		require.NoError(t, err)
		response := securityEnrollmentRequest(http.MethodPatch, "/api/user/passkey/rename", string(body), "", identity, func(c *gin.Context) {
			c.Params = gin.Params{{Key: "credential_id", Value: fmt.Sprint(test.id)}}
			PasskeyRename(c)
		})
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		assert.Equal(t, test.success, result.Success, response.Body.String())
	}
	require.NoError(t, model.DB.First(&owned, owned.ID).Error)
	require.NoError(t, model.DB.First(&other, other.ID).Error)
	assert.Equal(t, "New name", owned.Name)
	assert.Equal(t, "Other", other.Name)
}

func TestPasskeyDiscoverableLoginKeepsCeremonyAndCredentialInOneTenant(t *testing.T) {
	for _, mismatch := range []string{"ceremony tenant", "credential tenant"} {
		t.Run(mismatch, func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			key := newSecurityLoginPasskey(t, user.Id)
			inTenant := func(id int, handler gin.HandlerFunc) gin.HandlerFunc {
				return func(c *gin.Context) {
					if id > 0 {
						c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: id, Domain: "example.com"}))
					}
					handler(c)
				}
			}
			beginTenant := 0
			if mismatch == "credential tenant" {
				beginTenant = 91
			}
			begin := decodePasskeyDomainBegin(t, passkeyDomainRequest(t, "/api/user/passkey/login/begin", map[string]any{}, service.AuthIdentity{}, "https://example.com", inTenant(beginTenant, PasskeyLoginBegin)))
			body := map[string]any{"flow_token": begin.FlowToken, "credential": passkeyDomainAssertion(t, key, begin.Options.PublicKey.Challenge, "example.com", "https://example.com", user.Id, true)}
			response := passkeyDomainRequest(t, "/api/user/passkey/login/finish", body, service.AuthIdentity{}, "https://example.com", inTenant(91, PasskeyLoginFinish))
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success, response.Body.String())
			count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			assert.EqualValues(t, 1, count)
			if mismatch == "ceremony tenant" {
				response = passkeyDomainRequest(t, "/api/user/passkey/login/finish", body, service.AuthIdentity{}, "https://example.com", PasskeyLoginFinish)
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
				assert.True(t, result.Success, "wrong tenant did not consume the original ceremony: %s", response.Body.String())
			}
		})
	}
}

func TestPasskeyManagementRejectsAnotherTenant(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	newSecurityLoginPasskey(t, user.Id)
	credentials, err := model.GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 1)
	for _, test := range []struct {
		name, method, body string
		handler            gin.HandlerFunc
	}{
		{"status", http.MethodGet, "", PasskeyStatus},
		{"register begin", http.MethodPost, "", PasskeyRegisterBegin},
		{"register finish", http.MethodPost, `{}`, PasskeyRegisterFinish},
		{"verify begin", http.MethodPost, `{"scope":"passkey.register"}`, PasskeyVerifyBegin},
		{"verify finish", http.MethodPost, `{}`, PasskeyVerifyFinish},
		{"delete", http.MethodDelete, "", PasskeyDelete},
		{"rename", http.MethodPatch, `{"name":"Other tenant"}`, PasskeyRename},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := securityEnrollmentRequest(test.method, "/api/user/passkey", test.body, "", identity, func(c *gin.Context) {
				c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 91}))
				c.Params = gin.Params{{Key: "credential_id", Value: fmt.Sprint(credentials[0].ID)}}
				test.handler(c)
			})
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success, response.Body.String())
			assert.NotContains(t, response.Body.String(), `"credentials"`)
		})
	}
	var stored model.PasskeyCredential
	require.NoError(t, model.DB.First(&stored, credentials[0].ID).Error)
	assert.Equal(t, credentials[0].Name, stored.Name)
	var flowCount int64
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Count(&flowCount).Error)
	assert.Zero(t, flowCount, "cross-tenant requests must not create ceremonies")
}

func TestPasskeyDiscoverableLoginRejectsUnrelatedUserHandle(t *testing.T) {
	for _, handle := range []string{"999999", "not-a-user-id"} {
		t.Run(handle, func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			key := newSecurityLoginPasskey(t, user.Id)
			begin := decodePasskeyDomainBegin(t, passkeyDomainRequest(t, "/api/user/passkey/login/begin", map[string]any{}, service.AuthIdentity{}, "https://example.com", PasskeyLoginBegin))
			assertion := passkeyDomainAssertion(t, key, begin.Options.PublicKey.Challenge, "example.com", "https://example.com", user.Id, true)
			assertion["response"].(map[string]any)["userHandle"] = base64.RawURLEncoding.EncodeToString([]byte(handle))
			response := passkeyDomainRequest(t, "/api/user/passkey/login/finish", map[string]any{"flow_token": begin.FlowToken, "credential": assertion}, service.AuthIdentity{}, "https://example.com", PasskeyLoginFinish)
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success, response.Body.String())
			count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			assert.EqualValues(t, 1, count)
		})
	}
}
