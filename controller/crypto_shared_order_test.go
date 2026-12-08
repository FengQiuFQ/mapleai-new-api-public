package controller

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCryptoSharedOrderProofBindsEverySettlementField(t *testing.T) {
	hash := "0x" + strings.Repeat("a", 64)
	body := fmt.Sprintf(`{"action":"shared_confirm","resource":"shared_order:7","revision":3,"order_id":7,"tx_hash":%q,"log_index":1,"note":"receipt"}`, hash)
	c, _ := cryptoChainTestContext(body)
	_, baseline, err := decodeCryptoChainOperation(c)
	require.NoError(t, err)
	for _, mutate := range [][2]string{{`"log_index":1`, `"log_index":2`}, {`"revision":3`, `"revision":4`}, {`"receipt"`, `"different"`}, {hash, "0x" + strings.Repeat("b", 64)}} {
		c, _ := cryptoChainTestContext(strings.Replace(body, mutate[0], mutate[1], 1))
		_, changed, err := decodeCryptoChainOperation(c)
		require.NoError(t, err)
		assert.NotEqual(t, baseline.Digest, changed.Digest)
	}
	for _, invalid := range []string{
		strings.Replace(body, `"resource":"shared_order:7"`, `"resource":"shared_order:8"`, 1),
		strings.Replace(body, `"log_index":1`, `"log_index":-1`, 1),
		strings.Replace(body, `"log_index":1`, `"log_index":null`, 1),
		strings.Replace(body, `"note":"receipt"`, `"note":"`+strings.Repeat("注", 201)+`"`, 1),
		strings.Replace(body, hash, "0x"+strings.Repeat("z", 64), 1),
		strings.Replace(body, `"action":"shared_confirm"`, `"action":"shared_cancel"`, 1),
		`{"action":"configure","resource":"global","revision":0,"config":{"revision":0,"enabled":false,"chains":[],"shared_address":{"chains":{"bsc":{"enabled":true,"receive_address":"x","tokens":[],"hidden":1}}}}}`,
	} {
		c, _ := cryptoChainTestContext(invalid)
		_, _, err := decodeCryptoChainOperation(c)
		assert.Error(t, err)
	}
	c, writer := cryptoChainTestContext(body)
	cryptoChainTestRoot(c)
	executeCryptoChainOperation(c)
	assert.Equal(t, http.StatusForbidden, writer.Code)
	assert.Contains(t, writer.Body.String(), "SECURITY_PROOF_REQUIRED")
}

func TestCryptoSharedOrderRequiresMainSiteSession(t *testing.T) {
	c, _ := cryptoChainTestContext(`{}`)
	cryptoChainTestRoot(c)
	assert.True(t, requireCryptoSharedUser(c))
	for _, mode := range []string{"pat", "subsite", "no-session"} {
		c, writer := cryptoChainTestContext(`{}`)
		cryptoChainTestRoot(c)
		switch mode {
		case "pat":
			c.Set("use_access_token", true)
		case "subsite":
			c.Set("user_subsite_id", 7)
		case "no-session":
			c.Set("session_id", "")
		}
		assert.False(t, requireCryptoSharedUser(c))
		assert.Equal(t, http.StatusForbidden, writer.Code)
	}
}
