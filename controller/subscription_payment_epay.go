package controller

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/shopspring/decimal"
)

type SubscriptionEpayPayRequest struct {
	PlanId        int    `json:"plan_id"`
	PaymentMethod string `json:"payment_method"`
}

func SubscriptionRequestEpay(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !requirePaymentCompliance(c) {
		return
	}

	var req SubscriptionEpayPayRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.PlanId <= 0 {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}

	plan, err := model.GetSubscriptionPlanById(req.PlanId)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	if !plan.Enabled {
		paymentError(c, common.NewMessage("Subscription plan is not enabled"))
		return
	}
	if plan.PriceAmount < 0.01 {
		paymentError(c, common.NewMessage("Plan amount is too low"))
		return
	}
	if !operation_setting.ContainsPayMethod(req.PaymentMethod) {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}
	if !epayQRMethod(req.PaymentMethod) {
		paymentError(c, common.NewMessage("Native QR payment is unavailable for this method"))
		return
	}

	userId := c.GetInt("id")
	if plan.MaxPurchasePerUser > 0 {
		count, err := model.CountUserSubscriptionsByPlan(userId, plan.Id)
		if err != nil {
			paymentError(c, common.NewMessage("Failed to create order"))
			return
		}
		if count >= int64(plan.MaxPurchasePerUser) {
			paymentError(c, common.NewMessage("Purchase limit for this plan has been reached"))
			return
		}
	}

	callBackAddress := service.GetCallbackAddress()
	returnUrl, err := url.Parse(callBackAddress + "/api/subscription/epay/return")
	if err != nil {
		paymentError(c, common.NewMessage("Callback URL configuration error"))
		return
	}
	notifyUrl, err := url.Parse(callBackAddress + "/api/subscription/epay/notify")
	if err != nil {
		paymentError(c, common.NewMessage("Callback URL configuration error"))
		return
	}

	tradeNo := fmt.Sprintf("%s%d", common.GetRandomString(6), time.Now().Unix())
	tradeNo = fmt.Sprintf("SUBUSR%dNO%s", userId, tradeNo)
	returnUrl, err = epayPaymentReturnURL(c, "subscription", tradeNo)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	gateway, supported := operation_setting.GetEpayRouting().Gateway(tradeNo, req.PaymentMethod, 0, false, strconv.FormatFloat(plan.PriceAmount, 'f', 2, 64))
	if !supported {
		paymentError(c, common.NewMessage("This payment method is not available for the selected amount"))
		return
	}
	client := operation_setting.NewEpayGatewayClient(gateway)
	if client == nil {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}

	order := &model.SubscriptionOrder{
		EpayReconciliationState: model.EpayReconciliationState{EpayReconcileEnabled: true},
		UserId:                  userId,
		PlanId:                  plan.Id,
		Money:                   plan.PriceAmount,
		TradeNo:                 tradeNo,
		PaymentMethod:           req.PaymentMethod,
		PaymentProvider:         model.PaymentProviderEpay,
		EpayGateway:             gateway,
		RefundProviderBinding:   service.PaymentRefundEpayBinding(client.BaseUrl.String(), client.Config.PartnerID, client.Config.Key, client.Config.SignType),
		ExpectedPaymentAmount:   decimal.NewFromFloat(plan.PriceAmount).Round(2).String(),
		ExpectedPaymentCurrency: "CNY",
		CreateTime:              time.Now().Unix(),
		Status:                  common.TopUpStatusPending,
	}
	if err := order.Insert(plan); err != nil {
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	result := epayQROrder{OrderID: tradeNo, Kind: "subscription", Amount: strconv.FormatFloat(plan.PriceAmount, 'f', 2, 64), Currency: "CNY", PaymentMethod: req.PaymentMethod, Status: order.Status, gateway: gateway}
	instruction, err := requestEpayPayment(c.Request.Context(), client, &epay.PurchaseArgs{
		Type:           req.PaymentMethod,
		ServiceTradeNo: tradeNo,
		Name:           fmt.Sprintf("SUB:%s", plan.Title),
		Money:          strconv.FormatFloat(plan.PriceAmount, 'f', 2, 64),
		Device:         epay.PC,
		NotifyUrl:      notifyUrl,
		ReturnUrl:      returnUrl,
	}, c.ClientIP())
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay QR creation unresolved trade_no=%s reason=%s", tradeNo, err.Error()))
		publishEpayPayment(c, result, err)
		return
	}
	result.QRCode, result.redirectURL, result.USDT = instruction.qrCode, instruction.redirectURL, instruction.usdt
	result.browserSubmit = instruction.browserSubmit
	publishEpayPayment(c, result, nil)
}

func SubscriptionEpayNotify(c *gin.Context) {
	var params map[string]string

	if c.Request.Method == "POST" {
		// POST 请求：从 POST body 解析参数
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		if err := c.Request.ParseForm(); err != nil {
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		params = lo.Reduce(lo.Keys(c.Request.PostForm), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.PostForm.Get(t)
			return r
		}, map[string]string{})
	} else {
		// GET 请求：从 URL Query 解析参数
		params = lo.Reduce(lo.Keys(c.Request.URL.Query()), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.URL.Query().Get(t)
			return r
		}, map[string]string{})
	}

	if len(params) == 0 {
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	client := epayClientForCallback(c.Request.Context(), params)
	if client == nil {
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	verifyInfo, err := client.Verify(params)
	if err != nil || !verifyInfo.VerifyStatus {
		if reconcileEpayCallback(c, client, params, "subscription") {
			_, _ = c.Writer.Write([]byte("success"))
			return
		}
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	if !epayCallbackPartnerMatches(client, params) {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook partner id mismatch path=%q client_ip=%s callback_pid=%q", c.Request.URL.Path, c.ClientIP(), params["pid"]))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	if verifyInfo.TradeStatus != epay.StatusTradeSuccess {
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	LockOrder(verifyInfo.ServiceTradeNo)
	defer UnlockOrder(verifyInfo.ServiceTradeNo)

	if err := acceptVerifiedEpayPayment(c, verifyInfo); err != nil {
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	_, _ = c.Writer.Write([]byte("success"))
}

// SubscriptionEpayReturn handles browser return after payment.
// It verifies the payload and completes the order, then redirects to console.
func SubscriptionEpayReturn(c *gin.Context) {
	var params map[string]string

	if c.Request.Method == "POST" {
		// POST 请求：从 POST body 解析参数
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		if err := c.Request.ParseForm(); err != nil {
			c.Redirect(http.StatusFound, paymentReturnPath("/wallet?pay=fail"))
			return
		}
		params = lo.Reduce(lo.Keys(c.Request.PostForm), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.PostForm.Get(t)
			return r
		}, map[string]string{})
	} else {
		// GET 请求：从 URL Query 解析参数
		params = lo.Reduce(lo.Keys(c.Request.URL.Query()), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.URL.Query().Get(t)
			return r
		}, map[string]string{})
	}

	if len(params) == 0 {
		c.Redirect(http.StatusFound, paymentReturnPath("/wallet?pay=fail"))
		return
	}

	client := epayClientForCallback(c.Request.Context(), params)
	if client == nil {
		c.Redirect(http.StatusFound, paymentReturnPath("/wallet?pay=fail"))
		return
	}
	verifyInfo, err := client.Verify(params)
	if err != nil || !verifyInfo.VerifyStatus {
		c.Redirect(http.StatusFound, paymentReturnPath("/wallet?pay=fail"))
		return
	}
	if !epayCallbackPartnerMatches(client, params) {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook partner id mismatch path=%q client_ip=%s callback_pid=%q", c.Request.URL.Path, c.ClientIP(), params["pid"]))
		c.Redirect(http.StatusFound, paymentReturnPath("/wallet?pay=fail"))
		return
	}
	if verifyInfo.TradeStatus == epay.StatusTradeSuccess {
		LockOrder(verifyInfo.ServiceTradeNo)
		defer UnlockOrder(verifyInfo.ServiceTradeNo)
		if err := acceptVerifiedEpayPayment(c, verifyInfo); err != nil {
			c.Redirect(http.StatusFound, paymentReturnPath("/wallet?pay=fail"))
			return
		}
		c.Redirect(http.StatusFound, paymentDonePath(verifyInfo.ServiceTradeNo))
		return
	}
	c.Redirect(http.StatusFound, paymentDonePath(verifyInfo.ServiceTradeNo))
}
