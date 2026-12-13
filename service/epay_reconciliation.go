package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
)

var errEpayQuery = errors.New("Payment status could not be verified")

// Across callback hints, owner polling and the scheduled pass, never run more
// than four provider queries on this node. The row lease also spans replicas.
var epayQuerySlots = make(chan struct{}, 4)

func ReconcileEpayOrder(ctx context.Context, kind, tradeNo string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	order, err := model.GetEpayReconciliationOrder(ctx, kind, tradeNo)
	if err != nil || !order.EpayReconcileEnabled {
		return false, err
	}
	if order.Status == common.TopUpStatusSuccess {
		return order.VerifiedEventReceipt != "", nil
	}
	select {
	case epayQuerySlots <- struct{}{}:
		defer func() { <-epayQuerySlots }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	now := time.Now().Unix()
	claimed, err := model.ClaimEpayReconciliation(ctx, order, now)
	if err != nil || !claimed {
		return false, err
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer stop()
		_ = model.ReleaseEpayReconciliation(cleanup, order, now)
	}()
	client := operation_setting.NewEpayGatewayClient(order.EpayGateway)
	if client == nil {
		return false, errEpayQuery
	}
	fields, err := queryEpayOrder(ctx, client, order.TradeNo)
	if err != nil {
		return false, err
	}
	// Only an independently authenticated provider query may replace a missing
	// callback. The browser URL and notification hint are never payment evidence.
	if fields["pid"] != client.Config.PartnerID || fields["out_trade_no"] != order.TradeNo || fields["type"] != order.PaymentMethod || order.ExpectedPaymentCurrency != "CNY" || fields["currency"] != "" && fields["currency"] != "CNY" {
		return false, model.ErrPaymentReceiptMismatch
	}
	paid := fields["status"] == "1" || fields["trade_status"] == epay.StatusTradeSuccess
	if !paid {
		return false, nil
	}
	if fields["trade_status"] != "" && fields["trade_status"] != epay.StatusTradeSuccess || fields["status"] != "" && fields["status"] != "1" {
		return false, model.ErrPaymentReceiptMismatch
	}
	if len(fields["money"]) > 80 {
		return false, model.ErrPaymentReceiptMismatch
	}
	amount, err := decimal.NewFromString(fields["money"])
	expected, expectedErr := decimal.NewFromString(order.ExpectedPaymentAmount)
	if err != nil || expectedErr != nil || amount.Exponent() < -8 || amount.Exponent() > 0 || amount.Coefficient().BitLen() > 128 || !amount.IsPositive() || !amount.Equal(expected) || !amount.Equal(amount.Round(2)) || fields["trade_no"] == "" || len(fields["trade_no"]) > 220 {
		return false, model.ErrPaymentReceiptMismatch
	}
	paymentID := fields["trade_no"]
	if order.EpayGateway == "secondary" {
		paymentID = "secondary:" + paymentID
	}
	err = AcceptVerifiedPaymentEvent(ctx, model.VerifiedPaymentEvent{
		Provider: model.PaymentProviderEpay, EventID: "paid:" + paymentID, PaymentID: paymentID,
		OrderNo: order.TradeNo, Amount: amount.String(), Currency: "CNY", PaymentMethod: order.PaymentMethod,
	})
	if err != nil {
		return false, err
	}
	settled, err := model.GetEpayReconciliationOrder(ctx, kind, tradeNo)
	return err == nil && settled.Status == common.TopUpStatusSuccess, err
}

func queryEpayOrder(ctx context.Context, client *epay.Client, tradeNo string) (map[string]string, error) {
	endpoint := *client.BaseUrl
	if endpoint.Scheme != "https" || endpoint.User != nil || endpoint.Host == "" || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errEpayQuery
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/")
	for _, suffix := range []string{"/api/pay/submit", "/api/pay/create", "/api/pay/query", "/submit.php", "/mapi.php", "/api.php"} {
		if base, ok := strings.CutSuffix(endpoint.Path, suffix); ok {
			endpoint.Path = base
			break
		}
	}
	endpoint.RawPath = ""
	var request *http.Request
	var err error
	rsa := strings.EqualFold(client.Config.SignType, epay.SignTypeRSA)
	if rsa {
		endpoint.Path += "/api/pay/query"
		fields, signErr := client.SignParams(map[string]string{"pid": client.Config.PartnerID, "out_trade_no": tradeNo})
		if signErr != nil {
			return nil, errEpayQuery
		}
		form := url.Values{}
		for key, value := range fields {
			form.Set(key, value)
		}
		request, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	} else {
		endpoint.Path += "/api.php"
		endpoint.RawQuery = url.Values{"act": {"order"}, "pid": {client.Config.PartnerID}, "key": {client.Config.Key}, "out_trade_no": {tradeNo}}.Encode()
		request, err = http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	}
	if err != nil {
		return nil, errEpayQuery
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	httpClient := GetHttpClient()
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	bounded := *httpClient
	bounded.Timeout, bounded.Jar = 8*time.Second, nil
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := bounded.Do(request)
	if err != nil {
		// net/url errors may contain the legacy merchant key; never propagate.
		return nil, errEpayQuery
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 || response.StatusCode != http.StatusOK {
		return nil, errEpayQuery
	}
	if rsa {
		fields, err := client.VerifyResponse(body)
		if err != nil {
			return nil, errEpayQuery
		}
		return fields, nil
	}
	// The legacy endpoint authenticates the query with the saved merchant key
	// over TLS; it does not sign its JSON. It must not follow a redirect.
	var raw map[string]common.RawMessage
	if common.Unmarshal(body, &raw) != nil {
		return nil, errEpayQuery
	}
	fields := make(map[string]string, len(raw))
	for key, value := range raw {
		var text string
		if common.Unmarshal(value, &text) != nil {
			text = string(value)
			if _, err := strconv.ParseFloat(text, 64); err != nil {
				continue
			}
		}
		fields[key] = text
	}
	if fields["code"] != "1" {
		return nil, errEpayQuery
	}
	return fields, nil
}

func RunEpayReconciliationPass(ctx context.Context) error {
	rows, err := model.ListDueEpayReconciliations(ctx, 20)
	if err != nil {
		return err
	}
	var group sync.WaitGroup
	var failed atomic.Bool
	jobs := make(chan model.EpayReconciliationOrder, len(rows))
	for _, row := range rows {
		jobs <- row
	}
	close(jobs)
	for range min(cap(epayQuerySlots), len(rows)) {
		group.Go(func() {
			for row := range jobs {
				if ctx.Err() != nil {
					return
				}
				if _, err := ReconcileEpayOrder(ctx, row.Kind, row.TradeNo); err != nil {
					failed.Store(true)
					reason := "query_or_signature"
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						reason = "cancelled_or_timed_out"
					} else if errors.Is(err, model.ErrPaymentReceiptMismatch) {
						reason = "receipt_mismatch"
					}
					logger.LogWarn(ctx, common.LogText("Epay reconciliation failed kind=%s order_id=%d reason=%s", row.Kind, row.Id, reason))
				}
			}
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if failed.Load() {
		return errEpayQuery
	}
	return ctx.Err()
}

const EpayReconciliationTaskType = "epay_order_reconciliation"

type epayReconciliationTask struct{}

func init()                                            { RegisterSystemTaskHandler(epayReconciliationTask{}) }
func (epayReconciliationTask) Type() string            { return EpayReconciliationTaskType }
func (epayReconciliationTask) Interval() time.Duration { return 15 * time.Second }
func (epayReconciliationTask) NewPayload() any         { return nil }
func (epayReconciliationTask) Enabled() bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return model.DB != nil && model.HasDueEpayReconciliations(ctx)
}
func (epayReconciliationTask) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, release, err := common.EnterMaintenanceOperation(ctx)
	if err != nil {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if err := RunEpayReconciliationPass(ctx); err != nil {
		failSystemTask(task, runnerID, errEpayQuery)
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"progress": 100}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}
