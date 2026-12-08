package middleware

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type turnstileCheckResponse struct {
	Success    bool     `json:"success"`
	ErrorCodes []string `json:"error-codes"`
	Hostname   string   `json:"hostname"`
	Action     string   `json:"action"`
}

// turnstileSiteverifyURL is a variable so tests can point it at a stub.
var turnstileSiteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// turnstileHTTPClient bounds siteverify so a stalled call cannot hang login.
var turnstileHTTPClient = &http.Client{Timeout: 10 * time.Second}

// Siteverify error codes caused by the server's configuration or by
// Cloudflare itself rather than by the visitor's token.
var turnstileServerErrorCodes = []string{"missing-input-secret", "invalid-input-secret", "internal-error"}

// TurnstileTokenHeader keeps the single-use challenge proof out of URLs.
const TurnstileTokenHeader = "X-Turnstile-Token"

func TurnstileCheck(scope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if androidAttestationCheck(c, scope) {
			return
		}
		configuration, err := service.ResolveHumanVerification(c.Request.Context())
		if err != nil {
			abortHumanCheck(c, "turnstile", HumanCheckUnavailable, humanCheckUnavailableMessage)
			return
		}
		if configuration.ExternalCaptcha != nil {
			provider := configuration.ExternalCaptcha.Provider
			token := c.GetHeader("X-Captcha-Token")
			if token == "" {
				abortHumanCheck(c, provider, HumanCheckRequired, "Please complete the human verification")
				return
			}
			err := service.VerifyExternalCaptcha(c.Request.Context(), configuration.ExternalCaptcha, token, c.GetHeader("X-Captcha-Randstr"), c.ClientIP())
			if err != nil {
				code := HumanCheckFailed
				if errors.Is(err, service.ErrExternalCaptchaUnavailable) {
					code = HumanCheckUnavailable
				}
				abortHumanCheck(c, provider, code, err.Error())
				return
			}
		}
		if configuration.TurnstileEnabled {
			response := c.GetHeader(TurnstileTokenHeader)
			queryToken := c.Query("turnstile")
			if response != "" && queryToken != "" && response != queryToken {
				abortHumanCheck(c, "turnstile", HumanCheckFailed, "Turnstile verification failed, please refresh and try again!")
				return
			}
			if response == "" {
				// Preserve older API clients while the console sends a header.
				response = queryToken
			}
			if response == "" {
				abortHumanCheck(c, "turnstile", HumanCheckRequired, "Turnstile token is empty")
				return
			}
			if len(response) > 2048 {
				abortHumanCheck(c, "turnstile", HumanCheckFailed, "Turnstile verification failed, please refresh and try again!")
				return
			}
			if configuration.SecretKey == "" {
				logger.LogError(c.Request.Context(), common.LogText("turnstile is enabled but the secret key is empty"))
				abortHumanCheck(c, "turnstile", HumanCheckUnavailable, humanCheckUnavailableMessage)
				return
			}
			form := url.Values{
				"secret":   {configuration.SecretKey},
				"response": {response},
				"remoteip": {c.ClientIP()},
			}
			request, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, turnstileSiteverifyURL, strings.NewReader(form.Encode()))
			if err != nil {
				abortHumanCheck(c, "turnstile", HumanCheckUnavailable, humanCheckUnavailableMessage)
				return
			}
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rawRes, err := turnstileHTTPClient.Do(request)
			if err != nil {
				logger.LogError(c.Request.Context(), common.LogText("turnstile siteverify request failed: %v", err))
				abortHumanCheck(c, "turnstile", HumanCheckUnavailable, humanCheckUnavailableMessage)
				return
			}
			defer rawRes.Body.Close()
			var res turnstileCheckResponse
			err = common.DecodeJson(io.LimitReader(rawRes.Body, 64<<10), &res)
			if err != nil || rawRes.StatusCode != http.StatusOK {
				logger.LogError(c.Request.Context(), common.LogText("turnstile siteverify returned an unusable response (status=%d)", rawRes.StatusCode))
				abortHumanCheck(c, "turnstile", HumanCheckUnavailable, humanCheckUnavailableMessage)
				return
			}
			if !res.Success || len(res.ErrorCodes) > 0 {
				if slices.ContainsFunc(res.ErrorCodes, func(code string) bool { return slices.Contains(turnstileServerErrorCodes, code) }) {
					logger.LogError(c.Request.Context(), common.LogText("turnstile siteverify rejected the server request: %v", res.ErrorCodes))
					abortHumanCheck(c, "turnstile", HumanCheckUnavailable, humanCheckUnavailableMessage)
					return
				}
				logger.LogWarn(c.Request.Context(), common.LogText("turnstile verification failed (ip=%s): %v", c.ClientIP(), res.ErrorCodes))
				abortHumanCheck(c, "turnstile", HumanCheckFailed, "Turnstile verification failed, please refresh and try again!")
				return
			}
			hostnameAllowed, err := service.TurnstileVerifiedHostnameAllowed(c.Request.Context(), configuration, res.Hostname)
			if err != nil {
				abortHumanCheck(c, "turnstile", HumanCheckUnavailable, humanCheckUnavailableMessage)
				return
			}
			if res.Action != scope || !hostnameAllowed {
				logger.LogWarn(c.Request.Context(), common.LogText("turnstile token was solved on an unexpected hostname (ip=%s)", c.ClientIP()))
				abortHumanCheck(c, "turnstile", HumanCheckFailed, "Turnstile verification failed, please refresh and try again!")
				return
			}
		}
		c.Next()
	}
}
