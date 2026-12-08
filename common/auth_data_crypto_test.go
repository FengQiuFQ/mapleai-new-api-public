package common

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testAuthDataKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func TestAuthDataEncryptionAndBlindIndexDomains(t *testing.T) {
	require.NoError(t, ConfigureAuthDataKey(testAuthDataKey))
	t.Cleanup(func() { require.NoError(t, ConfigureAuthDataKey(testAuthDataKey)) })
	first, err := SealAuthData("users.github_id", "h:provider-issued-subject")
	require.NoError(t, err)
	second, err := SealAuthData("users.github_id", "h:provider-issued-subject")
	require.NoError(t, err)
	assert.NotEqual(t, first, second)
	assert.NotContains(t, first, "provider-issued-subject")
	plaintext, err := OpenAuthData("users.github_id", first)
	require.NoError(t, err)
	assert.Equal(t, "h:provider-issued-subject", plaintext)
	_, err = OpenAuthData("users.discord_id", first)
	assert.ErrorIs(t, err, ErrAuthDataKey)
	_, err = OpenAuthData("users.github_id", first[:len(first)-1]+"!")
	assert.ErrorIs(t, err, ErrAuthDataKey)
	plain, err := OpenAuthData("users.github_id", "legacy-subject")
	require.NoError(t, err)
	assert.Equal(t, "legacy-subject", plain)
	hashes := map[string]bool{}
	for _, input := range []struct {
		domain, provider string
		tenant           int
		subject          string
	}{
		{"users", "github", 0, "42"}, {"users", "github", 7, "42"}, {"users", "discord", 0, "42"},
		{"external_identity_claims", "github", 0, "42"}, {"users", "github", 0, " 42"},
	} {
		hash, err := AuthSubjectHash(input.domain, input.provider, input.tenant, input.subject)
		require.NoError(t, err)
		assert.Len(t, hash, 64)
		_, err = hex.DecodeString(hash)
		require.NoError(t, err)
		assert.False(t, hashes[hash])
		hashes[hash] = true
	}
	require.NoError(t, ConfigureAuthDataKey(strings.Repeat("ff", 32)))
	_, err = OpenAuthData("users.github_id", first)
	assert.ErrorIs(t, err, ErrAuthDataKey)
	for _, invalid := range []string{"", "short", strings.Repeat("x", 64)} {
		assert.ErrorIs(t, ConfigureAuthDataKey(invalid), ErrAuthDataKey)
	}
}
