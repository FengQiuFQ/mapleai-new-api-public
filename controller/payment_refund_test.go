package controller

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPaymentRefundSourceUsesOwnerAndNativeMoneyFacts(t *testing.T) {
	for _, scenario := range []string{"owner", "root", "another user", "administrator", "machine token", "missing session", "tenant host", "tenant order"} {
		t.Run(scenario, func(t *testing.T) {
			_, identity, target := setupAdminUserTest(t)
			require.NoError(t, model.DB.AutoMigrate(&model.TopUp{}, &model.SubscriptionOrder{}))
			receipt := model.VerifiedPaymentEvent{Provider: model.PaymentProviderStripe, EventID: "evt-source", PaymentID: "cs-source-private", OrderNo: "source-fixture", Amount: "2000", Currency: "USD"}
			raw, err := common.Marshal(receipt)
			require.NoError(t, err)
			order := model.TopUp{UserId: target.Id, Money: 20, TradeNo: receipt.OrderNo, Status: common.TopUpStatusSuccess, PaymentProvider: receipt.Provider, VerifiedEventReceipt: string(raw), RefundedPaymentAmount: "100", RefundProviderBinding: "private-merchant-binding"}
			require.NoError(t, model.DB.Create(&order).Error)
			role := common.RoleCommonUser
			handler := GetUserPaymentRefundSource
			if scenario == "owner" {
				identity.UserID = target.Id
			}
			if scenario == "root" || scenario == "tenant order" {
				role = common.RoleRootUser
			}
			if scenario == "administrator" {
				role = common.RoleAdminUser
			}
			if scenario == "machine token" {
				identity.SessionID = "pat:42"
			}
			if scenario == "missing session" {
				identity.SessionID = ""
			}
			if scenario == "tenant order" {
				require.NoError(t, model.DB.Model(target).Update("subsite_id", 7).Error)
			}
			if scenario == "tenant host" {
				handler = func(c *gin.Context) {
					c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7}))
					GetUserPaymentRefundSource(c)
				}
			}
			response := adminUserRequest(http.MethodGet, "/api/user/payment-refunds/source?source_kind=topup&source_id="+strconv.Itoa(order.Id), "", "", identity, role, nil, handler)
			if scenario != "owner" && scenario != "root" {
				assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
				assert.NotContains(t, response.Body.String(), "paid_amount")
				return
			}
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var data struct {
				Data model.PaymentRefundSource `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &data))
			assert.Equal(t, "minor", data.Data.AmountUnit)
			assert.EqualValues(t, 2, data.Data.CurrencyExponent)
			assert.Equal(t, "20", data.Data.DisplayPaidAmount)
			assert.Equal(t, "1", data.Data.DisplayRefundedAmount)
			assert.NotContains(t, response.Body.String(), "cs-source-private")
			assert.NotContains(t, response.Body.String(), "private-merchant-binding")
		})
	}
}
