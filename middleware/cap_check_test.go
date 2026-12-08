package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service/androidattestation"
	"github.com/QuantumNous/new-api/service/humancheck"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capChallengeBody struct {
	Challenge struct {
		C int `json:"c"`
		S int `json:"s"`
		D int `json:"d"`
	} `json:"challenge"`
	Token   string `json:"token"`
	Expires int64  `json:"expires"`
}

type capRedeemBody struct {
	Success bool   `json:"success"`
	Token   string `json:"token"`
	Expires int64  `json:"expires"`
	Error   string `json:"error"`
}

type humanCheckBody struct {
	Success  bool   `json:"success"`
	Message  string `json:"message"`
	Code     string `json:"code"`
	Verifier string `json:"verifier"`
}

func TestAndroidAttestationRejectsInvalidAndConflictingProofs(t *testing.T) {
	t.Setenv("MAPLE_ANDROID_ATTESTATION_ENABLED", "false")
	useHumanCheckOptions(t, map[string]string{"enabled": "false"}, nil)
	common.TurnstileCheckEnabled = false
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/proof", TurnstileCheck("login"), CapCheck("login"), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	for _, headers := range []map[string]string{
		{androidattestation.TokenHeader: "invalid"},
		{androidattestation.TokenHeader: strings.Repeat("a", 43), TurnstileTokenHeader: "cf-token"},
		{androidattestation.TokenHeader: strings.Repeat("a", 43), CapTokenHeader: "cap-token"},
		{androidattestation.TokenHeader: strings.Repeat("a", 43), "X-Captcha-Token": "external-token"},
	} {
		response := serveHumanCheck(router, "/proof", "{}", "192.0.2.2:1234", headers)
		var result humanCheckBody
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		assert.False(t, result.Success)
		assert.Equal(t, HumanCheckFailed, result.Code)
		assert.Equal(t, "android_attestation", result.Verifier)
	}
	response := serveHumanCheck(router, "/proof", "{}", "192.0.2.2:1234", nil)
	assert.Contains(t, response.Body.String(), `"success":true`, "absence must preserve the existing provider policy")
}

// useHumanCheckOptions applies option values through the same registry the
// options table uses and restores every touched setting afterwards.
func useHumanCheckOptions(t *testing.T, capOptions map[string]string, turnstileOptions map[string]string) {
	t.Helper()
	capSettings := config.GlobalConfig.Get("cap")
	turnstileSettings := config.GlobalConfig.Get("turnstile")
	previousCap, err := config.ConfigToMap(capSettings)
	require.NoError(t, err)
	previousTurnstile, err := config.ConfigToMap(turnstileSettings)
	require.NoError(t, err)
	previousEnabled, previousSecret := common.TurnstileCheckEnabled, common.TurnstileSecretKey
	previousRedisEnabled := common.RedisEnabled
	t.Cleanup(func() {
		require.NoError(t, config.UpdateConfigFromMap(capSettings, previousCap))
		require.NoError(t, config.UpdateConfigFromMap(turnstileSettings, previousTurnstile))
		common.TurnstileCheckEnabled, common.TurnstileSecretKey = previousEnabled, previousSecret
		common.RedisEnabled = previousRedisEnabled
	})
	// Tests use the in-memory limiter unless they start miniredis afterwards.
	common.RedisEnabled = false
	require.NoError(t, config.UpdateConfigFromMap(capSettings, capOptions))
	require.NoError(t, config.UpdateConfigFromMap(turnstileSettings, turnstileOptions))
}

// newHumanCheckRouter wires the Cap endpoints and a login route protected
// like router/api-router.go: Turnstile first, Cap second.
func newHumanCheckRouter(t *testing.T, verifier *humancheck.Cap) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	capRoute := router.Group("/api/cap/:scope")
	capRoute.Use(DisableCache())
	capRoute.POST("/challenge", CapRateLimit("challenge"), verifier.HandleChallenge)
	capRoute.POST("/redeem", CapRateLimit("redeem"), verifier.HandleRedeem)
	for _, scope := range []string{"login", "checkin"} {
		router.POST("/api/protected/"+scope, TurnstileCheck(scope), capCheck(verifier, scope), func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"success": true})
		})
	}
	return router
}

func serveHumanCheck(router http.Handler, path, body, remoteAddr string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.RemoteAddr = remoteAddr
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func solveCapNonce(salt, target string) string {
	for nonce := 0; ; nonce++ {
		digest := sha256.Sum256([]byte(salt + strconv.Itoa(nonce)))
		if strings.HasPrefix(hex.EncodeToString(digest[:]), target) {
			return strconv.Itoa(nonce)
		}
	}
}

// fetchSolvedCapChallenge gets a challenge for scope and returns a valid
// redeem body for it, solved the way the widget does, and the nonces.
func fetchSolvedCapChallenge(t *testing.T, router http.Handler, scope, remoteAddr string) (string, capChallengeBody, []string) {
	t.Helper()
	response := serveHumanCheck(router, "/api/cap/"+scope+"/challenge", "", remoteAddr, nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
	var challenge capChallengeBody
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &challenge))
	nonces := make([]string, challenge.Challenge.C)
	for i := range nonces {
		salt, target := humancheck.CapPuzzle(challenge.Token, i+1, challenge.Challenge.S, challenge.Challenge.D)
		nonces[i] = solveCapNonce(salt, target)
	}
	return `{"token":"` + challenge.Token + `","solutions":[` + strings.Join(nonces, ",") + `]}`, challenge, nonces
}

func redeemCap(t *testing.T, router http.Handler, scope, body, remoteAddr string) (int, capRedeemBody, string) {
	t.Helper()
	response := serveHumanCheck(router, "/api/cap/"+scope+"/redeem", body, remoteAddr, map[string]string{"Content-Type": "application/json"})
	var result capRedeemBody
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result), response.Body.String())
	return response.Code, result, response.Body.String()
}

func decodeHumanCheck(t *testing.T, response *httptest.ResponseRecorder) humanCheckBody {
	t.Helper()
	var body humanCheckBody
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body), response.Body.String())
	return body
}

var smallCapOptions = map[string]string{"enabled": "true", "challenge_count": "10", "difficulty": "2"}

func TestCapPuzzleMatchesWidgetVectors(t *testing.T) {
	// Vectors from the pinned widget's own prng (FNV-1a 32 + xorshift32,
	// @cap.js/widget 0.1.65) for token "test-token" with s=32, plus a solving
	// nonce and its SHA-256 digest.
	cases := []struct {
		index      int
		difficulty int
		salt       string
		target     string
		nonce      string
		digest     string
	}{
		{1, 4, "7cceb122f7be2eb77f7227e34a451ea4", "8a39", "62326", "8a39aaf07710989e95490789035b4686bed943f8ce50ad334e68882a46d24a60"},
		{2, 4, "ed40bd8ea4d11e3665e42a1df458b38e", "1d42", "127904", "1d42faac9d95fab9705d24698c3f176672aa571aeec2ec75a2d7fed64d56aa84"},
		{3, 4, "87d2245ea8693bb26cf8bb9d0aefed58", "189c", "122757", "189c989c7ae8ef18264217625da955312fe024b6b6a9a59df1cf52b7162eed60"},
		{1, 5, "7cceb122f7be2eb77f7227e34a451ea4", "8a394", "1353483", "8a394c3f09de585b543086598ce7a304835d05b2b6cca061b3e9b85967d5c520"},
	}
	for _, tc := range cases {
		salt, target := humancheck.CapPuzzle("test-token", tc.index, 32, tc.difficulty)
		assert.Equal(t, tc.salt, salt)
		assert.Equal(t, tc.target, target)
		digest := sha256.Sum256([]byte(salt + tc.nonce))
		assert.Equal(t, tc.digest, hex.EncodeToString(digest[:]))
		if tc.difficulty == 4 {
			assert.Equal(t, tc.nonce, solveCapNonce(salt, target), "the vector nonce is the first solution")
		}
	}
}

func TestCapChallengeRedeemAndSingleUseToken(t *testing.T) {
	for name, newVerifier := range map[string]func(t *testing.T) *humancheck.Cap{
		"memory": func(t *testing.T) *humancheck.Cap { return humancheck.NewMemoryCap(100) },
		"redis": func(t *testing.T) *humancheck.Cap {
			useRateLimitMiniRedis(t)
			return humancheck.NewRedisCap()
		},
	} {
		t.Run(name, func(t *testing.T) {
			useHumanCheckOptions(t, smallCapOptions, nil)
			router := newHumanCheckRouter(t, newVerifier(t))
			const remoteAddr = "192.0.2.21:1000"

			redeemBody, challenge, _ := fetchSolvedCapChallenge(t, router, "login", remoteAddr)
			assert.Equal(t, 10, challenge.Challenge.C)
			assert.Equal(t, 2, challenge.Challenge.D)
			status, redeemed, raw := redeemCap(t, router, "login", redeemBody, remoteAddr)
			require.Equal(t, http.StatusOK, status, raw)
			require.True(t, redeemed.Success)
			assert.Regexp(t, `^[0-9a-f]{16}:[0-9a-f]{48}$`, redeemed.Token)
			assert.Greater(t, redeemed.Expires, time.Now().UnixMilli())
			assert.LessOrEqual(t, redeemed.Expires, time.Now().Add(5*time.Minute).UnixMilli())

			// Replaying a redeemed challenge is rejected without a "reason".
			status, replayed, raw := redeemCap(t, router, "login", redeemBody, remoteAddr)
			assert.Equal(t, http.StatusForbidden, status)
			assert.False(t, replayed.Success)
			assert.Equal(t, "Verification failed", replayed.Error)
			assert.NotContains(t, raw, "reason")

			header := map[string]string{CapTokenHeader: redeemed.Token}
			first := serveHumanCheck(router, "/api/protected/login", "", remoteAddr, header)
			assert.Equal(t, http.StatusOK, first.Code)
			assert.True(t, decodeHumanCheck(t, first).Success)

			// The verification token works once.
			second := decodeHumanCheck(t, serveHumanCheck(router, "/api/protected/login", "", remoteAddr, header))
			assert.False(t, second.Success)
			assert.Equal(t, HumanCheckFailed, second.Code)
			assert.Equal(t, "cap", second.Verifier)
		})
	}
}

func TestCapRedeemRejectsInvalidSubmissions(t *testing.T) {
	useHumanCheckOptions(t, smallCapOptions, nil)
	verifier := humancheck.NewMemoryCap(100)
	router := newHumanCheckRouter(t, verifier)
	const remoteAddr = "192.0.2.22:1000"

	validBody, challenge, nonces := fetchSolvedCapChallenge(t, router, "login", remoteAddr)
	parts := strings.Split(challenge.Token, ".")
	require.Len(t, parts, 3)
	tamperedPayload := parts[0] + "." + strings.Replace(parts[1], parts[1][:4], "AAAA", 1) + "." + parts[2]
	withSolutions := func(solutions string) string {
		return `{"token":"` + challenge.Token + `","solutions":[` + solutions + `]}`
	}
	nineValid := strings.Join(nonces[:9], ",")

	cases := map[string]struct {
		scope string
		body  string
	}{
		"tampered signature":     {"login", strings.Replace(validBody, parts[2], parts[2][:len(parts[2])-2]+"AA", 1)},
		"tampered payload":       {"login", strings.Replace(validBody, challenge.Token, tamperedPayload, 1)},
		"header algorithm swap":  {"login", strings.Replace(validBody, parts[0], "eyJhbGciOiJub25lIn0", 1)},
		"wrong scope":            {"register", validBody},
		"solution count":         {"login", withSolutions(nineValid)},
		"fractional nonce":       {"login", withSolutions(nineValid + ",1.5")},
		"negative nonce":         {"login", withSolutions(nineValid + ",-1")},
		"leading zero nonce":     {"login", withSolutions(nineValid + ",01")},
		"exponent nonce":         {"login", withSolutions(nineValid + ",1e3")},
		"string nonce":           {"login", withSolutions(nineValid + `,"5"`)},
		"unsafe integer nonce":   {"login", withSolutions(nineValid + ",9007199254740992")},
		"wrong solution":         {"login", withSolutions(nineValid + ",999999999")},
		"missing solutions":      {"login", `{"token":"` + challenge.Token + `"}`},
		"oversized request body": {"login", `{"token":"` + strings.Repeat("a", 17<<10) + `"}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			status, result, raw := redeemCap(t, router, tc.scope, tc.body, "192.0.2.23:1000")
			assert.Contains(t, []int{http.StatusForbidden, http.StatusRequestEntityTooLarge}, status, raw)
			assert.False(t, result.Success)
			assert.NotContains(t, raw, "reason")
		})
	}

	// A rejected attempt does not burn the challenge.
	status, redeemed, raw := redeemCap(t, router, "login", validBody, remoteAddr)
	require.Equal(t, http.StatusOK, status, raw)

	expiredBody, _, _ := fetchSolvedCapChallenge(t, router, "login", remoteAddr)
	_, err := verifier.Redeem(context.Background(), "login", []byte(expiredBody), time.Now().Add(11*time.Minute))
	assert.ErrorIs(t, err, humancheck.ErrCapFailed)
	assert.ErrorContains(t, err, "expired")

	err = verifier.Take(context.Background(), "login", redeemed.Token, time.Now().Add(6*time.Minute))
	assert.ErrorContains(t, err, "verification_token_expired")
	assert.ErrorContains(t, verifier.Take(context.Background(), "login", redeemed.Token, time.Now()), "verification_token_unknown",
		"an expired token is still consumed")
}

func TestCapCheckEnforcesScopeAndHeader(t *testing.T) {
	useHumanCheckOptions(t, smallCapOptions, nil)
	router := newHumanCheckRouter(t, humancheck.NewMemoryCap(100))
	const remoteAddr = "192.0.2.24:1000"

	missing := decodeHumanCheck(t, serveHumanCheck(router, "/api/protected/login", "", remoteAddr, nil))
	assert.Equal(t, HumanCheckRequired, missing.Code)
	assert.Equal(t, "cap", missing.Verifier)

	malformed := decodeHumanCheck(t, serveHumanCheck(router, "/api/protected/login", "", remoteAddr, map[string]string{CapTokenHeader: "not-a-token"}))
	assert.Equal(t, HumanCheckFailed, malformed.Code)

	redeemBody, _, _ := fetchSolvedCapChallenge(t, router, "checkin", remoteAddr)
	status, redeemed, raw := redeemCap(t, router, "checkin", redeemBody, remoteAddr)
	require.Equal(t, http.StatusOK, status, raw)
	wrongScope := decodeHumanCheck(t, serveHumanCheck(router, "/api/protected/login", "", remoteAddr, map[string]string{CapTokenHeader: redeemed.Token}))
	assert.Equal(t, HumanCheckFailed, wrongScope.Code, "a check-in token must not unlock login")
	retry := decodeHumanCheck(t, serveHumanCheck(router, "/api/protected/checkin", "", remoteAddr, map[string]string{CapTokenHeader: redeemed.Token}))
	assert.Equal(t, HumanCheckFailed, retry.Code, "a token presented to the wrong scope is consumed")
}

func TestHumanCheckSelectsOneProviderAndChecksTurnstileActionAndHostname(t *testing.T) {
	type siteverifyReply struct {
		status int
		body   string
	}
	var reply atomic.Pointer[siteverifyReply]
	setReply := func(status int, body string) { reply.Store(&siteverifyReply{status: status, body: body}) }
	setReply(http.StatusOK, `{"success":false,"error-codes":["invalid-input-response"]}`)
	var calls atomic.Int32
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.NoError(t, r.ParseForm())
		assert.Equal(t, "test-secret", r.PostForm.Get("secret"))
		assert.Equal(t, "cf-token", r.PostForm.Get("response"))
		current := reply.Load()
		w.WriteHeader(current.status)
		_, _ = w.Write([]byte(current.body))
	}))
	t.Cleanup(stub.Close)
	previousURL := turnstileSiteverifyURL
	turnstileSiteverifyURL = stub.URL
	t.Cleanup(func() { turnstileSiteverifyURL = previousURL })

	useHumanCheckOptions(t, smallCapOptions, map[string]string{"hostnames": "console.example"})
	common.TurnstileCheckEnabled, common.TurnstileSecretKey = true, "test-secret"
	router := newHumanCheckRouter(t, humancheck.NewMemoryCap(100))
	const remoteAddr = "192.0.2.25:1000"
	redeemBody, _, _ := fetchSolvedCapChallenge(t, router, "login", remoteAddr)
	_, redeemed, _ := redeemCap(t, router, "login", redeemBody, remoteAddr)
	bothTokens := map[string]string{CapTokenHeader: redeemed.Token}
	login := func(query string, headers map[string]string) humanCheckBody {
		return decodeHumanCheck(t, serveHumanCheck(router, "/api/protected/login"+query, "", remoteAddr, headers))
	}

	missingTurnstile := login("", bothTokens)
	assert.Equal(t, HumanCheckRequired, missingTurnstile.Code)
	assert.Equal(t, "turnstile", missingTurnstile.Verifier)

	rejected := login("?turnstile=cf-token", bothTokens)
	assert.Equal(t, HumanCheckFailed, rejected.Code)
	assert.Equal(t, "turnstile", rejected.Verifier)

	setReply(http.StatusOK, `{"success":true,"error-codes":[],"hostname":"elsewhere.example","action":"login"}`)
	wrongHost := login("?turnstile=cf-token", bothTokens)
	assert.Equal(t, HumanCheckFailed, wrongHost.Code)
	assert.Equal(t, "turnstile", wrongHost.Verifier)

	setReply(http.StatusBadGateway, `upstream dial tcp 10.0.0.1:443: i/o timeout`)
	unavailable := login("?turnstile=cf-token", bothTokens)
	assert.Equal(t, HumanCheckUnavailable, unavailable.Code)
	assert.Equal(t, "Human verification is temporarily unavailable, please try again later", unavailable.Message)

	setReply(http.StatusOK, `{"success":false,"error-codes":["invalid-input-secret"]}`)
	misconfigured := login("?turnstile=cf-token", bothTokens)
	assert.Equal(t, HumanCheckUnavailable, misconfigured.Code)

	setReply(http.StatusOK, `{"success":true,"error-codes":[],"hostname":"console.example","action":"register"}`)
	assert.Equal(t, HumanCheckFailed, login("?turnstile=cf-token", nil).Code)
	setReply(http.StatusOK, `{"success":true,"error-codes":[],"hostname":"console.example","action":"login"}`)
	passed := login("", map[string]string{TurnstileTokenHeader: "cf-token"})
	assert.True(t, passed.Success)
	beforeConflict := calls.Load()
	conflict := login("?turnstile=other-token", map[string]string{TurnstileTokenHeader: "cf-token"})
	assert.False(t, conflict.Success)
	assert.Equal(t, HumanCheckFailed, conflict.Code)
	assert.Equal(t, "turnstile", conflict.Verifier)
	assert.Equal(t, beforeConflict, calls.Load(), "conflicting sources must not consume either proof")
	assert.True(t, login("?turnstile=cf-token", map[string]string{TurnstileTokenHeader: "cf-token"}).Success)
	// Turnstile is the sole provider even if both stored settings are on.
	assert.True(t, login("?turnstile=cf-token", nil).Success)
	common.TurnstileCheckEnabled = false
	assert.True(t, login("", bothTokens).Success, "Turnstile never consumed the unused Cap proof")
}

func TestHumanCheckDisabledAndBreakGlass(t *testing.T) {
	cases := map[string]struct {
		options    map[string]string
		forceOff   string
		capEnabled bool
	}{
		"disabled":                   {options: map[string]string{"enabled": "false"}},
		"break-glass env":            {options: smallCapOptions, forceOff: "true"},
		"break-glass with any value": {options: smallCapOptions, forceOff: "yes"},
		"break-glass explicitly off": {options: smallCapOptions, forceOff: "false", capEnabled: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			useHumanCheckOptions(t, tc.options, nil)
			common.TurnstileCheckEnabled = false
			t.Setenv(system_setting.CapForceDisableEnv, tc.forceOff)
			router := newHumanCheckRouter(t, humancheck.NewMemoryCap(100))

			assert.Equal(t, tc.capEnabled, system_setting.CapEnabled(), "the /api/status cap_check value")
			login := decodeHumanCheck(t, serveHumanCheck(router, "/api/protected/login", "", "192.0.2.26:1000", nil))
			challenge := serveHumanCheck(router, "/api/cap/login/challenge", "", "192.0.2.26:1000", nil)
			if tc.capEnabled {
				assert.Equal(t, HumanCheckRequired, login.Code)
				assert.Equal(t, http.StatusOK, challenge.Code)
				return
			}
			assert.True(t, login.Success, "a disabled verifier passes requests through")
			assert.Equal(t, http.StatusNotFound, challenge.Code)
			assert.JSONEq(t, `{"success":false,"error":"Not found"}`, challenge.Body.String())
		})
	}
}

func TestCapFailsClosedWhenStoreIsUnavailable(t *testing.T) {
	useHumanCheckOptions(t, smallCapOptions, nil)
	common.TurnstileCheckEnabled = false

	full := newHumanCheckRouter(t, humancheck.NewMemoryCap(1))
	firstBody, _, _ := fetchSolvedCapChallenge(t, full, "login", "192.0.2.27:1000")
	status, _, raw := redeemCap(t, full, "login", firstBody, "192.0.2.27:1000")
	require.Equal(t, http.StatusOK, status, raw)
	secondBody, _, _ := fetchSolvedCapChallenge(t, full, "login", "192.0.2.27:1000")
	status, result, raw := redeemCap(t, full, "login", secondBody, "192.0.2.27:1000")
	assert.Equal(t, http.StatusServiceUnavailable, status, raw)
	assert.Equal(t, "Verification is temporarily unavailable", result.Error)

	redisServer, _ := useRateLimitMiniRedis(t)
	shared := newHumanCheckRouter(t, humancheck.NewRedisCap())
	redeemBody, _, _ := fetchSolvedCapChallenge(t, shared, "login", "192.0.2.28:1000")
	_, redeemed, _ := redeemCap(t, shared, "login", redeemBody, "192.0.2.28:1000")
	redisServer.Close()
	down := decodeHumanCheck(t, serveHumanCheck(shared, "/api/protected/login", "", "192.0.2.28:1000", map[string]string{CapTokenHeader: redeemed.Token}))
	assert.False(t, down.Success)
	assert.Equal(t, HumanCheckUnavailable, down.Code)
	limited := serveHumanCheck(shared, "/api/cap/login/challenge", "", "192.0.2.28:1000", nil)
	assert.Equal(t, http.StatusServiceUnavailable, limited.Code, "the rate limiter fails closed with JSON")
	assert.JSONEq(t, `{"success":false,"error":"Verification is temporarily unavailable"}`, limited.Body.String())
}

func TestCapRedeemHasItsOwnRateLimit(t *testing.T) {
	useHumanCheckOptions(t, smallCapOptions, nil)
	router := newHumanCheckRouter(t, humancheck.NewMemoryCap(100))
	for range capRateLimits["redeem"].num {
		status, _, _ := redeemCap(t, router, "login", `{}`, "[2001:db8:1:2::1]:1000")
		require.Equal(t, http.StatusForbidden, status)
	}
	// Another address in the same IPv6 /64 shares the bucket.
	limited := serveHumanCheck(router, "/api/cap/login/redeem", `{}`, "[2001:db8:1:2::ffff]:1000", nil)
	assert.Equal(t, http.StatusTooManyRequests, limited.Code)
	assert.NotEmpty(t, limited.Header().Get("Retry-After"))
	assert.JSONEq(t, `{"success":false,"error":"Too many requests"}`, limited.Body.String())
	other := serveHumanCheck(router, "/api/cap/login/redeem", `{}`, "[2001:db8:1:3::1]:1000", nil)
	assert.Equal(t, http.StatusForbidden, other.Code)
}

func TestHumanCheckOptionValidation(t *testing.T) {
	useHumanCheckOptions(t, nil, nil)
	cases := []struct {
		key       string
		value     string
		forceOff  string
		redisDown bool
		valid     bool
	}{
		{key: "cap.difficulty", value: "3", valid: true},
		{key: "cap.difficulty", value: "9"},
		{key: "cap.challenge_count", value: "many"},
		{key: "cap.token_ttl_seconds", value: "300", valid: true},
		{key: "cap.enabled", value: "true", valid: true},
		{key: "cap.enabled", value: "true", forceOff: "true"},
		{key: "cap.enabled", value: "true", redisDown: true},
		{key: "cap.enabled", value: "false", forceOff: "true", valid: true},
		{key: "turnstile.hostnames", value: "console.example, www.console.example", valid: true},
		{key: "turnstile.hostnames", value: "https://console.example"},
		{key: "turnstile.hostnames", value: "console.example:443"},
	}
	for _, tc := range cases {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			t.Setenv(system_setting.CapForceDisableEnv, tc.forceOff)
			if tc.redisDown {
				redisServer, _ := useRateLimitMiniRedis(t)
				redisServer.Close()
			}
			err := humancheck.ValidateOptionUpdate(context.Background(), tc.key, tc.value)
			if tc.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}
