package model

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func openingQuota(t *testing.T, dollars int64) int {
	t.Helper()
	quota, err := common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(dollars).Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
	require.NoError(t, err)
	return quota
}

func openingFixture(t *testing.T, dialect string) (*gorm.DB, User, User) {
	t.Helper()
	db := subsiteIdentityDatabase(t, dialect)
	require.NoError(t, db.AutoMigrate(&User{}, &Option{}, &TopUp{}, &SubscriptionOrder{}))
	require.NoError(t, db.AutoMigrate(SubsiteMigrationModels()...))
	admin := User{Username: "opening-admin", AffCode: "opening-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled}
	user := User{Username: "opening-owner", AffCode: "opening-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: openingQuota(t, 200)}
	require.NoError(t, db.Create(&admin).Error)
	require.NoError(t, db.Create(&user).Error)
	return db, admin, user
}

func openingPaidTopup(t *testing.T, db *gorm.DB, userID int, provider, reference string, amount int64, money float64, paid, refunded string) TopUp {
	t.Helper()
	event := VerifiedPaymentEvent{Provider: provider, EventID: reference + "-event", PaymentID: reference + "-payment", OrderNo: reference, Amount: paid, Currency: "USD"}
	if provider == PaymentProviderEpay {
		event.Currency = "CNY"
	}
	if provider == PaymentProviderCreem {
		event.Currency = "EUR"
	}
	require.NoError(t, event.Validate())
	raw, err := common.Marshal(event)
	require.NoError(t, err)
	row := TopUp{UserId: userID, TradeNo: reference, Amount: amount, Money: money, PaymentProvider: provider, Status: common.TopUpStatusSuccess, VerifiedEventReceipt: string(raw), RefundedPaymentAmount: refunded}
	require.NoError(t, db.Create(&row).Error)
	return row
}

func TestSubsiteApplicationOpeningDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			t.Run("free tier uses verified net credits across currencies and excludes other funds", func(t *testing.T) {
				db, _, user := openingFixture(t, dialect)
				require.NoError(t, db.Model(&user).Update("quota", 0).Error)
				openingPaidTopup(t, db, user.Id, PaymentProviderEpay, "epay-credit", 300, 2100, "300", "50")
				openingPaidTopup(t, db, user.Id, PaymentProviderStripe, "stripe-credit", 990000, 150, "15000", "0")
				openingPaidTopup(t, db, user.Id, PaymentProviderCreem, "creem-credit", int64(openingQuota(t, 100)), 9999, "10000", "0")
				openingPaidTopup(t, db, user.Id, PaymentProviderEpay, "fully-refunded", 1000, 1000, "1000", "1000")
				pending := openingPaidTopup(t, db, user.Id, PaymentProviderEpay, "pending-credit", 1000, 1000, "1000", "0")
				require.NoError(t, db.Model(&pending).Update("status", common.TopUpStatusPending).Error)
				manual := TopUp{UserId: user.Id, TradeNo: "manual-gift", Amount: 5000, Money: 5000, Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderEpay}
				require.NoError(t, db.Create(&manual).Error)
				shadow := openingPaidTopup(t, db, user.Id, PaymentProviderEpay, "subscription-shadow", 2000, 2000, "2000", "0")
				require.NoError(t, db.Create(&SubscriptionOrder{TradeNo: shadow.TradeNo, UserId: user.Id, Status: common.TopUpStatusSuccess}).Error)
				status, err := GetSubsiteApplicationStatus(t.Context(), user.Id)
				require.NoError(t, err)
				assert.Equal(t, 500.0, status.TotalRecharged)
				assert.Equal(t, "cumulative_recharge", status.QualificationMode)
				assert.Zero(t, status.RequiredFeeQuota)
				assert.True(t, status.CanApply)
				app, err := SubmitSubsiteApplication(t.Context(), user.Id, strings.Repeat("枫", 120), "A branded model service", status.PolicyRevision, 0)
				require.NoError(t, err)
				assert.Equal(t, "approved", app.Status)
				assert.Zero(t, app.FeeQuota)
				site, err := GetSubsiteByOwner(user.Id)
				require.NoError(t, err)
				assert.Equal(t, SubsiteActive, site.Status)
				_, err = SubmitSubsiteApplication(t.Context(), user.Id, "Duplicate", "Duplicate", status.PolicyRevision, 0)
				assert.ErrorIs(t, err, ErrSubsiteConflict)
			})

			t.Run("paid approval suspension and close refund original fee once", func(t *testing.T) {
				db, admin, user := openingFixture(t, dialect)
				status, err := GetSubsiteApplicationStatus(t.Context(), user.Id)
				require.NoError(t, err)
				assert.Equal(t, openingQuota(t, 188), status.RequiredFeeQuota)
				app, err := SubmitSubsiteApplication(t.Context(), user.Id, "Paid site", "Service plan", status.PolicyRevision, status.RequiredFeeQuota)
				require.NoError(t, err)
				assert.Equal(t, "balance_fee", app.QualificationType)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 12), user.Quota)
				policy, err := GetSubsiteApplicationPolicy(t.Context())
				require.NoError(t, err)
				for _, amount := range []float64{-1, math.NaN(), math.Inf(1), math.MaxFloat64, 0.00000001} {
					invalid := policy
					invalid.BalanceFee = amount
					_, err := UpdateSubsiteApplicationPolicy(t.Context(), admin.Id, invalid)
					assert.ErrorIs(t, err, ErrSubsiteInvalid)
				}
				policy.BalanceFee = 50
				_, err = UpdateSubsiteApplicationPolicy(t.Context(), admin.Id, policy)
				require.NoError(t, err)
				site, err := GetSubsiteByOwner(user.Id)
				require.NoError(t, err)
				site, err = SetSubsiteLifecycle(t.Context(), site.ID, admin.Id, site.Revision, SubsiteSuspended, "Pause")
				require.NoError(t, err)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 12), user.Quota)
				site, err = SetSubsiteLifecycle(t.Context(), site.ID, admin.Id, site.Revision, SubsiteClosed, "Close")
				require.NoError(t, err)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 200), user.Quota)
				require.NoError(t, db.First(app, app.ID).Error)
				assert.NotNil(t, app.FeeRefundedAt)
				_, err = SetSubsiteLifecycle(t.Context(), site.ID, admin.Id, site.Revision, SubsiteClosed, "Repeat")
				assert.ErrorIs(t, err, ErrSubsiteConflict)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 200), user.Quota)
			})

			t.Run("manual review refunds rejection and allows a new fee consent", func(t *testing.T) {
				db, admin, user := openingFixture(t, dialect)
				policy, err := GetSubsiteApplicationPolicy(t.Context())
				require.NoError(t, err)
				policy.AutoApprove = false
				policy, err = UpdateSubsiteApplicationPolicy(t.Context(), admin.Id, policy)
				require.NoError(t, err)
				app, err := SubmitSubsiteApplication(t.Context(), user.Id, "Pending", "Plan", policy.Revision, openingQuota(t, 188))
				require.NoError(t, err)
				assert.Equal(t, SubsitePending, app.Status)
				_, err = GetSubsiteByOwner(user.Id)
				assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
				_, err = ReviewSubsiteApplication(t.Context(), admin.Id, app.ID, false, "Revise plan")
				require.NoError(t, err)
				_, err = ReviewSubsiteApplication(t.Context(), admin.Id, app.ID, false, "Duplicate")
				assert.ErrorIs(t, err, ErrSubsiteConflict)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 200), user.Quota)
				policy.BalanceFee = 50
				policy, err = UpdateSubsiteApplicationPolicy(t.Context(), admin.Id, policy)
				require.NoError(t, err)
				app, err = SubmitSubsiteApplication(t.Context(), user.Id, "Revised", "New plan", policy.Revision, openingQuota(t, 50))
				require.NoError(t, err)
				assert.Nil(t, app.FeeRefundedAt)
				site, err := ReviewSubsiteApplication(t.Context(), admin.Id, app.ID, true, "Approved")
				require.NoError(t, err)
				_, err = SetSubsiteLifecycle(t.Context(), site.ID, admin.Id, site.Revision, SubsiteClosed, "Close")
				require.NoError(t, err)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 200), user.Quota)
			})

			t.Run("gate failures and stale consent leave balance and applications untouched", func(t *testing.T) {
				db, admin, user := openingFixture(t, dialect)
				policy, err := GetSubsiteApplicationPolicy(t.Context())
				require.NoError(t, err)
				for _, input := range []struct {
					name, reason string
					revision     int64
					fee          int
					want         error
				}{
					{"Site", "Plan", policy.Revision + 1, openingQuota(t, 188), ErrSubsiteApplyConsent},
					{"Site", "Plan", policy.Revision, 0, ErrSubsiteApplyConsent},
					{"", "Plan", policy.Revision, openingQuota(t, 188), ErrSubsiteInvalid},
					{strings.Repeat("枫", 121), "Plan", policy.Revision, openingQuota(t, 188), ErrSubsiteInvalid},
					{"Site", strings.Repeat("枫", 1001), policy.Revision, openingQuota(t, 188), ErrSubsiteInvalid},
				} {
					_, err := SubmitSubsiteApplication(t.Context(), user.Id, input.name, input.reason, input.revision, input.fee)
					assert.ErrorIs(t, err, input.want)
				}
				for _, change := range []map[string]any{{"subsite_id": 9}, {"status": common.UserStatusDisabled}, {"role": common.RoleAdminUser}} {
					require.NoError(t, db.Model(&user).Updates(change).Error)
					_, err := SubmitSubsiteApplication(t.Context(), user.Id, "Site", "Plan", policy.Revision, openingQuota(t, 188))
					assert.ErrorIs(t, err, ErrSubsiteForbidden)
					require.NoError(t, db.Model(&user).Updates(map[string]any{"subsite_id": 0, "status": common.UserStatusEnabled, "role": common.RoleCommonUser}).Error)
				}
				require.NoError(t, db.Model(&user).Update("quota", openingQuota(t, 187)).Error)
				status, err := GetSubsiteApplicationStatus(t.Context(), user.Id)
				require.NoError(t, err)
				assert.False(t, status.CanApply)
				assert.Equal(t, "insufficient_balance", status.BlockReason)
				_, err = SubmitSubsiteApplication(t.Context(), user.Id, "Site", "Plan", policy.Revision, openingQuota(t, 188))
				assert.ErrorIs(t, err, ErrSubsiteApplyBalance)
				policy.SelfApplyEnabled = false
				policy, err = UpdateSubsiteApplicationPolicy(t.Context(), admin.Id, policy)
				require.NoError(t, err)
				_, err = SubmitSubsiteApplication(t.Context(), user.Id, "Site", "Plan", policy.Revision, openingQuota(t, 188))
				assert.ErrorIs(t, err, ErrSubsiteApplyDisabled)
				_, err = UpdateSubsiteApplicationPolicy(t.Context(), admin.Id, SubsiteApplicationPolicy{Revision: policy.Revision - 1})
				assert.ErrorIs(t, err, ErrSubsiteConflict)
				_, err = UpdateSubsiteApplicationPolicy(t.Context(), user.Id, policy)
				assert.ErrorIs(t, err, ErrSubsiteForbidden)
				var count int64
				require.NoError(t, db.Model(&SubsiteApplication{}).Count(&count).Error)
				assert.Zero(t, count)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 187), user.Quota)
			})

			t.Run("audit failure rolls back charge and automatic opening", func(t *testing.T) {
				db, _, user := openingFixture(t, dialect)
				policy, err := GetSubsiteApplicationPolicy(t.Context())
				require.NoError(t, err)
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register("opening:audit_failure", func(tx *gorm.DB) {
					if tx.Statement.Table == "subsite_audit_logs" {
						tx.AddError(errors.New("audit fixture failure"))
					}
				}))
				_, err = SubmitSubsiteApplication(t.Context(), user.Id, "Site", "Plan", policy.Revision, openingQuota(t, 188))
				require.Error(t, err)
				require.NoError(t, db.Callback().Create().Remove("opening:audit_failure"))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 200), user.Quota)
				for _, entity := range []any{&SubsiteApplication{}, &Subsite{}} {
					var count int64
					require.NoError(t, db.Model(entity).Count(&count).Error)
					assert.Zero(t, count)
				}
			})

			for _, ownerState := range []string{"soft-deleted", "missing", "wallet-full"} {
				for _, closeSite := range []bool{true, false} {
					t.Run(fmt.Sprintf("owner=%s close=%v preserves pending refund without blocking revocation", ownerState, closeSite), func(t *testing.T) {
						db, admin, user := openingFixture(t, dialect)
						policy, err := GetSubsiteApplicationPolicy(t.Context())
						require.NoError(t, err)
						policy.AutoApprove = closeSite
						policy, err = UpdateSubsiteApplicationPolicy(t.Context(), admin.Id, policy)
						require.NoError(t, err)
						app, err := SubmitSubsiteApplication(t.Context(), user.Id, "Site", "Plan", policy.Revision, openingQuota(t, 188))
						require.NoError(t, err)
						switch ownerState {
						case "soft-deleted":
							require.NoError(t, db.Delete(&user).Error)
						case "missing":
							require.NoError(t, db.Unscoped().Delete(&user).Error)
						case "wallet-full":
							require.NoError(t, db.Model(&user).Update("quota", common.MaxWalletQuota).Error)
						}
						if closeSite {
							site, err := GetSubsiteByOwner(user.Id)
							require.NoError(t, err)
							domain := SubsiteDomain{SubsiteID: site.ID, Domain: "opening.example", Status: SubsiteActive}
							require.NoError(t, db.Create(&domain).Error)
							site, err = SetSubsiteLifecycle(t.Context(), site.ID, admin.Id, site.Revision, SubsiteClosed, "Close")
							require.NoError(t, err)
							assert.Equal(t, SubsiteClosed, site.Status)
							require.NoError(t, db.First(&domain, domain.ID).Error)
							assert.Equal(t, "disabled", domain.Status)
							_, err = SetSubsiteLifecycle(t.Context(), site.ID, admin.Id, site.Revision, SubsiteClosed, "Repeat")
							assert.ErrorIs(t, err, ErrSubsiteConflict)
						} else {
							_, err = ReviewSubsiteApplication(t.Context(), admin.Id, app.ID, false, "Reject")
							require.NoError(t, err)
							_, err = ReviewSubsiteApplication(t.Context(), admin.Id, app.ID, false, "Repeat")
							assert.ErrorIs(t, err, ErrSubsiteConflict)
							if ownerState != "missing" {
								require.NoError(t, db.Unscoped().Model(&user).Update("deleted_at", nil).Error)
								status, err := GetSubsiteApplicationStatus(t.Context(), user.Id)
								require.NoError(t, err)
								assert.False(t, status.CanApply)
								_, err = SubmitSubsiteApplication(t.Context(), user.Id, "New site", "New plan", policy.Revision, openingQuota(t, 188))
								assert.ErrorIs(t, err, ErrSubsiteConflict)
							}
						}
						require.NoError(t, db.First(app, app.ID).Error)
						assert.Equal(t, openingQuota(t, 188), app.FeeQuota)
						assert.Nil(t, app.FeeRefundedAt)
						var auditCount int64
						require.NoError(t, db.Model(&SubsiteAuditLog{}).Where("action = ? AND target_id = ?", "subsite.application.fee_refund_pending", fmt.Sprint(app.ID)).Count(&auditCount).Error)
						assert.EqualValues(t, 1, auditCount)
						if ownerState != "missing" {
							require.NoError(t, db.Unscoped().First(&user, user.Id).Error)
							want := openingQuota(t, 12)
							if ownerState == "wallet-full" {
								want = common.MaxWalletQuota
							}
							assert.Equal(t, want, user.Quota)
						}
					})
				}
			}

			t.Run("refund audit failure rolls back close and wallet", func(t *testing.T) {
				db, admin, user := openingFixture(t, dialect)
				policy, err := GetSubsiteApplicationPolicy(t.Context())
				require.NoError(t, err)
				app, err := SubmitSubsiteApplication(t.Context(), user.Id, "Site", "Plan", policy.Revision, openingQuota(t, 188))
				require.NoError(t, err)
				site, err := GetSubsiteByOwner(user.Id)
				require.NoError(t, err)
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register("opening:refund_audit_failure", func(tx *gorm.DB) {
					if tx.Statement.Table == "subsite_audit_logs" {
						tx.AddError(errors.New("refund audit fixture failure"))
					}
				}))
				_, err = SetSubsiteLifecycle(t.Context(), site.ID, admin.Id, site.Revision, SubsiteClosed, "Close")
				require.ErrorContains(t, err, "refund audit fixture failure")
				require.NoError(t, db.Callback().Create().Remove("opening:refund_audit_failure"))
				require.NoError(t, db.First(app, app.ID).Error)
				assert.Nil(t, app.FeeRefundedAt)
				require.NoError(t, db.First(site, site.ID).Error)
				assert.Equal(t, SubsiteActive, site.Status)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, openingQuota(t, 12), user.Quota)
			})
		})
	}
}

type legacyOpeningApplication struct {
	ID         int
	UserID     int    `gorm:"uniqueIndex;not null"`
	SiteName   string `gorm:"type:varchar(80)"`
	Reason     string `gorm:"type:text"`
	Status     string `gorm:"type:varchar(20);index"`
	ReviewNote string `gorm:"type:text"`
	CreatedAt  time.Time
}

func (legacyOpeningApplication) TableName() string { return "subsite_applications" }

type legacyOpeningSubsite struct {
	ID          int
	OwnerUserID int    `gorm:"uniqueIndex;not null"`
	SiteName    string `gorm:"type:varchar(80);not null"`
	Status      string `gorm:"type:varchar(20);index;not null"`
	Revision    int64  `gorm:"not null"`
}

func (legacyOpeningSubsite) TableName() string { return "subsites" }

func TestSubsiteApplicationOpeningMigrationDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			for _, legacy := range []bool{false, true} {
				t.Run(fmt.Sprint("legacy=", legacy), func(t *testing.T) {
					db := subsiteIdentityDatabase(t, dialect)
					if legacy {
						require.NoError(t, db.AutoMigrate(&legacyOpeningApplication{}))
						require.NoError(t, db.Create(&legacyOpeningApplication{UserID: 42, SiteName: "Existing site", Reason: "Existing plan", Status: SubsitePending, ReviewNote: "Preserve review"}).Error)
						require.NoError(t, db.AutoMigrate(&legacyOpeningSubsite{}))
						require.NoError(t, db.Create(&legacyOpeningSubsite{OwnerUserID: 42, SiteName: "Existing site", Status: SubsiteActive, Revision: 7}).Error)
					}
					for range 2 {
						require.NoError(t, db.AutoMigrate(SubsiteMigrationModels()...))
					}
					if legacy {
						var row SubsiteApplication
						require.NoError(t, db.Where("user_id = ?", 42).First(&row).Error)
						assert.Equal(t, "Existing site", row.SiteName)
						assert.Equal(t, "Preserve review", row.ReviewNote)
						assert.Zero(t, row.FeeQuota)
						assert.Nil(t, row.FeeRefundedAt)
						var site Subsite
						require.NoError(t, db.Where("owner_user_id = ?", 42).First(&site).Error)
						assert.Equal(t, "Existing site", site.SiteName)
						assert.EqualValues(t, 7, site.Revision)
					}
					require.NoError(t, db.Create(&SubsiteApplication{UserID: 43, SiteName: strings.Repeat("枫", 120), Status: SubsitePending}).Error)
					require.NoError(t, db.Create(&Subsite{OwnerUserID: 43, SiteName: strings.Repeat("枫", 120), Status: SubsiteActive, Revision: 1}).Error)
					assert.Error(t, db.Create(&SubsiteApplication{UserID: 43, SiteName: "Duplicate", Status: SubsitePending}).Error)
				})
			}
		})
	}
}
