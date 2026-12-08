// Package humancheck implements the server side of the Cap proof-of-work
// widget (https://github.com/tiagozip/cap, Apache-2.0) natively, so the
// gateway needs no extra service. It issues stateless signed challenges,
// verifies solutions, rejects replays and hands out short-lived, single-use
// verification tokens bound to one scope.
package humancheck

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// Scopes bind a challenge and its verification token to one protected action,
// so a token solved for one route cannot unlock another.
const (
	CapScopeLogin    = "login"
	CapScopeRegister = "register"
	CapScopeEmail    = "email"
	CapScopeReset    = "reset"
	CapScopeCheckin  = "checkin"
)

var capScopes = []string{CapScopeLogin, CapScopeRegister, CapScopeEmail, CapScopeReset, CapScopeCheckin}

// IsCapScope reports whether scope is a known Cap scope.
func IsCapScope(scope string) bool {
	return slices.Contains(capScopes, scope)
}

var (
	// ErrCapFailed marks a rejected challenge, solution or token. Wrapped
	// errors carry a reason for server logs; clients only see a generic text.
	ErrCapFailed = errors.New("cap verification failed")
	// ErrCapUnavailable marks a store failure; callers fail closed.
	ErrCapUnavailable = errors.New("cap verification unavailable")

	errCapMalformedRequest = fmt.Errorf("%w: malformed_request", ErrCapFailed)
	errCapInvalidToken     = fmt.Errorf("%w: invalid_token", ErrCapFailed)
	errCapExpired          = fmt.Errorf("%w: expired", ErrCapFailed)
	errCapInvalidSolutions = fmt.Errorf("%w: invalid_solutions", ErrCapFailed)
	errCapInvalidSolution  = fmt.Errorf("%w: invalid_solution", ErrCapFailed)
	errCapAlreadyRedeemed  = fmt.Errorf("%w: already_redeemed", ErrCapFailed)
	errCapTokenMalformed   = fmt.Errorf("%w: verification_token_malformed", ErrCapFailed)
	errCapTokenUnknown     = fmt.Errorf("%w: verification_token_unknown", ErrCapFailed)
	errCapTokenExpired     = fmt.Errorf("%w: verification_token_expired", ErrCapFailed)
	errCapScopeMismatch    = fmt.Errorf("%w: verification_token_scope_mismatch", ErrCapFailed)
)

const (
	// capFormatSHA256 is widget challenge format 1: SHA-256 puzzles whose
	// salts and targets are derived from the challenge token.
	capFormatSHA256 = 1

	capMaxTokenLength = 2048
	// capMaxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER; the widget
	// sends nonces as JSON numbers.
	capMaxSafeInteger = 1<<53 - 1

	capVerificationIDBytes     = 8
	capVerificationSecretBytes = 24

	capKeyLabel = "mapleai/cap/challenge-token/v1"
)

// capTokenHeader is base64url(`{"alg":"HS256","typ":"JWT"}`). The challenge
// token is JWT-shaped because the widget reads iat/exp from its payload to
// schedule refreshes; only this exact header is accepted (no alg agility).
var capTokenHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

// capClaims is the signed challenge payload. Timestamps are milliseconds, as
// the widget expects.
type capClaims struct {
	V   int    `json:"v"`
	N   string `json:"n"`
	C   int    `json:"c"`
	S   int    `json:"s"`
	D   int    `json:"d"`
	Sk  string `json:"sk"`
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
}

// capProtocol is one widget challenge format. Format 1 (SHA-256) is the only
// one today; a GPU-resistant format (the widget's format 2 with HashWX) can be
// added as another implementation keyed by its claims version.
type capProtocol interface {
	// fillClaims sets the format parameters of a new challenge.
	fillClaims(claims *capClaims, settings system_setting.MapleCapSettings)
	// body is the widget response for a signed challenge token.
	body(token string, claims capClaims) any
	// verify checks the submitted solutions against the signed claims.
	verify(token string, claims capClaims, solutions []common.RawMessage) error
}

var capProtocols = map[int]capProtocol{capFormatSHA256: capSHA256Protocol{}}

// CapRedeemResult is the verification token returned to the widget.
type CapRedeemResult struct {
	Token   string
	Expires int64
}

// Cap issues and verifies Cap challenges against one token store.
type Cap struct {
	store capStore
}

// NewMemoryCap keeps replay markers and verification tokens in process memory,
// bounded to capacity entries each. It suits single-instance deployments.
func NewMemoryCap(capacity int) *Cap {
	return &Cap{store: newMemoryCapStore(capacity)}
}

// NewRedisCap keeps replay markers and verification tokens in Redis, shared by
// every instance.
func NewRedisCap() *Cap {
	return &Cap{store: redisCapStore{}}
}

const capMemoryStoreCapacity = 100_000

var defaultCap = sync.OnceValue(func() *Cap {
	if common.RedisEnabled {
		return NewRedisCap()
	}
	return NewMemoryCap(capMemoryStoreCapacity)
})

// DefaultCap returns the process-wide Cap verifier, backed by Redis when it is
// enabled and by a bounded in-memory store otherwise.
func DefaultCap() *Cap {
	return defaultCap()
}

// capSigningKey derives the challenge MAC key from SESSION_SECRET with a
// domain-separation label, so it never equals a key used elsewhere.
func capSigningKey() []byte {
	mac := hmac.New(sha256.New, []byte(common.SessionSecret))
	mac.Write([]byte(capKeyLabel))
	return mac.Sum(nil)
}

func capSign(signingInput string) string {
	mac := hmac.New(sha256.New, capSigningKey())
	mac.Write([]byte(signingInput))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func randomHex(size int) string {
	buf := make([]byte, size)
	_, _ = rand.Read(buf) // crypto/rand.Read never fails since Go 1.24.
	return hex.EncodeToString(buf)
}

// Challenge issues a signed challenge for scope. The body is the widget's
// challenge response.
func (e *Cap) Challenge(scope string, now time.Time) (any, error) {
	if !IsCapScope(scope) {
		return nil, errCapMalformedRequest
	}
	settings := system_setting.GetCapSettings()
	protocol := capProtocols[capFormatSHA256]
	claims := capClaims{
		V:   capFormatSHA256,
		N:   randomHex(16),
		Sk:  scope,
		Iat: now.UnixMilli(),
		Exp: now.Add(settings.ChallengeTTL()).UnixMilli(),
	}
	protocol.fillClaims(&claims, settings)
	payload, err := common.Marshal(claims)
	if err != nil {
		return nil, err
	}
	signingInput := capTokenHeader + "." + base64.RawURLEncoding.EncodeToString(payload)
	return protocol.body(signingInput+"."+capSign(signingInput), claims), nil
}

// verifyCapToken checks the challenge token signature and scope and returns
// its claims and signature. The signature identifies the challenge for replay
// protection.
func verifyCapToken(token, scope string) (capClaims, string, error) {
	var claims capClaims
	if len(token) > capMaxTokenLength {
		return claims, "", errCapInvalidToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != capTokenHeader {
		return claims, "", errCapInvalidToken
	}
	// Comparing the canonical encodings also rejects malleable variants.
	if !hmac.Equal([]byte(parts[2]), []byte(capSign(parts[0]+"."+parts[1]))) {
		return claims, "", errCapInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || common.Unmarshal(payload, &claims) != nil {
		return claims, "", errCapInvalidToken
	}
	if _, known := capProtocols[claims.V]; !known || claims.Sk != scope {
		return claims, "", errCapInvalidToken
	}
	return claims, parts[2], nil
}

// Redeem verifies a widget redeem body for scope and, on success, issues a
// single-use verification token. A challenge is marked used only after its
// proof of work verifies, so an invalid attempt never burns a real visitor's
// challenge.
func (e *Cap) Redeem(ctx context.Context, scope string, body []byte, now time.Time) (CapRedeemResult, error) {
	var request struct {
		Token     string              `json:"token"`
		Solutions []common.RawMessage `json:"solutions"`
	}
	if common.Unmarshal(body, &request) != nil || request.Token == "" || request.Solutions == nil {
		return CapRedeemResult{}, errCapMalformedRequest
	}
	claims, signature, err := verifyCapToken(request.Token, scope)
	if err != nil {
		return CapRedeemResult{}, err
	}
	if claims.Exp <= now.UnixMilli() {
		return CapRedeemResult{}, errCapExpired
	}
	if err := capProtocols[claims.V].verify(request.Token, claims, request.Solutions); err != nil {
		return CapRedeemResult{}, err
	}
	fresh, err := e.store.consumeOnce(ctx, signature, time.Duration(claims.Exp-now.UnixMilli())*time.Millisecond, now)
	if err != nil {
		return CapRedeemResult{}, fmt.Errorf("%w: %w", ErrCapUnavailable, err)
	}
	if !fresh {
		return CapRedeemResult{}, errCapAlreadyRedeemed
	}
	tokenTTL := system_setting.GetCapSettings().TokenTTL()
	id := randomHex(capVerificationIDBytes)
	secret := randomHex(capVerificationSecretBytes)
	record := capTokenRecord{Scope: scope, Exp: now.Add(tokenTTL).UnixMilli()}
	if err := e.store.putToken(ctx, capTokenKey(id, secret), record, tokenTTL, now); err != nil {
		return CapRedeemResult{}, fmt.Errorf("%w: %w", ErrCapUnavailable, err)
	}
	return CapRedeemResult{Token: id + ":" + secret, Expires: record.Exp}, nil
}

// Take consumes a verification token for scope. The token is deleted whatever
// the outcome, so it works at most once.
func (e *Cap) Take(ctx context.Context, scope, token string, now time.Time) error {
	id, secret, ok := strings.Cut(token, ":")
	if !ok || len(id) != 2*capVerificationIDBytes || len(secret) != 2*capVerificationSecretBytes ||
		!isLowerHex(id) || !isLowerHex(secret) {
		return errCapTokenMalformed
	}
	// Lookup is by hash of the secret, so no secret is ever compared directly.
	record, found, err := e.store.takeToken(ctx, capTokenKey(id, secret))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCapUnavailable, err)
	}
	if !found {
		return errCapTokenUnknown
	}
	if record.Exp <= now.UnixMilli() {
		return errCapTokenExpired
	}
	if record.Scope != scope {
		return errCapScopeMismatch
	}
	return nil
}

func capTokenKey(id, secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return id + ":" + hex.EncodeToString(sum[:])
}

func isLowerHex(value string) bool {
	for i := range len(value) {
		ch := value[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// capSHA256Protocol is widget format 1.
type capSHA256Protocol struct{}

type capSHA256Challenge struct {
	Challenge struct {
		C int `json:"c"`
		S int `json:"s"`
		D int `json:"d"`
	} `json:"challenge"`
	Token   string `json:"token"`
	Expires int64  `json:"expires"`
}

func (capSHA256Protocol) fillClaims(claims *capClaims, settings system_setting.MapleCapSettings) {
	claims.C = settings.ChallengeCount
	claims.S = settings.ChallengeSize
	claims.D = settings.Difficulty
}

func (capSHA256Protocol) body(token string, claims capClaims) any {
	var response capSHA256Challenge
	response.Challenge.C = claims.C
	response.Challenge.S = claims.S
	response.Challenge.D = claims.D
	response.Token = token
	response.Expires = claims.Exp
	return response
}

func (capSHA256Protocol) verify(token string, claims capClaims, solutions []common.RawMessage) error {
	// The widget's solver accepts at most 16 target hex digits (64 bits).
	if claims.C < 1 || claims.C > 1000 || claims.S < 1 || claims.S > 256 || claims.D < 1 || claims.D > 16 {
		return errCapInvalidToken
	}
	if len(solutions) != claims.C {
		return errCapInvalidSolutions
	}
	for i, raw := range solutions {
		nonce := string(raw)
		// Only canonical non-negative integers: this is exactly the text the
		// widget hashed (JavaScript String(n)), with no sign, exponent,
		// fraction, leading zero or quoting.
		if len(nonce) == 0 || len(nonce) > 16 || (len(nonce) > 1 && nonce[0] == '0') {
			return errCapInvalidSolutions
		}
		value, err := strconv.ParseUint(nonce, 10, 64)
		if err != nil || value > capMaxSafeInteger {
			return errCapInvalidSolutions
		}
		salt, target := CapPuzzle(token, i+1, claims.S, claims.D)
		digest := sha256.Sum256([]byte(salt + nonce))
		if !strings.HasPrefix(hex.EncodeToString(digest[:]), target) {
			return errCapInvalidSolution
		}
	}
	return nil
}

const (
	fnvOffsetBasis uint32 = 2166136261
	fnvPrime       uint32 = 16777619
)

func fnv1a(hash uint32, text string) uint32 {
	for i := range len(text) {
		hash ^= uint32(text[i])
		hash *= fnvPrime
	}
	return hash
}

// capPRNG is the widget's prng: an xorshift32 stream seeded with seed and
// rendered as zero-padded lowercase hex, truncated to length characters.
func capPRNG(seed uint32, length int) string {
	const digits = "0123456789abcdef"
	state := seed
	out := make([]byte, 0, length+8)
	for len(out) < length {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		for shift := 28; shift >= 0; shift -= 4 {
			out = append(out, digits[(state>>uint(shift))&0xf])
		}
	}
	return string(out[:length])
}

// CapPuzzle derives the salt and target of puzzle index (1-based) of a format
// 1 challenge, exactly as the widget does: prng(token+index, saltSize) and
// prng(token+index+"d", difficulty), each seeded with FNV-1a 32 of its text.
// Challenge tokens are ASCII, so bytes equal the widget's UTF-16 code units.
func CapPuzzle(token string, index, saltSize, difficulty int) (salt, target string) {
	saltSeed := fnv1a(fnv1a(fnvOffsetBasis, token), strconv.Itoa(index))
	return capPRNG(saltSeed, saltSize), capPRNG(fnv1a(saltSeed, "d"), difficulty)
}
