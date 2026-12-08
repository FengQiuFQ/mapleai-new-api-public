package wallet

import (
	"encoding/base64"
	"math/big"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	geth "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Published BIP39 vectors, used only for in-memory fixtures, never a live wallet.
var fixtureSeeds = Seeds{Deposit: "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", Hot: "legal winner thank year wave sausage worth useful legal winner thank yellow"}

func TestCryptoChainVaultSharesTamperingAndIdentity(t *testing.T) {
	sealed, shares, err := Seal(fixtureSeeds)
	require.NoError(t, err)
	require.Len(t, shares, 2)
	other, otherShares, err := Seal(fixtureSeeds)
	require.NoError(t, err)
	assert.NotEqual(t, sealed.Ciphertext, other.Ciphertext)
	assert.NotEqual(t, shares, otherShares)
	for _, share := range shares {
		var vault Vault
		require.NoError(t, vault.Unlock(sealed, share, 4, time.Minute))
		address, err := vault.Address(1, false, 4)
		require.NoError(t, err)
		assert.True(t, geth.IsHexAddress(address))
		assert.NotEqual(t, sealed.HotAddress, address)
		assert.True(t, vault.Ready(4))
		vault.Lock()
		assert.False(t, vault.Ready(4))
	}
	var vault Vault
	assert.Error(t, vault.Unlock(sealed, otherShares[0], 4, time.Minute))
	assert.Error(t, vault.Unlock(sealed, sealed.ServerShare, 4, time.Minute))
	assert.Error(t, vault.Unlock(sealed, shares[0], 4, 31*time.Minute))
	assert.Error(t, vault.Unlock(sealed, shares[0], 4, 0))
	tampered := sealed
	raw, err := base64.StdEncoding.DecodeString(tampered.Ciphertext)
	require.NoError(t, err)
	raw[len(raw)-1] ^= 1
	tampered.Ciphertext = base64.StdEncoding.EncodeToString(raw)
	assert.Error(t, vault.Unlock(tampered, shares[0], 4, time.Minute))
	tampered = sealed
	tampered.HotAddress = "0x1111111111111111111111111111111111111111"
	assert.Error(t, vault.Unlock(tampered, shares[0], 4, time.Minute))
	encoded, err := common.Marshal(sealed)
	require.NoError(t, err)
	assert.JSONEq(t, "{}", string(encoded))
	_, _, err = Seal(Seeds{Deposit: fixtureSeeds.Deposit, Hot: fixtureSeeds.Deposit})
	assert.Error(t, err)
	_, _, err = Seal(Seeds{Deposit: "invalid", Hot: fixtureSeeds.Hot})
	assert.Error(t, err)
}

func TestCryptoChainVaultTTLRevisionAndSignedBinding(t *testing.T) {
	sealed, shares, err := Seal(fixtureSeeds)
	require.NoError(t, err)
	var vault Vault
	require.NoError(t, vault.Unlock(sealed, shares[0], 1, time.Minute))
	source, err := vault.Address(1, false, 1)
	require.NoError(t, err)
	destination := geth.HexToAddress("0x1111111111111111111111111111111111111111")
	tx := types.NewTx(&types.LegacyTx{Nonce: 7, To: &destination, Gas: 21000, GasPrice: big.NewInt(1000000000), Value: big.NewInt(13)})
	raw, hash, err := vault.Sign(1, false, 1, source, 56, tx)
	require.NoError(t, err)
	var signed types.Transaction
	require.NoError(t, signed.UnmarshalBinary(raw))
	assert.Equal(t, hash, signed.Hash().Hex())
	assert.Equal(t, uint64(7), signed.Nonce())
	assert.Equal(t, uint64(56), signed.ChainId().Uint64())
	sender, err := types.Sender(types.LatestSignerForChainID(big.NewInt(56)), &signed)
	require.NoError(t, err)
	assert.Equal(t, geth.HexToAddress(source), sender)
	_, _, err = vault.Sign(1, false, 1, destination.Hex(), 56, tx)
	assert.Error(t, err)
	_, _, err = vault.Sign(1, false, 1, source, 0, tx)
	assert.Error(t, err)
	assert.False(t, vault.Ready(2))
	assert.True(t, vault.Ready(1))
	require.NoError(t, vault.Unlock(sealed, shares[0], 1, time.Minute))
	vault.expires = time.Now().Add(-time.Second)
	_, err = vault.Address(1, false, 1)
	assert.Error(t, err)
	assert.Empty(t, vault.key)
	require.NoError(t, vault.Unlock(sealed, shares[0], 1, time.Minute))
	vault.mu.Lock()
	vault.expires = time.Now().Add(5 * time.Millisecond)
	vault.timer.Reset(10 * time.Millisecond)
	vault.mu.Unlock()
	require.Eventually(t, func() bool {
		vault.mu.Lock()
		defer vault.mu.Unlock()
		return vault.seeds == nil && len(vault.key) == 0
	}, time.Second, 10*time.Millisecond)
}
