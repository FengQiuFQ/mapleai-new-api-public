package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func tokenAdmissionFixture(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(":memory:")
	case "mysql":
		if os.Getenv("TEST_MYSQL_DSN") == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
	case "postgres":
		if os.Getenv("TEST_POSTGRES_DSN") == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		driver = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
	}
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "key_admission_contract_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	if dialect != "sqlite" {
		sqlDB.SetMaxOpenConns(8)
	}
	previous := DB
	previousType := common.MainDatabaseType()
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	DB = db
	t.Cleanup(func() { DB = previous; common.SetMainDatabaseType(previousType); require.NoError(t, sqlDB.Close()) })
	entities := append([]any{&Token{}, &TokenSecret{}}, TokenAdmissionMigrationModels()...)
	for _, entity := range entities {
		require.False(t, db.Migrator().HasTable(entity), "disposable empty table required")
		require.NoError(t, db.AutoMigrate(entity))
		t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(entity)) })
	}
	return db
}

func TestTokenAdmissionPolicy(t *testing.T) {
	policy := TokenAdmissionPolicy{IPBlacklist: "192.0.2.1, 2001:db8::/32\n192.0.2.1"}
	require.NoError(t, NormalizeTokenAdmissionPolicy(&policy))
	require.Equal(t, "192.0.2.1\n2001:db8::/32", policy.IPBlacklist)
	require.ErrorIs(t, policy.CheckClientIP("::ffff:192.0.2.1"), ErrTokenAdmissionIP)
	require.ErrorIs(t, policy.CheckClientIP("2001:db8::1234"), ErrTokenAdmissionIP)
	require.NoError(t, policy.CheckClientIP("198.51.100.1"))
	for _, invalid := range []TokenAdmissionPolicy{{ConcurrencyLimit: -1}, {QueueMaxWaiting: 1, QueueTimeoutSeconds: 2}, {ConcurrencyLimit: 1, QueueMaxWaiting: 1}, {IPBlacklist: "example.com"}, {IPBlacklist: "2001:db8::1%eth0"}, {Quota5h: -1}} {
		require.ErrorIs(t, NormalizeTokenAdmissionPolicy(&invalid), ErrTokenAdmissionPolicy)
	}
}

func TestTokenAdmissionDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := tokenAdmissionFixture(t, dialect)
			newToken := func(policy TokenAdmissionPolicy) *Token {
				token := &Token{UserId: 1, Key: fmt.Sprintf("fixture-admission-%d", time.Now().UnixNano()), Name: "fixture", Status: common.TokenStatusEnabled, UnlimitedQuota: true, ExpiredTime: -1, CredentialVersion: 1, Admission: policy}
				require.NoError(t, db.Create(token).Error)
				return token
			}
			t.Run("reservation maintenance lease joins final abort before drain", func(t *testing.T) {
				token := newToken(TokenAdmissionPolicy{ConcurrencyLimit: 1})
				parent, releaseParent, err := common.EnterMaintenanceOperation(context.Background())
				require.NoError(t, err)
				defer releaseParent()
				reservation, err := AcquireTokenAdmission(parent, token, nil)
				require.NoError(t, err)
				defer reservation.Release()
				releaseParent()

				aborting, proceed := make(chan struct{}), make(chan struct{})
				var once sync.Once
				unblock := func() { once.Do(func() { close(proceed) }) }
				defer unblock()
				callback := "test:block_token_admission_abort"
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
					if lease, ok := tx.Statement.Dest.(*TokenAdmissionLease); ok && lease.TokenID == token.Id && lease.State == "aborted" {
						close(aborting)
						<-proceed
					}
				}))
				defer db.Callback().Create().Remove(callback)
				drainCtx, cancelDrain := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancelDrain()
				drained := make(chan error, 1)
				go func() {
					_, finish, err := common.BeginMaintenance(drainCtx)
					if err == nil {
						finish(true)
					}
					drained <- err
				}()
				require.Eventually(t, common.MaintenanceActive, time.Second, time.Millisecond)
				_, err = AcquireTokenAdmission(context.Background(), token, nil)
				require.ErrorIs(t, err, common.ErrMaintenanceActive)
				released := make(chan struct{})
				go func() { reservation.Release(); close(released) }()
				select {
				case <-aborting:
				case <-time.After(time.Second):
					t.Fatal("release did not reach its final database write")
				}
				select {
				case <-released:
					t.Fatal("release returned before its worker's final database write")
				case <-drained:
					t.Fatal("maintenance drained before the reservation worker finished")
				default:
				}
				unblock()
				select {
				case <-released:
				case <-time.After(3 * time.Second):
					t.Fatal("reservation did not join its worker")
				}
				require.NoError(t, <-drained)
				var lease TokenAdmissionLease
				require.NoError(t, db.Where("token_id = ?", token.Id).First(&lease).Error)
				require.Equal(t, "aborted", lease.State)
			})
			t.Run("bounded concurrency and cancelled waiter retains no slot", func(t *testing.T) {
				token := newToken(TokenAdmissionPolicy{ConcurrencyLimit: 1, QueueMaxWaiting: 1, QueueTimeoutSeconds: 1})
				first, err := AcquireTokenAdmission(context.Background(), token, nil)
				require.NoError(t, err)
				defer first.Release()
				waitCtx, cancel := context.WithCancel(context.Background())
				result := make(chan error, 1)
				go func() { _, err := AcquireTokenAdmission(waitCtx, token, nil); result <- err }()
				require.Eventually(t, func() bool {
					var n int64
					db.Model(&TokenAdmissionLease{}).Where("token_id = ? AND state = ?", token.Id, "waiting").Count(&n)
					return n == 1
				}, time.Second, 10*time.Millisecond)
				_, err = AcquireTokenAdmission(context.Background(), token, nil)
				require.ErrorIs(t, err, ErrTokenAdmissionQueueFull)
				cancel()
				require.ErrorIs(t, <-result, context.Canceled)
				first.Release()
				first.Release()
				next, err := AcquireTokenAdmission(context.Background(), token, nil)
				require.NoError(t, err)
				next.Release()
			})
			t.Run("queue wakes in order and timeout abandons exact attempt", func(t *testing.T) {
				token := newToken(TokenAdmissionPolicy{ConcurrencyLimit: 1, QueueMaxWaiting: 2, QueueTimeoutSeconds: 1})
				first, err := AcquireTokenAdmission(context.Background(), token, nil)
				require.NoError(t, err)
				result := make(chan *TokenAdmissionReservation, 1)
				failures := make(chan error, 1)
				go func() {
					reservation, err := AcquireTokenAdmission(context.Background(), token, nil)
					if err != nil {
						failures <- err
						return
					}
					result <- reservation
				}()
				require.Eventually(t, func() bool {
					var n int64
					db.Model(&TokenAdmissionLease{}).Where("token_id = ? AND state = ?", token.Id, "waiting").Count(&n)
					return n == 1
				}, time.Second, 10*time.Millisecond)
				first.Release()
				select {
				case next := <-result:
					_, err := AcquireTokenAdmission(context.Background(), token, nil)
					require.ErrorIs(t, err, ErrTokenAdmissionTimeout)
					next.Release()
				case err := <-failures:
					t.Fatal(err)
				case <-time.After(2 * time.Second):
					t.Fatal("queue did not wake")
				}
				tokenAdmissionAbort(token.Id, "fixture-unknown-enter")
				acquired, err := tokenAdmissionAdvance(context.Background(), token, "fixture-unknown-enter", false)
				require.Error(t, err)
				require.False(t, acquired)
			})

			t.Run("parent cancellation holds slot through handler drain", func(t *testing.T) {
				token := newToken(TokenAdmissionPolicy{ConcurrencyLimit: 1})
				ctx, cancel := context.WithCancel(context.Background())
				first, err := AcquireTokenAdmission(ctx, token, nil)
				require.NoError(t, err)
				cancel()
				_, err = AcquireTokenAdmission(context.Background(), token, nil)
				require.ErrorIs(t, err, ErrTokenAdmissionBusy)
				first.Release()
				next, err := AcquireTokenAdmission(context.Background(), token, nil)
				require.NoError(t, err)
				next.Release()
			})
			t.Run("waiting rotation or scope changes stop admission", func(t *testing.T) {
				token := newToken(TokenAdmissionPolicy{ConcurrencyLimit: 1, QueueMaxWaiting: 1, QueueTimeoutSeconds: 1})
				first, err := AcquireTokenAdmission(context.Background(), token, nil)
				require.NoError(t, err)
				defer first.Release()
				result := make(chan error, 1)
				go func() { _, err := AcquireTokenAdmission(context.Background(), token, nil); result <- err }()
				require.Eventually(t, func() bool {
					var n int64
					db.Model(&TokenAdmissionLease{}).Where("token_id = ? AND state = ?", token.Id, "waiting").Count(&n)
					return n == 1
				}, time.Second, 10*time.Millisecond)
				require.NoError(t, db.Model(&Token{}).Where("id = ?", token.Id).Update("credential_version", 2).Error)
				require.ErrorIs(t, <-result, ErrTokenAdmissionChanged)
			})
			t.Run("rolling request counts are atomic and not process local", func(t *testing.T) {
				token := newToken(TokenAdmissionPolicy{RequestsPerMinute: 1})
				var wg sync.WaitGroup
				errs := make(chan error, 6)
				for range 6 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						reservation, err := AcquireTokenAdmission(context.Background(), token, nil)
						if reservation != nil {
							reservation.Release()
						}
						errs <- err
					}()
				}
				wg.Wait()
				close(errs)
				accepted := 0
				for err := range errs {
					if err == nil {
						accepted++
					} else {
						require.ErrorIs(t, err, ErrTokenAdmissionRate)
					}
				}
				require.Equal(t, 1, accepted)
				require.NoError(t, db.Model(&TokenAdmissionRequest{}).Where("token_id = ?", token.Id).Update("created_at", time.Now().Add(-time.Minute-time.Second).UnixMilli()).Error)
				reservation, err := AcquireTokenAdmission(context.Background(), token, nil)
				require.NoError(t, err)
				reservation.Release()
			})
			t.Run("settled receipts roll back dedupe and refund", func(t *testing.T) {
				token := newToken(TokenAdmissionPolicy{Quota5h: 100})
				rollback := errors.New("fixture rollback")
				err := db.Transaction(func(tx *gorm.DB) error {
					require.NoError(t, RecordTokenAdmissionCharge(tx, token.Id, 100, "rolledback"))
					return rollback
				})
				require.ErrorIs(t, err, rollback)
				reservation, err := AcquireTokenAdmission(context.Background(), token, nil)
				require.NoError(t, err)
				reservation.Release()
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return RecordTokenAdmissionCharge(tx, token.Id, 100, "settled") }))
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return RecordTokenAdmissionCharge(tx, token.Id, 100, "settled") }))
				_, err = AcquireTokenAdmission(context.Background(), token, nil)
				require.ErrorIs(t, err, ErrTokenAdmissionQuota)
				require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error { return RecordTokenAdmissionCharge(tx, token.Id, 99, "settled") }), ErrTokenAdmissionChanged)
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return RecordTokenAdmissionCharge(tx, token.Id, -20, "refund") }))
				reservation, err = AcquireTokenAdmission(context.Background(), token, nil)
				require.NoError(t, err)
				reservation.Release()
				var count int64
				require.NoError(t, db.Model(&TokenAdmissionCharge{}).Where("token_id = ?", token.Id).Count(&count).Error)
				require.EqualValues(t, 2, count)
			})
			t.Run("datacenter classification is opt in append only and scoped", func(t *testing.T) {
				token := newToken(TokenAdmissionPolicy{AutoBlockDatacenterIPs: true, IPBlacklist: "192.0.2.7"})
				require.NoError(t, RecordTokenAdmissionIP(context.Background(), token.Id, "198.51.100.2"))
				classifier := func(ctx context.Context, ips []string) map[string]bool {
					return map[string]bool{"198.51.100.2": true, "203.0.113.99": true}
				}
				added, checked, err := AppendTokenDatacenterIPs(context.Background(), token.Id, classifier)
				require.NoError(t, err)
				require.Equal(t, 1, checked)
				require.Equal(t, []string{"198.51.100.2"}, added)
				var current Token
				require.NoError(t, db.First(&current, token.Id).Error)
				require.Equal(t, "192.0.2.7\n198.51.100.2", current.Admission.IPBlacklist)
				require.NoError(t, db.Model(&current).Update("admission_auto_block_datacenter_ips", false).Error)
				added, checked, err = AppendTokenDatacenterIPs(context.Background(), token.Id, classifier)
				require.NoError(t, err)
				require.Empty(t, added)
				require.Zero(t, checked)
			})
		})
	}
}
