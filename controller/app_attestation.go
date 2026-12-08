package controller

import (
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/androidattestation"
	"github.com/gin-gonic/gin"
)

func writeAppAttestationError(c *gin.Context, err error) {
	status, code, message := http.StatusBadRequest, "ATTESTATION_FAILED", "Human verification failed, please try again"
	if errors.Is(err, androidattestation.ErrUnavailable) {
		status, code, message = http.StatusServiceUnavailable, "ATTESTATION_UNAVAILABLE", "Human verification is temporarily unavailable, please try again later"
	}
	common.ApiErrorStatus(c, status, common.NewMessage(message), gin.H{"code": code, "verifier": "android_attestation"})
}

func StartAppAttestation(c *gin.Context) {
	setAuthNoStore(c)
	var input androidattestation.ChallengeRequest
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 1024), &input) != nil {
		writeAppAttestationError(c, androidattestation.ErrFailed)
		return
	}
	result, err := androidattestation.Default.Challenge(c.Request.Context(), middleware.AndroidAttestationBinding(c), input, time.Now())
	if err != nil {
		writeAppAttestationError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func VerifyAppAttestation(c *gin.Context) {
	setAuthNoStore(c)
	var input androidattestation.VerifyRequest
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10), &input) != nil {
		writeAppAttestationError(c, androidattestation.ErrFailed)
		return
	}
	result, err := androidattestation.Default.Verify(c.Request.Context(), middleware.AndroidAttestationBinding(c), input, time.Now())
	if err != nil {
		writeAppAttestationError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}
