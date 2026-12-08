package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cryptoChainTestContext(body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	writer := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(writer)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/admin/crypto-chain/prepare", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, writer
}
func cryptoChainTestRoot(c *gin.Context) {
	c.Set("id", 1)
	c.Set("role", common.RoleRootUser)
	c.Set("session_id", "crypto-chain-fixture-session")
	c.Set("auth_version", int64(1))
	c.Set("session_version", int64(1))
}

func TestCryptoChainTypedOperationContextRejectsAmbiguity(t *testing.T) {
	valid := `{"action":"sweep","resource":"chain:bsc","revision":2,"chain":"bsc","address_id":7,"token":"native","dry_run":true}`
	c, _ := cryptoChainTestContext(valid)
	_, first, err := decodeCryptoChainOperation(c)
	require.NoError(t, err)
	reordered := `{"dry_run":true,"token":"native","address_id":7,"chain":"bsc","revision":2,"resource":"chain:bsc","action":"sweep"}`
	c, _ = cryptoChainTestContext(reordered)
	_, second, err := decodeCryptoChainOperation(c)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	c, _ = cryptoChainTestContext(strings.Replace(valid, `"native"`, `"0x1111111111111111111111111111111111111111"`, 1))
	_, changed, err := decodeCryptoChainOperation(c)
	require.NoError(t, err)
	assert.NotEqual(t, first.Digest, changed.Digest)
	for _, invalid := range []string{
		`{"action":"wallet_lock","resource":"global","revision":0,"recovery_share":"secret"}`,
		`{"action":"wallet_lock","resource":"global","revision":0,"extra":1}`,
		`{"action":"wallet_lock","resource":"global"}`,
		`{"action":"wallet_lock","resource":"global","revision":0.5}`,
		`{"action":"wallet_unlock","resource":"global","revision":0,"recovery_share":"s","ttl_minutes":31}`,
		`{"action":"reconcile","resource":"sweep:8","revision":0,"job_id":7}`,
		`{"action":"configure","resource":"global","revision":1,"config":{"revision":2,"enabled":false,"chains":[]}}`,
		`{"action":"configure","resource":"global","revision":0,"config":{"revision":0,"enabled":false,"chains":[],"unknown":"secret"}}`,
		`{"action":"configure","resource":"global","revision":0,"config":null}`,
		valid + ` {"action":"wallet_lock"}`,
	} {
		c, _ := cryptoChainTestContext(invalid)
		_, _, err := decodeCryptoChainOperation(c)
		assert.Error(t, err, invalid)
	}
}

func TestCryptoChainPrepareReturnsDigestOnlyAndRejectsPAT(t *testing.T) {
	body := `{"action":"wallet_import","resource":"global","revision":0,"deposit_mnemonic":"fixture-deposit-secret","hot_mnemonic":"fixture-hot-secret"}`
	c, writer := cryptoChainTestContext(body)
	cryptoChainTestRoot(c)
	prepareCryptoChainOperation(c)
	assert.Equal(t, http.StatusOK, writer.Code)
	response := writer.Body.String()
	assert.Contains(t, response, `"scope":"crypto.wallet.manage"`)
	assert.Contains(t, response, `"digest":`)
	assert.NotContains(t, response, "fixture-deposit-secret")
	assert.NotContains(t, response, "fixture-hot-secret")
	assert.NotContains(t, response, "recovery_shares")
	for _, usePAT := range []bool{true, false} {
		c, writer = cryptoChainTestContext(body)
		cryptoChainTestRoot(c)
		if usePAT {
			c.Set("use_access_token", true)
		} else {
			c.Set("session_id", "")
		}
		prepareCryptoChainOperation(c)
		assert.Equal(t, http.StatusForbidden, writer.Code)
	}
	c, writer = cryptoChainTestContext(body)
	cryptoChainTestRoot(c)
	executeCryptoChainOperation(c)
	assert.Equal(t, http.StatusForbidden, writer.Code)
	assert.Contains(t, writer.Body.String(), "SECURITY_PROOF_REQUIRED")
}
