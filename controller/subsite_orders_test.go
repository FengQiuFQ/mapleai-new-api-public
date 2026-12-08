package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/clause"
)

func TestSubsiteOrdersRefundProofAndUnifiedHold(t *testing.T) {
	fixture := setupSubsiteChannelsTest(t)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.CryptoPaymentOrder{}, &model.CryptoChainDeposit{}))
	require.NoError(t, db.AutoMigrate(model.PaymentRefundMigrationModels()...))
	oldKey := setting.StripeApiSecret
	setting.StripeApiSecret = "sk_test_subsite_refund_fixture"
	var previousConfig model.PaymentRefundConfig
	previousConfigErr := db.First(&previousConfig, 1).Error
	config := model.PaymentRefundConfig{ID: 1, Version: 1, StripeEnabled: true, AllowSubsiteRefund: true}
	require.NoError(t, db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&config).Error)
	owner, site := fixture.owners[0], fixture.sites[0]
	user := model.User{Username: fmt.Sprintf("refund-customer-%d", site.ID), AffCode: fmt.Sprintf("refund-customer-%d", site.ID), Role: common.RoleCommonUser, Status: common.UserStatusEnabled, SubsiteID: site.ID, Quota: 10000000}
	require.NoError(t, db.Create(&user).Error)
	now := time.Now().Unix()
	topup := model.TopUp{UserId: user.Id, Amount: 2, Money: 2, PaymentProvider: model.PaymentProviderStripe, TradeNo: fmt.Sprintf("private-refund-order-%d", user.Id), Status: common.TopUpStatusSuccess, CreateTime: now, CompleteTime: now, RefundedPaymentAmount: "0", RefundProviderBinding: service.PaymentRefundStripeBinding(setting.StripeApiSecret)}
	receipt := model.VerifiedPaymentEvent{Provider: model.PaymentProviderStripe, EventID: "private-refund-event", PaymentID: "private-refund-provider-payment", OrderNo: topup.TradeNo, Amount: "1250", Currency: "USD"}
	raw, err := common.Marshal(receipt)
	require.NoError(t, err)
	topup.VerifiedEventReceipt = string(raw)
	require.NoError(t, db.Create(&topup).Error)
	t.Cleanup(func() {
		setting.StripeApiSecret = oldKey
		assert.NoError(t, db.Where("user_id = ?", user.Id).Delete(&model.PaymentRefund{}).Error)
		assert.NoError(t, db.Where("source_key = ?", "topup:"+strconv.Itoa(topup.Id)).Delete(&model.PaymentRefundSourceLock{}).Error)
		assert.NoError(t, db.Where("id = ?", topup.Id).Delete(&model.TopUp{}).Error)
		assert.NoError(t, db.Unscoped().Where("id = ?", user.Id).Delete(&model.User{}).Error)
		if previousConfigErr == nil {
			assert.NoError(t, db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&previousConfig).Error)
		} else {
			assert.NoError(t, db.Where("id = 1").Delete(&model.PaymentRefundConfig{}).Error)
		}
	})
	actorID := owner.Id
	router := gin.New()
	group := router.Group("/api/subsite-admin", func(c *gin.Context) {
		c.Set("id", actorID)
		c.Set("role", common.RoleCommonUser)
		c.Set("session_id", fmt.Sprintf("owner-browser-session-%d", actorID))
		c.Set("auth_version", int64(1))
		c.Set("session_version", int64(1))
		c.Set("managed_subsite", &site)
		c.Set("subsite_actor_id", actorID)
	})
	registerSubsiteOrderRoutes(group)
	proof := func(action string, target int, revision int64, body string) string {
		digest := sha256.Sum256([]byte(body))
		context, err := common.Marshal(service.SubsiteManageContext{SubsiteID: site.ID, Action: action, TargetID: target, Revision: revision, Digest: hex.EncodeToString(digest[:])})
		require.NoError(t, err)
		binding, err := service.BindVerificationOperation(service.VerificationOperation{Scope: service.VerificationScopeSubsiteManage, Context: context})
		require.NoError(t, err)
		value, _, err := service.IssueSecurityProof(service.AuthIdentity{UserID: actorID, SessionID: fmt.Sprintf("owner-browser-session-%d", actorID), UserAuthVersion: 1, SessionVersion: 1}, service.VerificationMethodTwoFA, binding)
		require.NoError(t, err)
		return value
	}
	call := func(method, path, body, token string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "/api/subsite-admin"+path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Security-Proof", token)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}
	key := "topup:" + strconv.Itoa(topup.Id)
	path := "/orders/" + key
	read := call(http.MethodGet, path, "", "")
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	assert.Contains(t, read.Body.String(), `"display_paid_amount":"12.5"`)
	assert.Contains(t, read.Body.String(), `"paid_amount":"1250"`)
	assert.Contains(t, read.Body.String(), `"refund_available":true`)
	body := fmt.Sprintf(`{"source_kind":"topup","source_id":"%d","amount":"250","reason":"Customer request","idempotency_key":"subsite-refund-fixture-%d"}`, topup.Id, user.Id)
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, path+"/refund-request", body, "").Code)
	wrong := strings.Replace(body, `"250"`, `"251"`, 1)
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, path+"/refund-request", wrong, proof("refund_request", topup.Id, 0, body)).Code)
	assert.Equal(t, http.StatusBadRequest, call(http.MethodPost, "/orders/subscription:"+strconv.Itoa(topup.Id)+"/refund-request", body, proof("refund_request", topup.Id, 0, body)).Code)
	token := proof("refund_request", topup.Id, 0, body)
	created := call(http.MethodPost, path+"/refund-request", body, token)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	var response struct {
		Data subsiteRefundView `json:"data"`
	}
	require.NoError(t, common.Unmarshal(created.Body.Bytes(), &response))
	refund := response.Data
	assert.Equal(t, model.PaymentRefundReview, refund.State)
	assert.Equal(t, "2.5", refund.DisplayAmount)
	assert.Positive(t, refund.ReservedQuota)
	var balance model.User
	require.NoError(t, db.Select("quota").First(&balance, user.Id).Error)
	assert.Equal(t, user.Quota-refund.ReservedQuota, balance.Quota)
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, path+"/refund-request", body, token).Code)
	replayed := call(http.MethodPost, path+"/refund-request", body, proof("refund_request", topup.Id, 0, body))
	require.Equal(t, http.StatusOK, replayed.Code, replayed.Body.String())
	require.NoError(t, db.Select("quota").First(&balance, user.Id).Error)
	assert.Equal(t, user.Quota-refund.ReservedQuota, balance.Quota, "an explicit idempotent retry cannot reserve twice")
	var auditCount int64
	require.NoError(t, db.Model(&model.SubsiteAuditLog{}).Where("subsite_id = ? AND action = ?", site.ID, "refund_request").Count(&auditCount).Error)
	assert.EqualValues(t, 1, auditCount, "the request and its safe audit commit together; a replay adds neither")
	require.NoError(t, db.Model(&model.PaymentRefund{}).Where("id = ?", refund.ID).Updates(map[string]any{"review_note": "private-platform-review", "last_error": "private-provider-diagnostic"}).Error)
	history := call(http.MethodGet, path+"/refunds", "", "")
	require.Equal(t, http.StatusOK, history.Code, history.Body.String())
	for _, secret := range []string{topup.TradeNo, receipt.EventID, receipt.PaymentID, "private-platform-review", "private-provider-diagnostic", setting.StripeApiSecret, "provider_binding", "attempt_key"} {
		assert.NotContains(t, history.Body.String(), secret)
	}
	actorID = fixture.owners[1].Id
	assert.Equal(t, http.StatusForbidden, call(http.MethodGet, path+"/refunds", "", "").Code)
	cancelBody := fmt.Sprintf(`{"id":%d,"version":%d}`, refund.ID, refund.Version)
	cancelPath := "/refunds/" + strconv.Itoa(refund.ID) + "/cancel"
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, cancelPath, cancelBody, proof("refund_cancel", refund.ID, refund.Version, cancelBody)).Code)
	actorID = owner.Id
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, cancelPath, cancelBody, proof("refund_cancel", refund.ID, refund.Version+1, cancelBody)).Code)
	cancelled := call(http.MethodPost, cancelPath, cancelBody, proof("refund_cancel", refund.ID, refund.Version, cancelBody))
	require.Equal(t, http.StatusOK, cancelled.Code, cancelled.Body.String())
	assert.Contains(t, cancelled.Body.String(), `"state":"cancelled"`)
	require.NoError(t, db.Select("quota").First(&balance, user.Id).Error)
	assert.Equal(t, user.Quota, balance.Quota, "cancel releases the same unified hold")
	var audit []model.SubsiteAuditLog
	require.NoError(t, db.Where("subsite_id = ? AND target_type = ?", site.ID, "payment_refund").Order("id").Find(&audit).Error)
	require.Len(t, audit, 2)
	assert.Equal(t, "refund_cancel", audit[1].Action)
	auditJSON, err := common.Marshal(audit)
	require.NoError(t, err)
	assert.NotContains(t, string(auditJSON), "private-refund")
	assert.NotContains(t, string(auditJSON), "Customer request")
	assert.Equal(t, http.StatusConflict, call(http.MethodPost, cancelPath, cancelBody, proof("refund_cancel", refund.ID, refund.Version, cancelBody)).Code)
	require.NoError(t, db.Model(&config).Update("allow_subsite_refund", false).Error)
	read = call(http.MethodGet, path, "", "")
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	assert.Contains(t, read.Body.String(), `"refund_available":false`)
}
