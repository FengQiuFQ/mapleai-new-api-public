package model

import (
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubsiteOrdersDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteIdentityDatabase(t, dialect)
			require.NoError(t, db.AutoMigrate(&User{}, &Subsite{}, &TopUp{}, &SubscriptionOrder{}, &UserSubscription{}, &CryptoPaymentOrder{}, &CryptoChainDeposit{}, &PaymentRefundConfig{}))
			owner := User{Username: "order-owner", AffCode: "order-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			other := User{Username: "order-other-owner", AffCode: "order-other-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&owner).Error)
			require.NoError(t, db.Create(&other).Error)
			site := Subsite{OwnerUserID: owner.Id, Status: SubsiteActive, SiteName: "Order site"}
			require.NoError(t, db.Create(&site).Error)
			user := User{Username: "order-customer", AffCode: "order-customer", SubsiteID: site.ID, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 123}
			foreign := User{Username: "foreign-customer", AffCode: "foreign-customer", SubsiteID: site.ID + 1, Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			admin := User{Username: "tenant-admin-fixture", AffCode: "tenant-admin-fixture", SubsiteID: site.ID, Role: common.RoleAdminUser, Status: common.UserStatusEnabled}
			for _, customer := range []*User{&user, &foreign, &admin} {
				require.NoError(t, db.Create(customer).Error)
			}
			now := time.Now().Unix()
			topup := TopUp{UserId: user.Id, Amount: 2, Money: 3, PaymentProvider: PaymentProviderEpay, TradeNo: "private-topup-trade", Status: common.TopUpStatusSuccess, CreateTime: now, CompleteTime: now, RefundedPaymentAmount: "0"}
			receipt := VerifiedPaymentEvent{Provider: PaymentProviderEpay, EventID: "private-event", PaymentID: "private-provider-id", OrderNo: topup.TradeNo, Amount: "3", Currency: "CNY"}
			raw, err := common.Marshal(receipt)
			require.NoError(t, err)
			topup.VerifiedEventReceipt = string(raw)
			require.NoError(t, db.Create(&topup).Error)
			order := SubscriptionOrder{UserId: user.Id, TradeNo: "private-subscription-trade", PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusSuccess, CreateTime: now - 1}
			require.NoError(t, db.Create(&order).Error)
			shadow := TopUp{UserId: user.Id, TradeNo: order.TradeNo, Status: common.TopUpStatusSuccess, CreateTime: now - 1, RefundedPaymentAmount: "0"}
			require.NoError(t, db.Create(&shadow).Error)
			crypto := CryptoPaymentOrder{ID: "0123456789abcdef0123456789abcdef", UserID: user.Id, RequestKey: "private-request-key", Provider: "epusdt", ProviderTradeNo: "private-crypto-trade", ProviderSnapshot: "private-provider-config", PaymentURL: "https://private-provider.invalid", Status: CryptoPaymentCompleted, Amount: "4.25", Currency: "USD", CreditQuota: 45, CreatedAt: now - 2}
			require.NoError(t, db.Create(&crypto).Error)
			chain := CryptoChainDeposit{UserID: user.Id, Identity: "chain-private-identity", Chain: "bsc", TxHash: "private-chain-hash", From: "private-sender-address", To: "private-receiver-address", Token: "native", Raw: "1000000000000000000", State: "credited", CreditQuota: 55, CreatedAt: now - 3}
			require.NoError(t, db.Create(&chain).Error)
			for i, customer := range []User{owner, foreign, admin} {
				require.NoError(t, db.Create(&TopUp{UserId: customer.Id, TradeNo: "foreign-order-" + strconv.Itoa(i), Status: common.TopUpStatusPending, CreateTime: now}).Error)
			}
			rows, total, err := ListSubsiteOrders(t.Context(), site.ID, owner.Id, SubsiteOrderFilter{}, 0, 20)
			require.NoError(t, err)
			require.Len(t, rows, 4)
			assert.EqualValues(t, 4, total, "the subscription shadow must not duplicate an order")
			assert.Equal(t, "topup:"+strconv.Itoa(topup.Id), rows[0].Key)
			assert.Equal(t, "3", rows[0].PaidAmount)
			assert.Equal(t, "3", rows[0].DisplayPaidAmount)
			assert.Equal(t, "major", rows[0].AmountUnit)
			assert.Equal(t, "CNY", rows[0].Currency)
			assert.False(t, rows[0].RefundSupported, "a missing merchant binding remains visible but not refundable")
			assert.Equal(t, "4.25", rows[2].PaidAmount)
			assert.Equal(t, "4.25", rows[2].DisplayPaidAmount)
			assert.Equal(t, 55, rows[3].CreditedQuota)
			encoded, err := common.Marshal(rows)
			require.NoError(t, err)
			for _, secret := range []string{"private-topup-trade", "private-event", "private-provider-id", "private-subscription-trade", "private-crypto-trade", "private-provider-config", "private-provider.invalid", "private-chain-hash", "private-sender-address", "private-receiver-address", "foreign-customer", "tenant-admin-fixture"} {
				assert.NotContains(t, string(encoded), secret)
			}
			for _, row := range rows {
				loaded, balance, err := GetSubsiteOrder(t.Context(), site.ID, owner.Id, row.Key)
				require.NoError(t, err)
				assert.Equal(t, row.Key, loaded.Key)
				assert.Equal(t, 123, balance)
			}
			filtered, count, err := ListSubsiteOrders(t.Context(), site.ID, owner.Id, SubsiteOrderFilter{Search: rows[0].Key}, 0, 20)
			require.NoError(t, err)
			assert.EqualValues(t, 1, count)
			require.Len(t, filtered, 1)
			_, _, err = ListSubsiteOrders(t.Context(), site.ID, other.Id, SubsiteOrderFilter{}, 0, 20)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			_, _, err = GetSubsiteOrder(t.Context(), site.ID, owner.Id, "topup:"+strconv.Itoa(shadow.Id))
			assert.Error(t, err)
			for _, key := range []string{"topup:01", "subscription:-1", "crypto:NOT-HEX", "topup:1 OR 1=1", "foreign:1"} {
				_, _, err = GetSubsiteOrder(t.Context(), site.ID, owner.Id, key)
				assert.ErrorIs(t, err, ErrSubsiteInvalid)
			}
			require.NoError(t, db.Delete(&user).Error)
			rows, total, err = ListSubsiteOrders(t.Context(), site.ID, owner.Id, SubsiteOrderFilter{}, 0, 20)
			require.NoError(t, err)
			assert.Len(t, rows, 4)
			assert.EqualValues(t, 4, total, "financial history retains soft-deleted identities")
		})
	}
}
