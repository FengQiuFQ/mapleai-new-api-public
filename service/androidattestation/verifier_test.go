package androidattestation

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type attestationFixture struct {
	now       time.Time
	challenge []byte
	message   []byte
	key       *ecdsa.PrivateKey
	rootKey   *ecdsa.PrivateKey
	root      *x509.Certificate
	roots     *x509.CertPool
	policy    Policy
	software  map[int]any
	hardware  map[int]any
	desc      keyDescription
}

func fixtureDER(t *testing.T, value any) []byte {
	t.Helper()
	der, err := asn1.Marshal(value)
	require.NoError(t, err)
	return der
}

func fixtureAuthorizations(t *testing.T, values map[int]any) asn1.RawValue {
	t.Helper()
	var sequence []asn1.RawValue
	// DER SEQUENCE members follow the Android schema's tag ordering.
	for _, tag := range []int{1, 2, 3, 5, 10, 702, 704, 709, 713} {
		if value, found := values[tag]; found {
			sequence = append(sequence, asn1.RawValue{Class: 2, Tag: tag, IsCompound: true, Bytes: fixtureDER(t, value)})
		}
	}
	var raw asn1.RawValue
	_, err := asn1.Unmarshal(fixtureDER(t, sequence), &raw)
	require.NoError(t, err)
	return raw
}

func newAttestationFixture(t *testing.T) *attestationFixture {
	t.Helper()
	f := &attestationFixture{now: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), challenge: make([]byte, 32), message: []byte("bound signing message")}
	var err error
	f.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	f.rootKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	root := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Android root"},
		NotBefore: f.now.Add(-time.Hour), NotAfter: f.now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, root, root, &f.rootKey.PublicKey, f.rootKey)
	require.NoError(t, err)
	f.root, err = x509.ParseCertificate(der)
	require.NoError(t, err)
	f.roots = x509.NewCertPool()
	f.roots.AddCert(f.root)
	signerDigest := sha256.Sum256([]byte("test APK signing certificate"))
	f.policy.ReleaseSHA256 = []string{hex.EncodeToString(signerDigest[:])}
	app := struct {
		Packages []struct {
			Name    []byte
			Version int64
		} `asn1:"set"`
		Digests [][]byte `asn1:"set"`
	}{Digests: [][]byte{signerDigest[:]}}
	app.Packages = append(app.Packages, struct {
		Name    []byte
		Version int64
	}{[]byte("dev.mapleai.code"), 1})
	f.software = map[int]any{709: fixtureDER(t, app)}
	f.hardware = map[int]any{
		1: asn1.RawValue{FullBytes: []byte{0x31, 0x03, 0x02, 0x01, 0x02}},
		2: 3, 3: 256,
		5:  asn1.RawValue{FullBytes: []byte{0x31, 0x03, 0x02, 0x01, 0x04}},
		10: 1, 702: 0,
		704: struct {
			Key    []byte
			Locked bool
			State  asn1.Enumerated
			Hash   []byte
		}{[]byte{1}, true, 0, []byte{2}},
	}
	f.desc = keyDescription{AttestationVersion: 300, AttestationLevel: 1, KeyMintVersion: 300, KeyMintLevel: 1, Challenge: f.challenge}
	return f
}

func (f *attestationFixture) evidence(t *testing.T) ([]string, string) {
	t.Helper()
	f.desc.Software = fixtureAuthorizations(t, f.software)
	f.desc.Hardware = fixtureAuthorizations(t, f.hardware)
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(42), Subject: pkix.Name{CommonName: "Temporary signing key"},
		NotBefore: f.now.Add(-time.Minute), NotAfter: f.now.Add(time.Minute),
		KeyUsage: x509.KeyUsageDigitalSignature, BasicConstraintsValid: true,
		ExtraExtensions: []pkix.Extension{{Id: attestationOID, Value: fixtureDER(t, f.desc)}},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, f.root, &f.key.PublicKey, f.rootKey)
	require.NoError(t, err)
	hash := sha256.Sum256(f.message)
	sig, err := ecdsa.SignASN1(rand.Reader, f.key, hash[:])
	require.NoError(t, err)
	return []string{base64.StdEncoding.EncodeToString(der), base64.StdEncoding.EncodeToString(f.root.Raw)}, base64.StdEncoding.EncodeToString(sig)
}

func TestAndroidAttestationCertificatePolicy(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*attestationFixture)
		valid  bool
	}{
		{name: "TEE release", valid: true},
		{name: "StrongBox", mutate: func(f *attestationFixture) { f.desc.AttestationLevel = 2; f.desc.KeyMintLevel = 2 }, valid: true},
		{name: "debug explicit opt-in", mutate: func(f *attestationFixture) {
			f.policy.DebugSHA256 = f.policy.ReleaseSHA256
			f.policy.ReleaseSHA256 = nil
			f.policy.DebugEnabled = true
		}, valid: true},
		{name: "debug disabled", mutate: func(f *attestationFixture) {
			f.policy.DebugSHA256 = f.policy.ReleaseSHA256
			f.policy.ReleaseSHA256 = nil
		}},
		{name: "wrong signer", mutate: func(f *attestationFixture) { f.policy.ReleaseSHA256 = []string{hex.EncodeToString(make([]byte, 32))} }},
		{name: "software attestation", mutate: func(f *attestationFixture) { f.desc.AttestationLevel = 0 }},
		{name: "software keymint", mutate: func(f *attestationFixture) { f.desc.KeyMintLevel = 0 }},
		{name: "challenge mismatch", mutate: func(f *attestationFixture) { f.desc.Challenge = []byte("other challenge") }},
		{name: "unique hardware ID", mutate: func(f *attestationFixture) { f.desc.UniqueID = []byte("stable ID") }},
		{name: "serial disclosed", mutate: func(f *attestationFixture) { f.hardware[713] = []byte("serial") }},
		{name: "unlocked hardware device", valid: true, mutate: func(f *attestationFixture) {
			f.hardware[704] = struct {
				Key    []byte
				Locked bool
				State  asn1.Enumerated
			}{[]byte{1}, false, 0}
		}},
		{name: "unverified hardware device", valid: true, mutate: func(f *attestationFixture) {
			f.hardware[704] = struct {
				Key    []byte
				Locked bool
				State  asn1.Enumerated
			}{[]byte{1}, true, 2}
		}},
		{name: "invalid boot state", mutate: func(f *attestationFixture) {
			f.hardware[704] = struct {
				Key    []byte
				Locked bool
				State  asn1.Enumerated
			}{nil, false, 4}
		}},
		{name: "software root of trust", mutate: func(f *attestationFixture) { f.software[704] = f.hardware[704]; delete(f.hardware, 704) }},
		{name: "conflicting enforcement", mutate: func(f *attestationFixture) { f.software[3] = 256 }},
		{name: "not generated", mutate: func(f *attestationFixture) { f.hardware[702] = 2 }},
		{name: "wrong curve authorization", mutate: func(f *attestationFixture) { f.hardware[10] = 2 }},
		{name: "wrong digest", mutate: func(f *attestationFixture) {
			f.hardware[5] = asn1.RawValue{FullBytes: []byte{0x31, 0x03, 0x02, 0x01, 0x02}}
		}},
		{name: "no app identity", mutate: func(f *attestationFixture) { delete(f.software, 709) }},
		{name: "wrong app", mutate: func(f *attestationFixture) {
			f.software[709] = fixtureDER(t, struct {
				Packages []struct {
					Name    []byte
					Version int64
				} `asn1:"set"`
				Digests [][]byte `asn1:"set"`
			}{[]struct {
				Name    []byte
				Version int64
			}{{[]byte("other.app"), 1}}, [][]byte{make([]byte, 32)}})
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newAttestationFixture(t)
			if test.mutate != nil {
				test.mutate(f)
			}
			chain, signature := f.evidence(t)
			revocationCalls := 0
			err := verifyCertificateChain(context.Background(), chain, signature, f.challenge, f.message, f.policy, f.now, f.roots,
				func(_ context.Context, chain []*x509.Certificate, _ time.Time) error {
					revocationCalls++
					assert.Len(t, chain, 2)
					return nil
				})
			if test.valid {
				require.NoError(t, err)
				assert.Equal(t, 1, revocationCalls)
			} else {
				assert.ErrorIs(t, err, ErrInvalidAttestation)
				assert.Zero(t, revocationCalls)
			}
		})
	}
}

func TestAndroidAttestationChainAndSignature(t *testing.T) {
	f := newAttestationFixture(t)
	chain, signature := f.evidence(t)
	normal := func(context.Context, []*x509.Certificate, time.Time) error { return nil }
	for _, test := range []struct {
		name      string
		chain     []string
		signature string
		message   []byte
		now       time.Time
		roots     *x509.CertPool
	}{
		{"untrusted root", chain, signature, f.message, f.now, x509.NewCertPool()},
		{"expired certificate", chain, signature, f.message, f.now.Add(2 * time.Minute), f.roots},
		{"wrong message", chain, signature, []byte("other action"), f.now, f.roots},
		{"noncanonical base64", []string{chain[0] + "\n", chain[1]}, signature, f.message, f.now, f.roots},
		{"malformed certificate", []string{base64.StdEncoding.EncodeToString([]byte{1}), chain[1]}, signature, f.message, f.now, f.roots},
		{"duplicate root", []string{chain[0], chain[1], chain[1]}, signature, f.message, f.now, f.roots},
		{"wrong chain order", []string{chain[1], chain[0]}, signature, f.message, f.now, f.roots},
		{"malformed signature", chain, base64.StdEncoding.EncodeToString([]byte{1, 2}), f.message, f.now, f.roots},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.ErrorIs(t, verifyCertificateChain(context.Background(), test.chain, test.signature, f.challenge, test.message, f.policy, test.now, test.roots, normal), ErrInvalidAttestation)
		})
	}
	assert.ErrorIs(t, verifyCertificateChain(context.Background(), chain, signature, f.challenge, f.message, f.policy, f.now, f.roots, func(context.Context, []*x509.Certificate, time.Time) error { return ErrUnavailable }), ErrUnavailable)
	// A client cannot append a forged leaf after a genuine attestation key.
	der, err := base64.StdEncoding.DecodeString(chain[0])
	require.NoError(t, err)
	genuine, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	genuine.IsCA = true
	genuine.KeyUsage |= x509.KeyUsageCertSign
	genuine.BasicConstraintsValid = true
	der, err = x509.CreateCertificate(rand.Reader, genuine, f.root, &f.key.PublicKey, f.rootKey)
	require.NoError(t, err)
	genuine, err = x509.ParseCertificate(der)
	require.NoError(t, err)
	fake := &x509.Certificate{SerialNumber: big.NewInt(9), NotBefore: f.now.Add(-time.Minute), NotAfter: f.now.Add(time.Minute), KeyUsage: x509.KeyUsageDigitalSignature, ExtraExtensions: genuine.Extensions[len(genuine.Extensions)-1:]}
	der, err = x509.CreateCertificate(rand.Reader, fake, genuine, &f.key.PublicKey, f.key)
	require.NoError(t, err)
	assert.ErrorIs(t, verifyCertificateChain(context.Background(), []string{base64.StdEncoding.EncodeToString(der), base64.StdEncoding.EncodeToString(genuine.Raw), chain[1]}, signature, f.challenge, f.message, f.policy, f.now, f.roots, normal), ErrInvalidAttestation)
}

func TestAndroidAttestationRevocationFreshness(t *testing.T) {
	f := newAttestationFixture(t)
	status, body, calls := http.StatusOK, `{"entries":{}}`, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Cache-Control", "public,max-age=86400")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	cache := &revocationCache{client: server.Client(), url: server.URL}
	chain := []*x509.Certificate{{SerialNumber: big.NewInt(42)}}
	require.NoError(t, cache.check(context.Background(), chain, f.now))
	require.NoError(t, cache.check(context.Background(), chain, f.now.Add(59*time.Minute)))
	assert.Equal(t, 1, calls)
	status = http.StatusServiceUnavailable
	assert.ErrorIs(t, cache.check(context.Background(), chain, f.now.Add(time.Hour)), ErrUnavailable)
	assert.ErrorIs(t, cache.check(context.Background(), chain, f.now.Add(time.Hour+time.Second)), ErrUnavailable)
	assert.Equal(t, 2, calls, "failed refresh has a bounded retry backoff")
	status, body = http.StatusOK, `{"entries":{"2a":{"status":"SUSPENDED"}}}`
	assert.ErrorIs(t, cache.check(context.Background(), chain, f.now.Add(time.Hour+11*time.Second)), ErrInvalidAttestation)
	cache.expiresAt = time.Time{}
	cache.retryAt = time.Time{}
	body = `{"entries":{"2a":{"status":"unknown"}}}`
	assert.ErrorIs(t, cache.check(context.Background(), chain, f.now.Add(2*time.Hour)), ErrUnavailable)
	cache.retryAt = time.Time{}
	body = `{}`
	assert.ErrorIs(t, cache.check(context.Background(), chain, f.now.Add(2*time.Hour)), ErrUnavailable)
}

func TestAndroidAttestationRevocationHTTPAge(t *testing.T) {
	for _, test := range []struct {
		name, maxAge, age string
		dateAge           time.Duration
		remaining         time.Duration
	}{
		{"age deducted before cap", "7200", "7190", 0, 10 * time.Second},
		{"date deducted", "300", "0", 290 * time.Second, 10 * time.Second},
		{"older date wins", "300", "1", 300 * time.Second, 0},
		{"expired cached response", "86400", "86400", 0, 0},
		{"zero freshness", "0", "0", 0, 0},
		{"invalid age", "300", "bad", 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Cache-Control", "public,max-age="+test.maxAge)
				w.Header().Set("Age", test.age)
				w.Header().Set("Date", now.Add(-test.dateAge).Format(http.TimeFormat))
				_, _ = w.Write([]byte(`{"entries":{}}`))
			}))
			defer server.Close()
			cache := &revocationCache{client: server.Client(), url: server.URL}
			err := cache.check(context.Background(), []*x509.Certificate{{SerialNumber: big.NewInt(42)}}, now)
			if test.remaining == 0 {
				require.ErrorIs(t, err, ErrUnavailable)
				assert.Nil(t, cache.entries)
			} else {
				require.NoError(t, err)
				assert.Equal(t, now.Add(test.remaining), cache.expiresAt)
			}
		})
	}
}

func TestAndroidAttestationPinnedRoots(t *testing.T) {
	count := 0
	for data := rootBundle; len(data) > 0; {
		block, rest := pem.Decode(data)
		require.NotNil(t, block)
		certificate, err := x509.ParseCertificate(block.Bytes)
		require.NoError(t, err)
		require.NoError(t, certificate.CheckSignatureFrom(certificate))
		assert.True(t, certificate.IsCA)
		data = rest
		count++
	}
	assert.Equal(t, 2, count)
}

func configureAttestationTest(t *testing.T) {
	t.Helper()
	t.Setenv("MAPLE_ANDROID_ATTESTATION_ENABLED", "true")
	t.Setenv("MAPLE_ANDROID_ATTESTATION_RELEASE_SHA256", strings.Repeat("01", 32))
	t.Setenv("MAPLE_ANDROID_ATTESTATION_DEBUG_ENABLED", "false")
	t.Setenv("MAPLE_ANDROID_ATTESTATION_ALLOWED_HOSTS", "mapleai.dev")
}

func TestAndroidAttestationProofLifecycle(t *testing.T) {
	configureAttestationTest(t)
	ctx, now := context.Background(), time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	binding := Binding{Host: "mapleai.dev", IP: "192.0.2.1", TenantID: 0}
	s := &Service{store: newMemoryStore(10)}
	s.verify = func(_ context.Context, _ []string, _ string, challenge, message []byte, _ Policy, _ time.Time) error {
		assert.Len(t, challenge, 32)
		assert.True(t, strings.HasPrefix(string(message), "maple-code-attestation-v1\n"))
		assert.False(t, strings.HasSuffix(string(message), "\n"))
		return nil
	}
	issue := func() (ChallengeResponse, VerifyRequest) {
		nonce, err := randomOpaque()
		require.NoError(t, err)
		challenge, err := s.Challenge(ctx, binding, ChallengeRequest{Version: 1, Scope: "login", ClientNonce: nonce}, now)
		require.NoError(t, err)
		assert.Equal(t, now.Add(Lifetime).Unix(), challenge.ExpiresAt)
		return challenge, VerifyRequest{Version: 1, ChallengeID: challenge.ChallengeID, Scope: "login", ClientNonce: nonce}
	}
	challenge, request := issue()
	proof, err := s.Verify(ctx, binding, request, now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(Lifetime).Unix(), proof.ExpiresAt)
	assert.Equal(t, challenge.ClientNonce, proof.ClientNonce)
	_, err = s.Verify(ctx, binding, request, now)
	assert.ErrorIs(t, err, ErrFailed, "challenge has one verification attempt")
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.Take(ctx, binding, "login", proof.Token, now) }()
	}
	first, second := <-results, <-results
	assert.True(t, first == nil && errors.Is(second, ErrFailed) || second == nil && errors.Is(first, ErrFailed), "only one concurrent proof consumption succeeds")

	for _, mismatch := range []struct {
		name    string
		binding Binding
		scope   string
	}{
		{"scope", binding, "email"},
		{"ip", Binding{Host: binding.Host, IP: "192.0.2.2"}, "login"},
		{"host", Binding{Host: "other.mapleai.dev", IP: binding.IP}, "login"},
		{"tenant", Binding{Host: binding.Host, IP: binding.IP, TenantID: 1}, "login"},
	} {
		t.Run(mismatch.name, func(t *testing.T) {
			_, request := issue()
			proof, err := s.Verify(ctx, binding, request, now)
			require.NoError(t, err)
			assert.ErrorIs(t, s.Take(ctx, mismatch.binding, mismatch.scope, proof.Token, now), ErrFailed)
			assert.ErrorIs(t, s.Take(ctx, binding, "login", proof.Token, now), ErrFailed, "failed consume also destroys the proof")
		})
	}
	_, request = issue()
	_, err = s.Verify(ctx, binding, request, now.Add(Lifetime))
	assert.ErrorIs(t, err, ErrFailed)
	_, request = issue()
	proof, err = s.Verify(ctx, binding, request, now)
	require.NoError(t, err)
	assert.ErrorIs(t, s.Take(ctx, binding, "login", proof.Token, now.Add(Lifetime)), ErrFailed)
	_, request = issue()
	proof, err = s.Verify(ctx, binding, request, now)
	require.NoError(t, err)
	t.Setenv("MAPLE_ANDROID_ATTESTATION_RELEASE_SHA256", strings.Repeat("02", 32))
	assert.ErrorIs(t, s.Take(ctx, binding, "login", proof.Token, now), ErrFailed, "policy changes invalidate issued proof")
}

func TestAndroidAttestationCheckinScope(t *testing.T) {
	configureAttestationTest(t)
	ctx, now := context.Background(), time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	binding := Binding{Host: "mapleai.dev", IP: "192.0.2.1"}
	for _, test := range []struct {
		name, issued, consumed string
		accepted               bool
	}{
		{"checkin succeeds once", "checkin", "checkin", true},
		{"login does not unlock checkin", "login", "checkin", false},
		{"checkin does not unlock login", "checkin", "login", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := &Service{store: newMemoryStore(10)}
			s.verify = func(_ context.Context, _ []string, _ string, _ []byte, message []byte, _ Policy, _ time.Time) error {
				assert.Contains(t, string(message), "\n"+test.issued+"\n")
				return nil
			}
			nonce, err := randomOpaque()
			require.NoError(t, err)
			challenge, err := s.Challenge(ctx, binding, ChallengeRequest{Version: 1, Scope: test.issued, ClientNonce: nonce}, now)
			require.NoError(t, err)
			assert.Equal(t, now.Add(60*time.Second).Unix(), challenge.ExpiresAt)
			input := VerifyRequest{Version: 1, ChallengeID: challenge.ChallengeID, Scope: test.issued, ClientNonce: nonce}
			proof, err := s.Verify(ctx, binding, input, now)
			require.NoError(t, err)
			assert.Equal(t, test.issued, proof.Scope)
			assert.Equal(t, now.Add(60*time.Second).Unix(), proof.ExpiresAt)
			_, err = s.Verify(ctx, binding, input, now)
			assert.ErrorIs(t, err, ErrFailed, "the checkin challenge has one verification attempt")
			err = s.Take(ctx, binding, test.consumed, proof.Token, now)
			if test.accepted {
				require.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, ErrFailed)
			}
			assert.ErrorIs(t, s.Take(ctx, binding, test.issued, proof.Token, now), ErrFailed, "consumption or a scope mismatch both destroy the proof")
		})
	}
}

func TestAndroidAttestationPolicyAndFailedVerification(t *testing.T) {
	configureAttestationTest(t)
	ctx, now := context.Background(), time.Now()
	binding := Binding{Host: "mapleai.dev", IP: "192.0.2.1"}
	s := &Service{store: newMemoryStore(1), verify: func(context.Context, []string, string, []byte, []byte, Policy, time.Time) error { return ErrFailed }}
	nonce, err := randomOpaque()
	require.NoError(t, err)
	input := ChallengeRequest{Version: 1, Scope: "login", ClientNonce: nonce}
	challenge, err := s.Challenge(ctx, binding, input, now)
	require.NoError(t, err)
	_, err = s.Challenge(ctx, binding, input, now)
	assert.ErrorIs(t, err, ErrUnavailable, "full store fails closed")
	request := VerifyRequest{Version: 1, ChallengeID: challenge.ChallengeID, Scope: "login", ClientNonce: nonce}
	_, err = s.Verify(ctx, binding, request, now)
	assert.ErrorIs(t, err, ErrFailed)
	s.verify = func(context.Context, []string, string, []byte, []byte, Policy, time.Time) error { return nil }
	_, err = s.Verify(ctx, binding, request, now)
	assert.ErrorIs(t, err, ErrFailed, "a failed certificate must not retry the same challenge")
	for _, invalid := range []ChallengeRequest{{Version: 2, Scope: "login", ClientNonce: nonce}, {Version: 1, Scope: "reset", ClientNonce: nonce}, {Version: 1, Scope: "login", ClientNonce: nonce + "="}} {
		_, err := s.Challenge(ctx, binding, invalid, now)
		assert.ErrorIs(t, err, ErrFailed)
	}
	t.Setenv("MAPLE_ANDROID_ATTESTATION_RELEASE_SHA256", "")
	t.Setenv("MAPLE_ANDROID_ATTESTATION_DEBUG_SHA256", strings.Repeat("03", 32))
	assert.False(t, Enabled(binding), "debug pins alone never opt into debug trust")
	t.Setenv("MAPLE_ANDROID_ATTESTATION_DEBUG_ENABLED", "true")
	assert.True(t, Enabled(binding))
	t.Setenv("MAPLE_ANDROID_ATTESTATION_ENABLED", "false")
	assert.False(t, Enabled(binding))
}

func TestAndroidAttestationRedisConsumeIsAtomic(t *testing.T) {
	server := miniredis.RunT(t)
	previousEnabled, previousRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = true, redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = common.RDB.Close(); common.RedisEnabled, common.RDB = previousEnabled, previousRDB })
	ctx, now := context.Background(), time.Now()
	store := &runtimeStore{memory: newMemoryStore(1)}
	record := tokenRecord{Scope: "login", Binding: "bound", Expires: now.Add(Lifetime).Unix()}
	require.NoError(t, store.put(ctx, "proof:test-hash", record, now))
	type result struct {
		record tokenRecord
		found  bool
		err    error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() { r, found, err := store.take(ctx, "proof:test-hash"); results <- result{r, found, err} }()
	}
	first, second := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	assert.NotEqual(t, first.found, second.found)
	if first.found {
		assert.Equal(t, record, first.record)
	} else {
		assert.Equal(t, record, second.record)
	}
	require.NoError(t, store.put(ctx, "challenge:test-hash", record, now))
	server.FastForward(Lifetime)
	_, found, err := store.take(ctx, "challenge:test-hash")
	require.NoError(t, err)
	assert.False(t, found)
}
