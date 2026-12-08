package humancheck

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// capRedeemBodyLimit bounds a redeem body; format 1 with the largest accepted
// challenge count needs about 4 KiB.
const capRedeemBodyLimit = 16 << 10

// The widget reads every response as JSON and shows the "error" text. Failure
// bodies never carry a "reason" field: with one, the widget would show a
// troubleshooting link to a third-party site with diagnostic data.
const (
	capNotFoundMessage    = "Not found"
	capFailedMessage      = "Verification failed"
	capUnavailableMessage = "Verification is temporarily unavailable"
)

// HandleChallenge serves POST /api/cap/:scope/challenge.
func (e *Cap) HandleChallenge(c *gin.Context) {
	scope := c.Param("scope")
	if !c.GetBool("cap_request_enabled") && !system_setting.CapEnabled() || !IsCapScope(scope) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": capNotFoundMessage})
		return
	}
	body, err := e.Challenge(scope, time.Now())
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("cap challenge failed (scope=%s): %v", scope, err))
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": capUnavailableMessage})
		return
	}
	c.JSON(http.StatusOK, body)
}

// HandleRedeem serves POST /api/cap/:scope/redeem.
func (e *Cap) HandleRedeem(c *gin.Context) {
	scope := c.Param("scope")
	if !c.GetBool("cap_request_enabled") && !system_setting.CapEnabled() || !IsCapScope(scope) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": capNotFoundMessage})
		return
	}
	var body []byte
	if c.Request.Body != nil {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, capRedeemBodyLimit))
		if err != nil {
			status := http.StatusBadRequest
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				status = http.StatusRequestEntityTooLarge
			}
			c.JSON(status, gin.H{"success": false, "error": capFailedMessage})
			return
		}
	}
	result, err := e.Redeem(c.Request.Context(), scope, body, time.Now())
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"success": true, "token": result.Token, "expires": result.Expires})
	case errors.Is(err, ErrCapUnavailable):
		logger.LogError(c.Request.Context(), common.LogText("cap redeem unavailable (scope=%s): %v", scope, err))
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": capUnavailableMessage})
	default:
		// The reason is a fixed code; tokens and solutions are never logged.
		logger.LogWarn(c.Request.Context(), common.LogText("cap redeem rejected (scope=%s, ip=%s): %v", scope, c.ClientIP(), err))
		c.JSON(http.StatusForbidden, gin.H{"success": false, "error": capFailedMessage})
	}
}
