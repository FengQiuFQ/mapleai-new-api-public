package androidattestation

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// Policy contains server-owned application signing identities. Debug identities
// are a separate, explicit opt-in and never expand the release allowlist.
type Policy struct {
	ReleaseSHA256 []string
	DebugSHA256   []string
	DebugEnabled  bool
}

var (
	ErrInvalidAttestation = ErrFailed
	attestationOID        = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 1, 17}
)

// roots.pem is the two-root bundle published by Google's Android attestation
// root endpoint, pinned at review time (2026-12-08). Never trust a supplied root.
//
//go:embed roots.pem
var rootBundle []byte

var googleRoots = func() *x509.CertPool {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(rootBundle) {
		panic("invalid embedded Android attestation roots")
	}
	return pool
}()

var googleRevocations = &revocationCache{
	client: &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	},
	url: "https://android.googleapis.com/attestation/status",
}

// VerifyCertificateChain verifies remotely collected, leaf-first DER evidence.
// Its error never contains certificate contents, signatures or identifiers.
func VerifyCertificateChain(ctx context.Context, chain []string, signature string, challenge, message []byte, policy Policy, now time.Time) error {
	return verifyCertificateChain(ctx, chain, signature, challenge, message, policy, now, googleRoots, googleRevocations.check)
}

func verifyCertificateChain(ctx context.Context, chain []string, signature string, challenge, message []byte, policy Policy, now time.Time, roots *x509.CertPool, checkRevocations func(context.Context, []*x509.Certificate, time.Time) error) error {
	if len(chain) < 2 || len(chain) > 8 || len(challenge) != 32 || len(message) == 0 || len(message) > 2048 {
		return ErrInvalidAttestation
	}
	certs := make([]*x509.Certificate, 0, len(chain))
	for _, encoded := range chain {
		der, err := canonicalBase64(encoded, 8192)
		if err != nil {
			return ErrInvalidAttestation
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return ErrInvalidAttestation
		}
		for _, previous := range certs {
			if bytes.Equal(previous.Raw, cert.Raw) {
				return ErrInvalidAttestation
			}
		}
		certs = append(certs, cert)
	}
	leaf := certs[0]
	publicKey, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || publicKey.Curve != elliptic.P256() || leaf.IsCA || leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		return ErrInvalidAttestation
	}
	intermediates := x509.NewCertPool()
	for i := 1; i < len(certs); i++ {
		if certs[i-1].CheckSignatureFrom(certs[i]) != nil {
			return ErrInvalidAttestation
		}
		intermediates.AddCert(certs[i])
	}
	verified, err := leaf.Verify(x509.VerifyOptions{
		Roots: roots, Intermediates: intermediates, CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil || len(verified) == 0 {
		return ErrInvalidAttestation
	}
	// Pin the supplied order too; extra/unrelated certificates must not evade
	// the revocation or first-attestation-extension checks.
	var verifiedChain []*x509.Certificate
	for _, candidate := range verified {
		if len(candidate) < len(certs) {
			continue
		}
		matches := true
		for i := range certs {
			matches = matches && bytes.Equal(certs[i].Raw, candidate[i].Raw)
		}
		if matches {
			verifiedChain = candidate
			break
		}
	}
	if len(verifiedChain) == 0 {
		return ErrInvalidAttestation
	}
	var extension []byte
	for i := len(verifiedChain) - 1; i >= 0; i-- {
		for _, ext := range verifiedChain[i].Extensions {
			if ext.Id.Equal(attestationOID) {
				// Only the first occurrence from the trusted root is genuine.
				if i != 0 || extension != nil {
					return ErrInvalidAttestation
				}
				extension = ext.Value
			}
		}
	}
	if verifyKeyDescription(extension, challenge, policy) != nil {
		return ErrInvalidAttestation
	}
	sig, err := canonicalBase64(signature, 80)
	if err != nil {
		return ErrInvalidAttestation
	}
	digest := sha256.Sum256(message)
	if !ecdsa.VerifyASN1(publicKey, digest[:], sig) {
		return ErrInvalidAttestation
	}
	return checkRevocations(ctx, verifiedChain, now)
}

func canonicalBase64(value string, maxBytes int) ([]byte, error) {
	if len(value) == 0 || len(value) > base64.StdEncoding.EncodedLen(maxBytes) {
		return nil, ErrInvalidAttestation
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(decoded) > maxBytes || base64.StdEncoding.EncodeToString(decoded) != value {
		return nil, ErrInvalidAttestation
	}
	return decoded, nil
}

type keyDescription struct {
	AttestationVersion int
	AttestationLevel   asn1.Enumerated
	KeyMintVersion     int
	KeyMintLevel       asn1.Enumerated
	Challenge          []byte
	UniqueID           []byte
	Software           asn1.RawValue
	Hardware           asn1.RawValue
}

func verifyKeyDescription(encoded, challenge []byte, policy Policy) error {
	var description keyDescription
	if derSequenceLength(encoded) != 8 {
		return ErrInvalidAttestation
	}
	if rest, err := asn1.Unmarshal(encoded, &description); err != nil || len(rest) != 0 || !bytes.Equal(description.Challenge, challenge) || len(description.UniqueID) != 0 ||
		(description.AttestationLevel != 1 && description.AttestationLevel != 2) || (description.KeyMintLevel != 1 && description.KeyMintLevel != 2) {
		return ErrInvalidAttestation
	}
	software, err := authorizationList(description.Software)
	if err != nil {
		return err
	}
	hardware, err := authorizationList(description.Hardware)
	if err != nil {
		return err
	}
	for _, tag := range []int{1, 2, 3, 5, 10, 702, 704, 709} {
		if _, inSoftware := software[tag]; inSoftware {
			if _, inHardware := hardware[tag]; inHardware {
				return ErrInvalidAttestation
			}
		}
	}
	// These describe the actual hardware-generated signing key, not a claim
	// in the software-enforced authorization list.
	for tag, expected := range map[int]int{2: 3, 3: 256, 10: 1, 702: 0} {
		var value int
		if rest, err := asn1.Unmarshal(hardware[tag], &value); err != nil || len(rest) != 0 || value != expected {
			return ErrInvalidAttestation
		}
	}
	for tag, expected := range map[int]int{1: 2, 5: 4} {
		var values []int
		if rest, err := asn1.UnmarshalWithParams(hardware[tag], &values, "set"); err != nil || len(rest) != 0 || len(values) != 1 || values[0] != expected {
			return ErrInvalidAttestation
		}
	}
	var root struct {
		VerifiedBootKey   []byte
		DeviceLocked      bool
		VerifiedBootState asn1.Enumerated
		VerifiedBootHash  []byte `asn1:"optional"`
	}
	if count := derSequenceLength(hardware[704]); count != 3 && count != 4 {
		return ErrInvalidAttestation
	}
	// Boot state is evidence, not an additional device admission gate. Rooted
	// and unlocked devices still need the same trusted hardware/app/key proof.
	if rest, err := asn1.Unmarshal(hardware[704], &root); err != nil || len(rest) != 0 || root.VerifiedBootState < 0 || root.VerifiedBootState > 3 {
		return ErrInvalidAttestation
	}
	appID := software[709]
	if appID == nil {
		appID = hardware[709]
	}
	var encodedApp []byte
	if rest, err := asn1.Unmarshal(appID, &encodedApp); err != nil || len(rest) != 0 {
		return ErrInvalidAttestation
	}
	if derSequenceLength(encodedApp) != 2 {
		return ErrInvalidAttestation
	}
	var app struct {
		Packages []asn1.RawValue `asn1:"set"`
		Digests  [][]byte        `asn1:"set"`
	}
	if rest, err := asn1.Unmarshal(encodedApp, &app); err != nil || len(rest) != 0 || len(app.Packages) != 1 || len(app.Digests) == 0 || len(app.Digests) > 8 {
		return ErrInvalidAttestation
	}
	var application struct {
		Name    []byte
		Version int64
	}
	if derSequenceLength(app.Packages[0].FullBytes) != 2 {
		return ErrInvalidAttestation
	}
	if rest, err := asn1.Unmarshal(app.Packages[0].FullBytes, &application); err != nil || len(rest) != 0 || string(application.Name) != "dev.mapleai.code" || application.Version < 0 {
		return ErrInvalidAttestation
	}
	if signingDigestsAllowed(app.Digests, policy.ReleaseSHA256) || (policy.DebugEnabled && signingDigestsAllowed(app.Digests, policy.DebugSHA256)) {
		return nil
	}
	return ErrInvalidAttestation
}

// encoding/asn1 intentionally tolerates extra members inside a decoded struct.
// Security descriptions have a fixed schema, so reject such trailing members.
func derSequenceLength(encoded []byte) int {
	var sequence asn1.RawValue
	if rest, err := asn1.Unmarshal(encoded, &sequence); err != nil || len(rest) != 0 || sequence.Class != asn1.ClassUniversal || sequence.Tag != asn1.TagSequence || !sequence.IsCompound {
		return -1
	}
	count := 0
	for data := sequence.Bytes; len(data) > 0; count++ {
		var value asn1.RawValue
		rest, err := asn1.Unmarshal(data, &value)
		if err != nil || len(rest) >= len(data) {
			return -1
		}
		data = rest
	}
	return count
}

func authorizationList(raw asn1.RawValue) (map[int][]byte, error) {
	if raw.Class != asn1.ClassUniversal || raw.Tag != asn1.TagSequence || !raw.IsCompound {
		return nil, ErrInvalidAttestation
	}
	values := make(map[int][]byte)
	for data := raw.Bytes; len(data) > 0; {
		var field asn1.RawValue
		remaining, err := asn1.Unmarshal(data, &field)
		if err != nil || len(remaining) >= len(data) || field.Class != asn1.ClassContextSpecific || !field.IsCompound {
			return nil, ErrInvalidAttestation
		}
		if _, duplicate := values[field.Tag]; duplicate {
			return nil, ErrInvalidAttestation
		}
		// Do not accept certificates that disclose stable device identifiers.
		if (field.Tag >= 710 && field.Tag <= 717) || field.Tag == 723 {
			return nil, ErrInvalidAttestation
		}
		var inner asn1.RawValue
		if rest, err := asn1.Unmarshal(field.Bytes, &inner); err != nil || len(rest) != 0 {
			return nil, ErrInvalidAttestation
		}
		values[field.Tag] = field.Bytes
		data = remaining
	}
	return values, nil
}

func signingDigestsAllowed(digests [][]byte, allowlist []string) bool {
	if len(allowlist) == 0 {
		return false
	}
	for _, digest := range digests {
		allowed := false
		for _, fingerprint := range allowlist {
			decoded, err := hex.DecodeString(fingerprint)
			if err == nil && len(decoded) == sha256.Size && bytes.Equal(digest, decoded) {
				allowed = true
			}
		}
		if !allowed {
			return false
		}
	}
	return true
}

type revocationEntry struct {
	Status string `json:"status"`
}

type revocationCache struct {
	mu        sync.Mutex
	client    *http.Client
	url       string
	entries   map[string]revocationEntry
	expiresAt time.Time
	retryAt   time.Time
}

// check serializes refreshes and rejects stale data on fetch/parse failure.
// Only public serials are compared; certificate evidence is never persisted.
func (cache *revocationCache) check(ctx context.Context, chain []*x509.Certificate, now time.Time) error {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !now.Before(cache.expiresAt) {
		if now.Before(cache.retryAt) {
			return ErrUnavailable
		}
		cache.retryAt = now.Add(10 * time.Second)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, cache.url, nil)
		if err != nil {
			return ErrUnavailable
		}
		response, err := cache.client.Do(request)
		if err != nil {
			return ErrUnavailable
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return ErrUnavailable
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		if err != nil || len(body) > 1<<20 {
			return ErrUnavailable
		}
		var list struct {
			Entries map[string]revocationEntry `json:"entries"`
		}
		if err := common.Unmarshal(body, &list); err != nil || list.Entries == nil {
			return ErrUnavailable
		}
		for serial, entry := range list.Entries {
			if serial == "" || strings.TrimLeft(serial, "0123456789abcdef") != "" || (entry.Status != "REVOKED" && entry.Status != "SUSPENDED") {
				return ErrUnavailable
			}
		}
		// Deduct upstream cache age before applying our one-hour cap. Fetching
		// an already aged response never starts a new full freshness lifetime.
		maxAge := int64(3600)
		for part := range strings.SplitSeq(response.Header.Get("Cache-Control"), ",") {
			if directive := strings.TrimSpace(part); directive == "no-store" || directive == "no-cache" {
				return ErrUnavailable
			}
			if value, found := strings.CutPrefix(strings.TrimSpace(part), "max-age="); found {
				seconds, err := strconv.ParseInt(value, 10, 64)
				if err != nil || seconds < 0 {
					return ErrUnavailable
				}
				maxAge = seconds
			}
		}
		age := int64(0)
		if value := response.Header.Get("Age"); value != "" {
			var err error
			age, err = strconv.ParseInt(value, 10, 64)
			if err != nil || age < 0 {
				return ErrUnavailable
			}
		}
		if value := response.Header.Get("Date"); value != "" {
			date, err := http.ParseTime(value)
			if err != nil {
				return ErrUnavailable
			}
			age = max(age, int64(now.Sub(date)/time.Second))
		}
		if maxAge <= age {
			return ErrUnavailable
		}
		ttl := time.Duration(min(maxAge-age, 3600)) * time.Second
		cache.entries, cache.expiresAt = list.Entries, now.Add(ttl)
	}
	for _, cert := range chain {
		if _, revoked := cache.entries[cert.SerialNumber.Text(16)]; revoked {
			return ErrInvalidAttestation
		}
	}
	return nil
}
