package controller

import (
	"context"
	"errors"
	"net/http"
	"net/url"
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
	order, err := epayCallbackOrder(ctx, orderID)
	return order.EpayGateway, err
}

func epayCallbackOrder(ctx context.Context, orderID string) (model.EpayReconciliationOrder, error) {
	var order model.EpayReconciliationOrder
	if orderID == "" || len(orderID) > 255 || model.DB == nil {
		return order, model.ErrTopUpNotFound
	}
	// A completed subscription also has a top-up ledger row. Its original
	// subscription is authoritative, including for old ledger rows without a gateway.
	err := model.DB.WithContext(ctx).Model(&model.SubscriptionOrder{}).Where("trade_no = ? AND payment_provider = ?", orderID, model.PaymentProviderEpay).Take(&order).Error
	if err == nil {
		return order, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return order, err
	}
	err = model.DB.WithContext(ctx).Model(&model.TopUp{}).Where("trade_no = ? AND (payment_provider = ? OR payment_provider = '')", orderID, model.PaymentProviderEpay).Take(&order).Error
	return order, err
}

// A non-success notification has no state transition. Verify it using a
// configured merchant without requiring a payment row or touching settlement.
func epayClientForCallback(ctx context.Context, params map[string]string) *epay.Client {
	if params["trade_status"] == epay.StatusTradeSuccess {
		gateway, err := epayGatewayForOrder(ctx, params["out_trade_no"])
		if err != nil {
			return nil
		}
		return operation_setting.NewEpayCallbackClient(gateway, params["sign_type"])
	}
	for _, gateway := range []string{"primary", "secondary"} {
		client := operation_setting.NewEpayCallbackClient(gateway, params["sign_type"])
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

// Reject ambiguous signed input, including a parameter repeated across a POST
// body and its query string. No unsigned alternate value reaches settlement.
func epayCallbackParams(c *gin.Context) (map[string]string, error) {
	var values url.Values
	var err error
	if c.Request.Method == http.MethodPost {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		err = c.Request.ParseForm()
		values = c.Request.Form
	} else if c.Request.Method == http.MethodGet {
		values, err = url.ParseQuery(c.Request.URL.RawQuery)
	} else {
		return nil, model.ErrPaymentEventReceipt
	}
	if err != nil {
		return nil, err
	}
	params := make(map[string]string, len(values))
	for key, list := range values {
		if len(list) != 1 {
			return nil, model.ErrPaymentEventReceipt
		}
		params[key] = list[0]
	}
	return params, nil
}

func epayClientForOrder(ctx context.Context, orderID string) *epay.Client {
	gateway, err := epayGatewayForOrder(ctx, orderID)
	if err != nil {
		return nil
	}
	return operation_setting.NewEpayGatewayClient(gateway)
}
