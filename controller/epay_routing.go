package controller

import (
	"context"
	"errors"
	"strings"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// A legacy MD5 notification for an RSA merchant is only a query hint. Its
// signature, payment identity, amount and status never enter settlement.
func reconcileEpayCallback(c *gin.Context, client *epay.Client, params map[string]string, kind string) bool {
	if client == nil || client.Config == nil || !strings.EqualFold(client.Config.SignType, epay.SignTypeRSA) || !strings.EqualFold(params["sign_type"], epay.SignTypeMD5) || len(params["sign"]) != 32 || params["trade_status"] != epay.StatusTradeSuccess || !epayCallbackPartnerMatches(client, params) {
		return false
	}
	paid, err := service.ReconcileEpayOrder(c.Request.Context(), kind, params["out_trade_no"])
	return err == nil && paid
}

// The unverified order number only selects a saved merchant. Its signature,
// amount and status still have to pass the existing settlement checks.
func epayGatewayForOrder(ctx context.Context, orderID string) (string, error) {
	if orderID == "" || len(orderID) > 255 || model.DB == nil {
		return "", model.ErrTopUpNotFound
	}
	var topup model.TopUp
	err := model.DB.WithContext(ctx).Select("epay_gateway").Where("trade_no = ? AND (payment_provider = ? OR payment_provider = '')", orderID, model.PaymentProviderEpay).Take(&topup).Error
	if err == nil {
		return topup.EpayGateway, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	var subscription model.SubscriptionOrder
	err = model.DB.WithContext(ctx).Select("epay_gateway").Where("trade_no = ? AND payment_provider = ?", orderID, model.PaymentProviderEpay).Take(&subscription).Error
	return subscription.EpayGateway, err
}

// A non-success notification has no state transition. Verify it using a
// configured merchant without requiring a payment row or touching settlement.
func epayClientForCallback(ctx context.Context, params map[string]string) *epay.Client {
	if params["trade_status"] == epay.StatusTradeSuccess {
		return epayClientForOrder(ctx, params["out_trade_no"])
	}
	for _, gateway := range []string{"primary", "secondary"} {
		client := operation_setting.NewEpayGatewayClient(gateway)
		if !epayCallbackPartnerMatches(client, params) {
			continue
		}
		verified, err := client.Verify(params)
		if err == nil && verified.VerifyStatus {
			return client
		}
	}
	return nil
}

func epayClientForOrder(ctx context.Context, orderID string) *epay.Client {
	gateway, err := epayGatewayForOrder(ctx, orderID)
	if err != nil {
		return nil
	}
	return operation_setting.NewEpayGatewayClient(gateway)
}
