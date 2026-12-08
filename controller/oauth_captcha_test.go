package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOAuthLoginCaptchaFailureHasNoFlowOrSessionSideEffects(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	previousEnabled, previousKey, previousSecret := common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey
	common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey = true, "fixture-site", "fixture-secret"
	t.Cleanup(func() {
		common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey = previousEnabled, previousKey, previousSecret
	})
	var before int64
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Count(&before).Error)
	result := securityEnrollmentRequest(http.MethodPost, "/api/oauth/state", `{"provider":"github","intent":"login"}`, "", identity, GenerateOAuthCode)
	var decoded map[string]any
	require.NoError(t, common.Unmarshal(result.Body.Bytes(), &decoded))
	assert.False(t, decoded["success"].(bool), result.Body.String())
	assert.Equal(t, "HUMAN_CHECK_REQUIRED", decoded["code"])
	assert.Empty(t, result.Header().Values("Set-Cookie"))
	var after int64
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Count(&after).Error)
	assert.Equal(t, before, after)
	_, current, err := service.ValidateLoginSession(identity)
	require.NoError(t, err)
	assert.Equal(t, user.Id, current.Id)
}
