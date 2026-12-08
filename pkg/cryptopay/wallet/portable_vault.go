package wallet

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cryptopay/wallet/shards"
	geth "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"math/big"
)

var ErrVault = errors.New("crypto wallet vault is unavailable or locked")

// SealedVault contains one server share and authenticated ciphertext, never a
// usable key. Two recovery shares are returned once and must be held separately.
type SealedVault struct {
	Ciphertext  string `json:"-"`
	ServerShare string `json:"-"`
	Commitment  string `json:"-"`
	HotAddress  string `json:"-"`
}
type Seeds struct {
	Deposit string `json:"deposit"`
	Hot     string `json:"hot"`
}
type Vault struct {
	mu         sync.Mutex
	key        []byte
	seeds      *Seeds
	expires    time.Time
	revision   int64
	timer      *time.Timer
	generation uint64
}

func Seal(seeds Seeds) (SealedVault, []string, error) {
	deposit, err := NewDeriver(seeds.Deposit)
	if err != nil {
		return SealedVault{}, nil, ErrVault
	}
	defer clear(deposit.seed)
	hot, err := NewDeriver(seeds.Hot)
	if err != nil {
		return SealedVault{}, nil, ErrVault
	}
	defer clear(hot.seed)
	if subtle.ConstantTimeCompare(deposit.seed, hot.seed) == 1 {
		return SealedVault{}, nil, errors.New("deposit and hot wallet seeds must differ")
	}
	hotKey, hotAddress, err := hot.EVMKey(0)
	if err != nil {
		return SealedVault{}, nil, ErrVault
	}
	hotKey.D.SetInt64(0)
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return SealedVault{}, nil, err
	}
	defer clear(key)
	parts, err := shards.Split(key, 2, 3)
	if err != nil {
		return SealedVault{}, nil, err
	}
	defer func() {
		for i := range parts {
			clear(parts[i].Data)
		}
	}()
	plain, err := common.Marshal(seeds)
	if err != nil {
		return SealedVault{}, nil, ErrVault
	}
	defer clear(plain)
	block, err := aes.NewCipher(key)
	if err != nil {
		return SealedVault{}, nil, ErrVault
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return SealedVault{}, nil, ErrVault
	}
	identity := strings.ToLower(hotAddress.Hex())
	sealed := aead.Seal(nil, nil, plain, []byte("mapleai/chain-vault/v1|"+identity))
	commitment := shards.Commitment(key)
	return SealedVault{Ciphertext: base64.StdEncoding.EncodeToString(sealed), ServerShare: parts[0].String(), Commitment: hex.EncodeToString(commitment[:]), HotAddress: identity}, []string{parts[1].String(), parts[2].String()}, nil
}

func (v *Vault) Unlock(sealed SealedVault, recovery string, revision int64, ttl time.Duration) error {
	if ttl < time.Minute || ttl > 30*time.Minute {
		return ErrVault
	}
	key, err := shards.ParseAndCombine([]string{sealed.ServerShare, recovery})
	if err != nil {
		return ErrVault
	}
	defer clear(key)
	commitment := shards.Commitment(key)
	expected, err := hex.DecodeString(sealed.Commitment)
	if err != nil || subtle.ConstantTimeCompare(expected, commitment[:]) != 1 {
		return ErrVault
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return ErrVault
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return ErrVault
	}
	raw, err := base64.StdEncoding.DecodeString(sealed.Ciphertext)
	if err != nil {
		return ErrVault
	}
	plain, err := aead.Open(nil, nil, raw, []byte("mapleai/chain-vault/v1|"+sealed.HotAddress))
	if err != nil {
		return ErrVault
	}
	defer clear(plain)
	var seeds Seeds
	if common.Unmarshal(plain, &seeds) != nil {
		return ErrVault
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.clearLocked()
	v.key = append([]byte(nil), key...)
	v.seeds = &seeds
	v.revision = revision
	v.expires = time.Now().Add(ttl)
	generation := v.generation
	v.timer = time.AfterFunc(ttl, func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.generation == generation && !time.Now().Before(v.expires) {
			v.clearLocked()
		}
	})
	return nil
}
func (v *Vault) clearLocked() {
	v.generation++
	if v.timer != nil {
		v.timer.Stop()
		v.timer = nil
	}
	clear(v.key)
	v.key = nil
	if v.seeds != nil {
		v.seeds.Deposit = ""
		v.seeds.Hot = ""
	}
	v.seeds = nil
	v.expires = time.Time{}
}
func (v *Vault) Lock() { v.mu.Lock(); defer v.mu.Unlock(); v.clearLocked() }
func (v *Vault) Ready(revision int64) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if time.Now().After(v.expires) {
		v.clearLocked()
	}
	return v.seeds != nil && revision == v.revision
}

func (v *Vault) Address(index uint32, hot bool, revision int64) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.seeds == nil || time.Now().After(v.expires) {
		v.clearLocked()
		return "", ErrVault
	}
	if revision != v.revision {
		return "", ErrVault
	}
	mnemonic := v.seeds.Deposit
	if hot {
		mnemonic = v.seeds.Hot
	}
	d, err := NewDeriver(mnemonic)
	if err != nil {
		return "", ErrVault
	}
	defer clear(d.seed)
	key, address, err := d.EVMKey(index)
	if key != nil {
		key.D.SetInt64(0)
	}
	return address.Hex(), err
}

// Sign binds the exact source, chain, nonce, value, call data and gas. It does
// not broadcast. Host persistence must commit raw bytes before any send attempt.
func (v *Vault) Sign(index uint32, hot bool, revision int64, source string, chainID uint64, tx *types.Transaction) ([]byte, string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.seeds == nil || time.Now().After(v.expires) {
		v.clearLocked()
		return nil, "", ErrVault
	}
	if revision != v.revision {
		return nil, "", ErrVault
	}
	mnemonic := v.seeds.Deposit
	if hot {
		mnemonic = v.seeds.Hot
	}
	d, err := NewDeriver(mnemonic)
	if err != nil {
		return nil, "", ErrVault
	}
	defer clear(d.seed)
	key, address, err := d.EVMKey(index)
	if err != nil {
		return nil, "", ErrVault
	}
	defer key.D.SetInt64(0)
	if !geth.IsHexAddress(source) || address != geth.HexToAddress(source) || chainID == 0 || tx == nil || tx.To() == nil || tx.Value().Sign() < 0 {
		return nil, "", ErrVault
	}
	signed, err := types.SignTx(tx, types.LatestSignerForChainID(new(big.Int).SetUint64(chainID)), key)
	if err != nil {
		return nil, "", ErrVault
	}
	raw, err := signed.MarshalBinary()
	if err != nil {
		return nil, "", ErrVault
	}
	return raw, crypto.Keccak256Hash(raw).Hex(), nil
}
