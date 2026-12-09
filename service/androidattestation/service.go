// Package androidattestation supplies a single-use hardware-backed admission
// signal. It never replaces account authentication or security-operation proofs.
package androidattestation

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"time"
)

var (
	ErrFailed      = errors.New("android attestation failed")
	ErrUnavailable = errors.New("android attestation unavailable")
)

const (
	TokenHeader = "X-Maple-Attestation"
	Lifetime    = 60 * time.Second
)

// Binding is populated from trusted ingress, not client-supplied JSON or
// forwarding headers. IP is exact; an address change starts a fresh challenge.
type Binding struct {
	Host     string
	IP       string
	TenantID int
}

type ChallengeRequest struct {
	Version     int    `json:"version"`
	Scope       string `json:"scope"`
	ClientNonce string `json:"client_nonce"`
}

type ChallengeResponse struct {
	Version     int    `json:"version"`
	ChallengeID string `json:"challenge_id"`
	Scope       string `json:"scope"`
	ClientNonce string `json:"client_nonce"`
	Challenge   string `json:"challenge"`
	ExpiresAt   int64  `json:"expires_at"`
}

type VerifyRequest struct {
	Version          int      `json:"version"`
	ChallengeID      string   `json:"challenge_id"`
	Scope            string   `json:"scope"`
	ClientNonce      string   `json:"client_nonce"`
	CertificateChain []string `json:"certificate_chain"`
	Signature        string   `json:"signature"`
}

type VerifyResponse struct {
	Version     int    `json:"version"`
	Scope       string `json:"scope"`
	ClientNonce string `json:"client_nonce"`
	Token       string `json:"token"`
	ExpiresAt   int64  `json:"expires_at"`
}

type configuration struct {
	policy      Policy
	hosts       []string
	fingerprint string
	enabled     bool
}

func loadConfiguration() configuration {
	c := configuration{}
	if os.Getenv("MAPLE_ANDROID_ATTESTATION_ENABLED") != "true" {
		return c
	}
	valid := true
	parsePins := func(value string) []string {
		var pins []string
		for part := range strings.SplitSeq(value, ",") {
			part = strings.ToLower(strings.TrimSpace(part))
			if part == "" {
				continue
			}
			decoded, err := hex.DecodeString(part)
			if err != nil || len(decoded) != sha256.Size {
				valid = false
				continue
			}
			pins = append(pins, part)
		}
		slices.Sort(pins)
		return slices.Compact(pins)
	}
	c.policy.ReleaseSHA256 = parsePins(os.Getenv("MAPLE_ANDROID_ATTESTATION_RELEASE_SHA256"))
	c.policy.DebugEnabled = os.Getenv("MAPLE_ANDROID_ATTESTATION_DEBUG_ENABLED") == "true"
	if c.policy.DebugEnabled {
		c.policy.DebugSHA256 = parsePins(os.Getenv("MAPLE_ANDROID_ATTESTATION_DEBUG_SHA256"))
	}
	rawHosts := os.Getenv("MAPLE_ANDROID_ATTESTATION_ALLOWED_HOSTS")
	if rawHosts == "" {
		rawHosts = "mapleai.dev"
	}
	for host := range strings.SplitSeq(rawHosts, ",") {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" || strings.ContainsAny(host, "/:*?#@ \t\r\n") {
			valid = false
			continue
		}
		c.hosts = append(c.hosts, host)
	}
	slices.Sort(c.hosts)
	c.hosts = slices.Compact(c.hosts)
	c.enabled = valid && len(c.hosts) > 0 && (len(c.policy.ReleaseSHA256) > 0 || c.policy.DebugEnabled && len(c.policy.DebugSHA256) > 0)
	c.fingerprint = digest(fmt.Sprintf("%v|%v|%t|%v", c.hosts, c.policy.ReleaseSHA256, c.policy.DebugEnabled, c.policy.DebugSHA256))
	return c
}

func canonicalHost(host string) string {
	if name, port, err := net.SplitHostPort(host); err == nil {
		if port != "443" {
			return ""
		}
		host = name
	}
	return strings.ToLower(host)
}

// Enabled is false unless both an explicit policy and this exact public site
// have been configured. Subsites are opt-in through the hostname allowlist.
func Enabled(binding Binding) bool {
	c := loadConfiguration()
	return c.enabled && binding.TenantID >= 0 && net.ParseIP(binding.IP) != nil && slices.Contains(c.hosts, canonicalHost(binding.Host))
}

func bindingDigest(binding Binding, c configuration) string {
	return digest(fmt.Sprintf("%s\n%s\n%d\n%s", canonicalHost(binding.Host), binding.IP, binding.TenantID, c.fingerprint))
}

func digest(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}

func validOpaque(value string) bool {
	if len(value) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(decoded) == 32 && base64.RawURLEncoding.EncodeToString(decoded) == value
}

func randomOpaque() (string, error) {
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", ErrUnavailable
	}
	return base64.RawURLEncoding.EncodeToString(data[:]), nil
}

func IsScope(scope string) bool {
	return scope == "login" || scope == "register" || scope == "email" || scope == "checkin"
}

type Service struct {
	store  tokenStore
	verify func(context.Context, []string, string, []byte, []byte, Policy, time.Time) error
}

func New() *Service {
	return &Service{store: &runtimeStore{memory: newMemoryStore(10000)}, verify: VerifyCertificateChain}
}

var Default = New()

func (s *Service) Challenge(ctx context.Context, binding Binding, input ChallengeRequest, now time.Time) (ChallengeResponse, error) {
	c := loadConfiguration()
	if !c.enabled || !Enabled(binding) {
		return ChallengeResponse{}, ErrUnavailable
	}
	if input.Version != 1 || !IsScope(input.Scope) || !validOpaque(input.ClientNonce) {
		return ChallengeResponse{}, ErrFailed
	}
	id, err := randomOpaque()
	if err != nil {
		return ChallengeResponse{}, err
	}
	challenge, err := randomOpaque()
	if err != nil {
		return ChallengeResponse{}, err
	}
	expires := now.Add(Lifetime).Unix()
	record := tokenRecord{Scope: input.Scope, Nonce: input.ClientNonce, Challenge: challenge, Binding: bindingDigest(binding, c), Expires: expires}
	if err := s.store.put(ctx, "challenge:"+digest(id), record, now); err != nil {
		return ChallengeResponse{}, ErrUnavailable
	}
	return ChallengeResponse{Version: 1, ChallengeID: id, Scope: input.Scope, ClientNonce: input.ClientNonce, Challenge: challenge, ExpiresAt: expires}, nil
}

func (s *Service) Verify(ctx context.Context, binding Binding, input VerifyRequest, now time.Time) (VerifyResponse, error) {
	c := loadConfiguration()
	if !c.enabled || !Enabled(binding) {
		return VerifyResponse{}, ErrUnavailable
	}
	if !validOpaque(input.ChallengeID) {
		return VerifyResponse{}, ErrFailed
	}
	// Every submitted challenge is consumed, including a failed verification.
	record, found, err := s.store.take(ctx, "challenge:"+digest(input.ChallengeID))
	if err != nil {
		return VerifyResponse{}, ErrUnavailable
	}
	if !found || record.Expires <= now.Unix() || input.Version != 1 || !IsScope(input.Scope) || !validOpaque(input.ClientNonce) || record.Scope != input.Scope || record.Nonce != input.ClientNonce || record.Binding != bindingDigest(binding, c) {
		return VerifyResponse{}, ErrFailed
	}
	challenge, _ := base64.RawURLEncoding.DecodeString(record.Challenge)
	message := []byte("maple-code-attestation-v1\n" + input.ChallengeID + "\n" + input.Scope + "\n" + input.ClientNonce + "\n" + record.Challenge)
	if err := s.verify(ctx, input.CertificateChain, input.Signature, challenge, message, c.policy, now); err != nil {
		return VerifyResponse{}, err
	}
	token, err := randomOpaque()
	if err != nil {
		return VerifyResponse{}, err
	}
	expires := now.Add(Lifetime).Unix()
	proof := tokenRecord{Scope: input.Scope, Binding: record.Binding, Expires: expires}
	if err := s.store.put(ctx, "proof:"+digest(token), proof, now); err != nil {
		return VerifyResponse{}, ErrUnavailable
	}
	return VerifyResponse{Version: 1, Scope: input.Scope, ClientNonce: input.ClientNonce, Token: token, ExpiresAt: expires}, nil
}

func (s *Service) Take(ctx context.Context, binding Binding, scope, token string, now time.Time) error {
	if !validOpaque(token) {
		return ErrFailed
	}
	record, found, err := s.store.take(ctx, "proof:"+digest(token))
	if err != nil {
		return ErrUnavailable
	}
	c := loadConfiguration()
	if !found || record.Expires <= now.Unix() || !c.enabled || !Enabled(binding) || !IsScope(scope) || record.Scope != scope || record.Binding != bindingDigest(binding, c) {
		return ErrFailed
	}
	return nil
}
