package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateRedemptionPreservesUsedHistory(t *testing.T) {
	db := setupStripeSettlementTest(t)
	require.NoError(t, db.AutoMigrate(&model.Redemption{}))
	code := model.Redemption{Key: "00000000000000000000000000000093", Name: "used", Quota: 100, Status: common.RedemptionCodeStatusUsed, UsedUserId: 88, RedeemedTime: 123}
	require.NoError(t, db.Create(&code).Error)
	for _, query := range []string{"", "?status_only=true"} {
		request := httptest.NewRequest(http.MethodPut, "/api/redemption/"+query,
			bytes.NewBufferString(fmt.Sprintf(`{"id":%d,"name":"stale","quota":200,"status":%d,"redeemed_time":0}`, code.Id, common.RedemptionCodeStatusEnabled)))
		request.Header.Set("Content-Type", "application/json")
		writer := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(writer)
		context.Request = request
		UpdateRedemption(context)
		var response struct{ Success bool }
		require.NoError(t, common.Unmarshal(writer.Body.Bytes(), &response))
		assert.False(t, response.Success)
	}
	require.NoError(t, db.First(&code, code.Id).Error)
	assert.Equal(t, common.RedemptionCodeStatusUsed, code.Status)
	assert.Equal(t, 88, code.UsedUserId)
	assert.EqualValues(t, 123, code.RedeemedTime)
	assert.Equal(t, 100, code.Quota)
}

func TestRedemptionCreationReturnsCodeOnlyOnce(t *testing.T) {
	db := setupStripeSettlementTest(t)
	require.NoError(t, db.AutoMigrate(&model.Redemption{}, &model.AuditLog{}))
	request := httptest.NewRequest(http.MethodPost, "/api/redemption/", bytes.NewBufferString(`{"name":"once","quota":100,"count":2}`))
	request.Header.Set("Content-Type", "application/json")
	writer := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(writer)
	context.Request = request
	AddRedemption(context)
	var created struct {
		Success bool
		Data    []string
	}
	require.NoError(t, common.Unmarshal(writer.Body.Bytes(), &created))
	require.True(t, created.Success, writer.Body.String())
	require.Len(t, created.Data, 2)
	var stored []model.Redemption
	require.NoError(t, db.Find(&stored).Error)
	require.Len(t, stored, 2)
	for _, code := range stored {
		require.NotNil(t, code.KeyHash)
		for _, key := range created.Data {
			assert.NotEqual(t, key, code.Key)
		}
	}
	listWriter := httptest.NewRecorder()
	listContext, _ := gin.CreateTestContext(listWriter)
	listContext.Request = httptest.NewRequest(http.MethodGet, "/api/redemption/", nil)
	GetAllRedemptions(listContext)
	for _, key := range created.Data {
		assert.NotContains(t, listWriter.Body.String(), key)
	}
	assert.Contains(t, listWriter.Body.String(), `"key_available":false`)
	for _, code := range stored {
		assert.NotContains(t, listWriter.Body.String(), *code.KeyHash)
	}
}
