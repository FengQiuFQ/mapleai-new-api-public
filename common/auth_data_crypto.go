package common

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
)

const AuthDataSealedPrefix = "enc:auth:v1:"

var authDataKey atomic.Pointer[[32]byte]
var ErrAuthDataKey = errors.New("authentication data installation key is unavailable or invalid")

// ConfigureAuthDataKey receives the durable deployment key before any auth data
// is read. Session/CryptoSecret defaults never substitute for this key.
func ConfigureAuthDataKey(keyHex string) error {
	raw, err := hex.DecodeString(strings.TrimSpace(keyHex))
	if err != nil || len(raw) != 32 {
		return ErrAuthDataKey
	}
	var key [32]byte
	copy(key[:], raw)
	authDataKey.Store(&key)
	return nil
}

func authDataCipher() (cipher.AEAD, error) {
	key := authDataKey.Load()
	if key == nil {
		return nil, ErrAuthDataKey
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, ErrAuthDataKey
	}
	return cipher.NewGCM(block)
}

func SealAuthData(domain, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	aead, err := authDataCipher()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), []byte(domain))
	return AuthDataSealedPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// OpenAuthData accepts legacy plaintext only for the upgrade/backfill window.
// A value bearing the sealed prefix must authenticate successfully.
func OpenAuthData(domain, value string) (string, error) {
	if !strings.HasPrefix(value, AuthDataSealedPrefix) {
		return value, nil
	}
	aead, err := authDataCipher()
	if err != nil {
		return "", err
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, AuthDataSealedPrefix))
	if err != nil || len(raw) < aead.NonceSize()+aead.Overhead() {
		return "", ErrAuthDataKey
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(domain))
	if err != nil {
		return "", ErrAuthDataKey
	}
	return string(plain), nil
}

// AuthSubjectHash separates identity namespaces and tenant ownership while
// preventing an offline dictionary of low-entropy provider subjects.
func AuthSubjectHash(domain, provider string, subsiteID int, subject string) (string, error) {
	key := authDataKey.Load()
	if key == nil {
		return "", ErrAuthDataKey
	}
	mac := hmac.New(sha256.New, key[:])
	for _, part := range []string{domain, strings.ToLower(strings.TrimSpace(provider)), strconv.Itoa(subsiteID), subject} {
		_, _ = mac.Write([]byte(part))
		_, _ = mac.Write([]byte{0})
	}
	return hex.EncodeToString(mac.Sum(nil)), nil
}
