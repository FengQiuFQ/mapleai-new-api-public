package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type subsiteWorkerResolver struct{ token string }

func (r subsiteWorkerResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if strings.Contains(name, "dns-fail") {
		return nil, errors.New("DNS unavailable")
	}
	return []string{r.token}, nil
}
func (subsiteWorkerResolver) LookupCNAME(_ context.Context, name string) (string, error) {
	if strings.Contains(name, "cname-fail") {
		return "wrong.example.com.", nil
	}
	return "ingress.example.com.", nil
}
func (subsiteWorkerResolver) LookupIPAddr(_ context.Context, name string) ([]net.IPAddr, error) {
	ip := "1.1.1.1"
	if strings.Contains(name, "cname-fail") {
		ip = "8.8.8.8"
	}
	return []net.IPAddr{{IP: net.ParseIP(ip)}}, nil
}

func TestSubsiteDomainRecheckDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "recheck.db"))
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
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousDB, previousType := model.DB, common.MainDatabaseType()
			model.DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			t.Cleanup(func() {
				model.DB = previousDB
				common.SetMainDatabaseType(previousType)
				assert.NoError(t, sqlDB.Close())
			})
			require.NoError(t, db.AutoMigrate(&model.Subsite{}, &model.SubsiteDomain{}, &model.SystemTask{}, &model.SystemTaskLock{}))
			prefix := fmt.Sprintf("recheck-%d", time.Now().UnixNano())
			site := model.Subsite{OwnerUserID: int(time.Now().UnixNano() % 2000000000), Status: model.SubsiteActive, SiteName: prefix}
			require.NoError(t, db.Create(&site).Error)
			suspended := model.Subsite{OwnerUserID: site.OwnerUserID + 1, Status: model.SubsiteSuspended, SiteName: prefix + "-suspended"}
			require.NoError(t, db.Create(&suspended).Error)
			t.Cleanup(func() {
				assert.NoError(t, db.Where("subsite_id IN ?", []int{site.ID, suspended.ID}).Delete(&model.SubsiteDomain{}).Error)
				assert.NoError(t, db.Where("id IN ?", []int{site.ID, suspended.ID}).Delete(&model.Subsite{}).Error)
			})
			token := strings.Repeat("a", 64)
			newDomain := func(name, status string, siteID int) model.SubsiteDomain {
				now := time.Now().UTC().Truncate(time.Microsecond)
				row := model.SubsiteDomain{SubsiteID: siteID, Domain: name + "." + prefix + ".example.com", VerifyToken: token, Status: status, DNSVerifiedAt: &now, CNAMEVerifiedAt: &now, CertStatus: "valid", CertCheckedAt: &now}
				require.NoError(t, db.Create(&row).Error)
				// Read back the database timestamp precision before CAS.
				require.NoError(t, db.First(&row, row.ID).Error)
				return row
			}
			good := newDomain("good", model.SubsiteActive, site.ID)
			dnsFail := newDomain("dns-fail", model.SubsiteActive, site.ID)
			cnameFail := newDomain("cname-fail", model.SubsiteActive, site.ID)
			httpsFail := newDomain("https-fail", model.SubsiteActive, site.ID)
			_ = newDomain("excluded-site", model.SubsiteActive, suspended.ID)
			_ = newDomain("excluded-disabled", "disabled", site.ID)
			checker := subsiteDomainRechecker{resolver: subsiteWorkerResolver{token}, https: func(_ context.Context, _ SubsiteDNSResolver, domain string) error {
				if strings.Contains(domain, "https-fail") {
					return errors.New("certificate expired")
				}
				return nil
			}}
			result, err := recheckActiveSubsiteDomains(context.Background(), "ingress.example.com", checker, nil)
			require.NoError(t, err)
			assert.Equal(t, subsiteDomainRecheckResult{Checked: 4, Invalidated: 3}, result)
			readDomain := func(id int) model.SubsiteDomain {
				var row model.SubsiteDomain
				require.NoError(t, db.First(&row, id).Error)
				return row
			}
			stored := readDomain(good.ID)
			assert.Equal(t, good.UpdatedAt, stored.UpdatedAt)
			assert.Equal(t, good.DNSVerifiedAt, stored.DNSVerifiedAt)
			stored = readDomain(dnsFail.ID)
			assert.Equal(t, model.SubsitePending, stored.Status)
			assert.Nil(t, stored.DNSVerifiedAt)
			assert.NotNil(t, stored.CNAMEVerifiedAt)
			stored = readDomain(cnameFail.ID)
			assert.Nil(t, stored.CNAMEVerifiedAt)
			assert.NotNil(t, stored.DNSVerifiedAt)
			stored = readDomain(httpsFail.ID)
			assert.Equal(t, "invalid", stored.CertStatus)

			t.Run("old_proof_never_overwrites_new_verification_or_manual_disable", func(t *testing.T) {
				proof := newDomain("stale", model.SubsiteActive, site.ID)
				newChecked := proof.CertCheckedAt.Add(time.Minute)
				require.NoError(t, db.Model(&model.SubsiteDomain{}).Where("id = ?", proof.ID).Update("cert_checked_at", newChecked).Error)
				changed, err := model.InvalidateSubsiteDomainProofIfCurrent(context.Background(), proof, "https")
				require.NoError(t, err)
				assert.False(t, changed)
				require.NoError(t, db.First(&proof, proof.ID).Error)
				require.NoError(t, db.Model(&model.SubsiteDomain{}).Where("id = ?", proof.ID).Update("status", "disabled").Error)
				changed, err = model.InvalidateSubsiteDomainProofIfCurrent(context.Background(), proof, "dns")
				require.NoError(t, err)
				assert.False(t, changed)
			})

			t.Run("lease_cancellation_does_not_invalidate_a_proof", func(t *testing.T) {
				proof := newDomain("cancel", model.SubsiteActive, site.ID)
				ctx, cancel := context.WithCancel(context.Background())
				cancelChecker := subsiteDomainRechecker{resolver: subsiteWorkerResolver{token}, https: func(context.Context, SubsiteDNSResolver, string) error {
					cancel()
					return context.Canceled
				}}
				changed, err := cancelChecker.recheck(ctx, proof, "ingress.example.com")
				require.ErrorIs(t, err, context.Canceled)
				assert.False(t, changed)
				stored = readDomain(proof.ID)
				assert.Equal(t, model.SubsiteActive, stored.Status)
			})

			t.Run("bounded_parallelism_and_lifecycle", func(t *testing.T) {
				for i := range 7 {
					newDomain(fmt.Sprintf("parallel-%d", i), model.SubsiteActive, site.ID)
				}
				var active, maxActive atomic.Int32
				parallel := subsiteDomainRechecker{resolver: subsiteWorkerResolver{token}, https: func(context.Context, SubsiteDNSResolver, string) error {
					now := active.Add(1)
					for old := maxActive.Load(); now > old && !maxActive.CompareAndSwap(old, now); old = maxActive.Load() {
					}
					time.Sleep(5 * time.Millisecond)
					active.Add(-1)
					return nil
				}}
				result, err := recheckActiveSubsiteDomains(context.Background(), "ingress.example.com", parallel, nil)
				require.NoError(t, err)
				assert.GreaterOrEqual(t, result.Checked, 8)
				assert.LessOrEqual(t, maxActive.Load(), int32(4))
				assert.Greater(t, maxActive.Load(), int32(1))
				handler := subsiteDomainRecheckHandler{}
				assert.Equal(t, 15*time.Minute, handler.Interval())
				t.Setenv("SUBSITE_CNAME_TARGET", "")
				assert.False(t, handler.Enabled())
				task, err := model.CreateSystemTask(handler.Type(), nil, nil)
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Where("task_id = ?", task.TaskID).Delete(&model.SystemTask{}).Error })
				claimed, ok, err := model.ClaimSystemTask(task.ID, handler.Type(), "worker-test", common.GetTimestamp()+60)
				require.NoError(t, err)
				require.True(t, ok)
				handler.Run(context.Background(), claimed, "worker-test")
				require.NoError(t, db.First(task, task.ID).Error)
				assert.Equal(t, model.SystemTaskStatusFailed, task.Status)
			})
		})
	}
}
