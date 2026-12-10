package controller

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestTopUpAmountChoices(t *testing.T) {
	payment := operation_setting.GetPaymentSetting()
	original := payment.AmountOptions
	t.Cleanup(func() { payment.AmountOptions = original })
	payment.AmountOptions = []int{10, 30, 60, 100, 200, 500}
	for _, amount := range []int64{1, 2, 9, 10, 30, 60, 100, 200, 500} {
		c, _ := gin.CreateTestContext(nil)
		assert.False(t, rejectCustomTopUpAmount(c, amount), "amount=%d", amount)
	}
	for _, amount := range []int64{0, -1, 11, 19, 20, 50, 61, 101, 1000} {
		response := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/amount", "", func(c *gin.Context) {
			assert.True(t, rejectCustomTopUpAmount(c, amount), "amount=%d", amount)
		})
		assert.Contains(t, response.Body.String(), `"success":false`)
		assert.Contains(t, response.Body.String(), `"message_key":"Custom top-up amount must be between {{min}} and {{max}}"`)
	}

	// An administrator's edit takes effect without restarting; no generated
	// large presets or an empty configuration may reopen arbitrary amounts.
	payment.AmountOptions = []int{35}
	c, _ := gin.CreateTestContext(nil)
	assert.False(t, rejectCustomTopUpAmount(c, 35))
	payment.AmountOptions = nil
	c, _ = gin.CreateTestContext(nil)
	assert.False(t, rejectCustomTopUpAmount(c, 10))
	response := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/amount", "", func(c *gin.Context) {
		assert.True(t, rejectCustomTopUpAmount(c, 35))
	})
	assert.Contains(t, response.Body.String(), `"success":false`)
}

func TestTopUpAmountQuoteRejectsUnlistedLargeAmountsBeforeUserLookup(t *testing.T) {
	payment := operation_setting.GetPaymentSetting()
	original := payment.AmountOptions
	t.Cleanup(func() { payment.AmountOptions = original })
	payment.AmountOptions = []int{10, 30, 60, 100, 200, 500}
	for _, amount := range []int{11, 20, 50, 101} {
		response := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/api/user/amount", fmt.Sprintf(`{"amount":%d}`, amount), RequestAmount)
		assert.Contains(t, response.Body.String(), `"success":false`)
		assert.Contains(t, response.Body.String(), `"message_key":"Custom top-up amount must be between {{min}} and {{max}}"`)
	}
}
