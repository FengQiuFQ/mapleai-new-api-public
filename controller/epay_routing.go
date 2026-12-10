package controller

import (
	"context"
	"errors"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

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
