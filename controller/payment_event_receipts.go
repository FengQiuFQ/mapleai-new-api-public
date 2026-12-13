package controller

import (
	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// Called only after both the provider signature and configured merchant ID
// match. Epay's money field is the CNY face value, not credited quota.
func acceptVerifiedEpayPayment(c *gin.Context, receipt *epay.VerifyRes) error {
	if len(receipt.Money) > 80 {
		return model.ErrPaymentEventReceipt
	}
	amount, err := decimal.NewFromString(receipt.Money)
	if err != nil || amount.Exponent() < -8 || amount.Exponent() > 0 || amount.Coefficient().BitLen() > 128 || !amount.IsPositive() || !amount.Equal(amount.Round(2)) || receipt.TradeStatus != epay.StatusTradeSuccess {
		return model.ErrPaymentEventReceipt
	}
	order, err := epayCallbackOrder(c.Request.Context(), receipt.ServiceTradeNo)
	if err != nil {
		return err
	}
	// Validate before reserving the inbox's unique order identity. A signed but
	// mismatched notification must not block the later correct receipt.
	expected := decimal.NewFromFloat(order.Money)
	if order.ExpectedPaymentAmount != "" {
		expected, err = decimal.NewFromString(order.ExpectedPaymentAmount)
	}
	if err != nil || !amount.Equal(expected) || order.ExpectedPaymentCurrency != "" && order.ExpectedPaymentCurrency != "CNY" {
		return model.ErrPaymentReceiptMismatch
	}
	if order.PaymentMethod != "" && receipt.Type != order.PaymentMethod {
		return model.ErrPaymentMethodMismatch
	}
	paymentID := receipt.TradeNo
	if order.EpayGateway == "secondary" {
		paymentID = "secondary:" + paymentID
	}
	return service.AcceptVerifiedPaymentEvent(c.Request.Context(), model.VerifiedPaymentEvent{
		Provider: model.PaymentProviderEpay, EventID: "paid:" + paymentID,
		PaymentID: paymentID, OrderNo: receipt.ServiceTradeNo,
		Amount: amount.String(), Currency: "CNY", PaymentMethod: receipt.Type,
	})
}

func acceptVerifiedPancakePayment(c *gin.Context, event *service.WaffoPancakeWebhookEvent) error {
	amount, err := decimal.NewFromString(event.Data.Amount)
	if err != nil {
		return model.ErrPaymentEventReceipt
	}
	return service.AcceptVerifiedPaymentEvent(c.Request.Context(), model.VerifiedPaymentEvent{
		Provider: model.PaymentProviderWaffoPancake, EventID: event.Mode + ":" + event.ID,
		PaymentID: event.Mode + ":" + event.Data.OrderID, OrderNo: event.Data.OrderMerchantExternalID,
		Amount: amount.String(), Currency: event.Data.Currency, CustomerID: event.Data.MerchantProvidedBuyerIdentity,
	})
}
