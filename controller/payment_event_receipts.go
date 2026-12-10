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
	amount, err := decimal.NewFromString(receipt.Money)
	if err != nil || receipt.TradeStatus != epay.StatusTradeSuccess {
		return model.ErrPaymentEventReceipt
	}
	gateway, err := epayGatewayForOrder(c.Request.Context(), receipt.ServiceTradeNo)
	if err != nil {
		return err
	}
	paymentID := receipt.TradeNo
	if gateway == "secondary" {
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
