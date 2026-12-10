package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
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
	"gorm.io/gorm/clause"
)

type subsiteWorkerResolver struct{ token string }

func (r subsiteWorkerResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if strings.Contains(name, "dns-fail") {
		return nil, errors.New("DNS unavailable")
	}
	return []string{r.token}, nil
}

func subsiteFulfillmentDatabase(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(filepath.Join(t.TempDir(), "fulfillment.db"))
	case "mysql":
		if os.Getenv("TEST_MYSQL_DSN") == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
	case "postgres":
		if os.Getenv("TEST_POSTGRES_DSN") == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		driver = postgres.New(postgres.Config{DSN: os.Getenv("TEST_POSTGRES_DSN"), PreferSimpleProtocol: true})
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, connection.Close()) })
	name := fmt.Sprintf("fulfillment_%d", time.Now().UnixNano())
	if dialect == "mysql" {
		require.NoError(t, db.Exec("CREATE DATABASE ?", clause.Table{Name: name}).Error)
		require.NoError(t, db.Exec("USE ?", clause.Table{Name: name}).Error)
		t.Cleanup(func() { assert.NoError(t, db.Exec("DROP DATABASE ?", clause.Table{Name: name}).Error) })
	} else if dialect == "postgres" {
		require.NoError(t, db.Exec("CREATE SCHEMA ?", clause.Table{Name: name}).Error)
		require.NoError(t, db.Exec("SET search_path TO ?", clause.Table{Name: name}).Error)
		t.Cleanup(func() { assert.NoError(t, db.Exec("DROP SCHEMA ? CASCADE", clause.Table{Name: name}).Error) })
	}
	query := "SELECT VERSION()"
	if dialect == "sqlite" {
		query = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(query).Scan(&version).Error)
	t.Logf("database: %s %s", dialect, version)
	previousDB, previousType := model.DB, common.MainDatabaseType()
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	t.Cleanup(func() { model.DB = previousDB; common.SetMainDatabaseType(previousType) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Option{}, &model.TopUp{}, &model.SubscriptionOrder{}))
	for range 2 {
		require.NoError(t, db.AutoMigrate(model.SubsiteMigrationModels()...))
	}
	return db
}

func TestSubsiteApplicationOpeningFulfillmentWorkerDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteFulfillmentDatabase(t, dialect)
			admin := model.User{Username: "fulfillment-admin", AffCode: "fulfillment-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled}
			owner := model.User{Username: "fulfillment-owner", AffCode: "fulfillment-owner", Email: "owner@example.com", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: common.QuotaFromFloat(200 * common.QuotaPerUnit)}
			require.NoError(t, db.Create(&admin).Error)
			require.NoError(t, db.Create(&owner).Error)
			require.NoError(t, db.Create(&model.SubsiteDistribution{Route: "resale", Enabled: true, MinRateMultiplier: 1}).Error)
			policy, err := model.GetSubsiteApplicationPolicy(t.Context())
			require.NoError(t, err)
			app, err := model.SubmitSubsiteApplication(t.Context(), owner.Id, "Managed site", "Plan", policy.Revision, common.QuotaFromFloat(188*common.QuotaPerUnit))
			require.NoError(t, err)
			site, err := model.GetSubsiteByOwner(owner.Id)
			require.NoError(t, err)
			assert.Equal(t, site.ID, app.SubsiteID)
			var domain model.SubsiteDomain
			require.NoError(t, db.Where("subsite_id = ?", site.ID).First(&domain).Error)
			dnsFails, originFails, mailFails := true, true, true
			dnsCalls, mailCalls := 0, 0
			runner := subsiteFulfillmentRunner{target: "sites.mapleai.dev",
				ensureDNS: func(ctx context.Context, proof model.SubsiteDomain, target string) error {
					dnsCalls++
					assert.Equal(t, "sites.mapleai.dev", target)
					assert.Equal(t, domain.Domain, proof.Domain)
					var account model.User
					// A real read on the one-connection pool proves network work is
					// outside the application's database transaction.
					require.NoError(t, db.WithContext(ctx).First(&account, owner.Id).Error)
					if dnsFails {
						return errors.New("provider detail must stay private")
					}
					return nil
				},
				https: func(context.Context, SubsiteDNSResolver, string) error { return nil },
				readyHTTP: func(context.Context, SubsiteDNSResolver, string, int) error {
					if originFails {
						return errors.New("wrong tenant or challenged HTTP")
					}
					return nil
				},
				sendEmail: func(_ context.Context, gotSite model.Subsite, gotOwner model.User, publicURL string) error {
					mailCalls++
					assert.Equal(t, site.ID, gotSite.ID)
					assert.Equal(t, owner.Id, gotOwner.Id)
					assert.Equal(t, "https://"+domain.Domain, publicURL)
					if mailFails {
						return errors.Join(common.ErrEmailNotStarted, errors.New("temporary SMTP failure with private details"))
					}
					return nil
				},
			}
			read := func() *model.SubsiteFulfillment {
				view, err := model.GetSubsiteFulfillment(t.Context(), site.ID)
				require.NoError(t, err)
				require.NotNil(t, view)
				return view
			}
			retry := func(target string) {
				var current model.Subsite
				require.NoError(t, db.First(&current, site.ID).Error)
				require.NoError(t, model.RetrySubsiteFulfillment(t.Context(), site.ID, admin.Id, current.Revision, target))
			}
			require.NoError(t, runner.run(t.Context(), site.ID))
			view := read()
			assert.Equal(t, "failed", view.Status)
			assert.Equal(t, "Subsite DNS service is unavailable", view.LastError)
			assert.Empty(t, view.PublicURL)
			assert.Zero(t, mailCalls)
			dnsFails = false
			retry("domain")
			require.NoError(t, runner.run(t.Context(), site.ID))
			view = read()
			assert.Equal(t, "provisioning", view.Status)
			assert.Empty(t, view.PublicURL, "TLS alone must not publish the wrong tenant")
			assert.Zero(t, mailCalls)
			require.NoError(t, db.First(&domain, domain.ID).Error)
			assert.Equal(t, model.SubsitePending, domain.Status)
			originFails = false
			retry("domain")
			require.NoError(t, runner.run(t.Context(), site.ID))
			view = read()
			assert.Equal(t, "ready", view.Status)
			assert.Equal(t, "https://"+domain.Domain, view.PublicURL)
			assert.Equal(t, "failed", view.EmailStatus)
			assert.Equal(t, "Subsite email delivery failed", view.LastError)
			assert.Equal(t, 1, mailCalls)
			readyAt := view.ReadyAt
			mailFails = false
			retry("email")
			require.NoError(t, runner.run(t.Context(), site.ID))
			view = read()
			assert.Equal(t, "sent", view.EmailStatus)
			assert.Equal(t, readyAt, view.ReadyAt)
			assert.NotNil(t, view.EmailSentAt)
			assert.Equal(t, 2, mailCalls)
			completedDNSCalls := dnsCalls
			require.NoError(t, runner.run(t.Context(), site.ID))
			assert.Equal(t, 2, mailCalls)
			assert.Equal(t, completedDNSCalls, dnsCalls)
			require.NoError(t, db.First(site, site.ID).Error)
			assert.ErrorIs(t, model.RetrySubsiteFulfillment(t.Context(), site.ID, admin.Id, site.Revision, "email"), model.ErrSubsiteConflict)
			assert.ErrorIs(t, model.RetrySubsiteFulfillment(t.Context(), site.ID, owner.Id, site.Revision, "domain"), model.ErrSubsiteForbidden)
			var domainCount, jobCount int64
			require.NoError(t, db.Model(&model.SubsiteDomain{}).Where("subsite_id = ?", site.ID).Count(&domainCount).Error)
			require.NoError(t, db.Model(&model.SubsiteFulfillment{}).Where("subsite_id = ?", site.ID).Count(&jobCount).Error)
			assert.EqualValues(t, 1, domainCount)
			assert.EqualValues(t, 1, jobCount)
			require.NoError(t, db.First(&owner, owner.Id).Error)
			assert.Equal(t, common.QuotaFromFloat(12*common.QuotaPerUnit), owner.Quota)
			assert.ErrorIs(t, model.DeleteSubsiteDomain(t.Context(), site.ID, owner.Id, domain.ID), model.ErrSubsiteConflict)

			t.Run("managed recheck and stale lease fencing", func(t *testing.T) {
				require.NoError(t, db.First(&domain, domain.ID).Error)
				checker := subsiteDomainRechecker{managedDNS: func(context.Context, model.SubsiteDomain, string) error { return nil }, managedHTTPS: func(context.Context, SubsiteDNSResolver, string, int) error { return nil }}
				changed, err := checker.recheck(t.Context(), domain, "sites.mapleai.dev")
				require.NoError(t, err)
				assert.False(t, changed, "managed domains never use the external CNAME/IP proof")
				checker.managedDNS = func(context.Context, model.SubsiteDomain, string) error { return errSubsiteManagedDNSConflict }
				changed, err = checker.recheck(t.Context(), domain, "sites.mapleai.dev")
				require.NoError(t, err)
				assert.True(t, changed)
				assert.Empty(t, read().PublicURL)
				retry("domain")
				old, err := model.ClaimSubsiteFulfillment(t.Context(), site.ID, "old-lease", time.Now().UTC().Add(-3*time.Minute))
				require.NoError(t, err)
				current, err := model.ClaimSubsiteFulfillment(t.Context(), site.ID, "current-lease", time.Now().UTC())
				require.NoError(t, err)
				assert.ErrorIs(t, model.SaveManagedSubsiteDomainReady(t.Context(), *old, domain), model.ErrSubsiteConflict)
				assert.ErrorIs(t, model.UpdateSubsiteFulfillment(t.Context(), *old, map[string]any{"status": "ready"}), model.ErrSubsiteDomainUnverified)
				require.NoError(t, model.SaveManagedSubsiteDomainReady(t.Context(), *current, domain))
				require.NoError(t, model.UpdateSubsiteFulfillment(t.Context(), *current, map[string]any{"status": "ready", "lease_id": "", "lease_until": nil}))
			})

			t.Run("uncertain transport response requires explicit retry", func(t *testing.T) {
				require.NoError(t, db.Model(&model.SubsiteFulfillment{}).Where("subsite_id = ?", site.ID).Update("email_status", "pending").Error)
				sendEmail := runner.sendEmail
				runner.sendEmail = func(context.Context, model.Subsite, model.User, string) error {
					mailCalls++
					return errors.New("SMTP acceptance response was lost")
				}
				require.NoError(t, runner.run(t.Context(), site.ID))
				assert.Equal(t, "uncertain", read().EmailStatus)
				assert.Equal(t, "Subsite email delivery needs review", read().LastError)
				assert.Nil(t, read().NextAttemptAt)
				assert.Equal(t, 3, mailCalls)
				require.NoError(t, runner.run(t.Context(), site.ID))
				assert.Equal(t, 3, mailCalls, "an uncertain response must not trigger another delivery")
				runner.sendEmail = sendEmail
				retry("email")
				require.NoError(t, runner.run(t.Context(), site.ID))
				assert.Equal(t, "sent", read().EmailStatus)
				assert.Equal(t, 4, mailCalls)
			})

			t.Run("crashed SMTP acceptance requires explicit retry", func(t *testing.T) {
				past := time.Now().UTC().Add(-time.Minute)
				require.NoError(t, db.Model(&model.SubsiteFulfillment{}).Where("subsite_id = ?", site.ID).Updates(map[string]any{"email_status": "sending", "lease_id": "crashed", "lease_until": past}).Error)
				require.NoError(t, runner.run(t.Context(), site.ID))
				assert.Equal(t, "uncertain", read().EmailStatus)
				assert.Equal(t, "Subsite email delivery needs review", read().LastError)
				assert.Equal(t, 4, mailCalls)
				retry("email")
				require.NoError(t, runner.run(t.Context(), site.ID))
				assert.Equal(t, "sent", read().EmailStatus)
				assert.Equal(t, 5, mailCalls)
			})

			t.Run("shadow without token file skips cloned ready mail", func(t *testing.T) {
				require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
				require.NoError(t, db.Model(&model.SubsiteFulfillment{}).Where("subsite_id = ?", site.ID).Update("email_status", "pending").Error)
				var before, after model.SubsiteFulfillment
				require.NoError(t, db.First(&before, site.ID).Error)
				t.Setenv("SUBSITE_ENABLED", "true")
				t.Setenv("SUBSITE_EDGE_SECRET", "fixture-edge-secret")
				t.Setenv("SUBSITE_CNAME_TARGET", "sites.mapleai.dev")
				t.Setenv("SUBSITE_CLOUDFLARE_ZONE_ID", strings.Repeat("a", 32))
				t.Setenv("SUBSITE_CLOUDFLARE_API_TOKEN", "")
				t.Setenv("SUBSITE_CLOUDFLARE_API_TOKEN_FILE", filepath.Join(t.TempDir(), "absent-token"))
				handler := subsiteFulfillmentHandler{}
				assert.False(t, handler.Enabled())
				WakeSubsiteFulfillment()
				var tasks int64
				require.NoError(t, db.Model(&model.SystemTask{}).Count(&tasks).Error)
				assert.Zero(t, tasks)
				task, err := model.CreateSystemTask(handler.Type(), nil, nil)
				require.NoError(t, err)
				claimed, ok, err := model.ClaimSystemTask(task.ID, handler.Type(), "shadow-test", common.GetTimestamp()+60)
				require.NoError(t, err)
				require.True(t, ok)
				handler.Run(t.Context(), claimed, "shadow-test")
				require.NoError(t, db.First(task, task.ID).Error)
				assert.Equal(t, model.SystemTaskStatusSucceeded, task.Status)
				var result struct {
					Checked int    `json:"checked"`
					Skipped string `json:"skipped"`
				}
				require.NoError(t, common.Unmarshal([]byte(task.Result), &result))
				assert.Zero(t, result.Checked)
				assert.Equal(t, "provisioning_not_configured", result.Skipped)
				require.NoError(t, db.First(&after, site.ID).Error)
				assert.Equal(t, before, after, "the shadow must not claim or mutate a cloned email job")
			})
		})
	}
}

func TestSubsiteManagedDNSIdempotencyAndOwnership(t *testing.T) {
	t.Run("token file configuration", func(t *testing.T) {
		t.Setenv("SUBSITE_ENABLED", "true")
		t.Setenv("SUBSITE_EDGE_SECRET", "fixture-edge-secret")
		t.Setenv("SUBSITE_CNAME_TARGET", "sites.mapleai.dev")
		t.Setenv("SUBSITE_CLOUDFLARE_ZONE_ID", strings.Repeat("a", 32))
		t.Setenv("SUBSITE_CLOUDFLARE_API_TOKEN", "")
		file := filepath.Join(t.TempDir(), "dns-token")
		t.Setenv("SUBSITE_CLOUDFLARE_API_TOKEN_FILE", file)
		require.NoError(t, os.WriteFile(file, []byte("fixture-token\n"), 0o600))
		assert.True(t, (subsiteFulfillmentHandler{}).Enabled())
		t.Setenv("SUBSITE_CLOUDFLARE_API_TOKEN", "another-fixture-token")
		assert.False(t, (subsiteFulfillmentHandler{}).Enabled(), "ambiguous credential sources must fail closed")
		t.Setenv("SUBSITE_CLOUDFLARE_API_TOKEN", "")
		require.NoError(t, os.WriteFile(file, []byte(strings.Repeat("x", 8193)), 0o600))
		assert.False(t, (subsiteFulfillmentHandler{}).Enabled(), "token files are bounded")
	})
	for _, reserved := range []string{"s1.mapleai.dev", "sz.mapleai.dev", "s100.mapleai.dev"} {
		_, err := AddSubsiteDomain(t.Context(), 1, 2, reserved, true)
		assert.ErrorIs(t, err, ErrSubsiteDomainInvalid, "owners must not preempt a future managed reservation")
	}
	records := map[string][]subsiteCloudflareRecord{}
	created := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer fixture-token", r.Header.Get("Authorization"))
		assert.Equal(t, "/zones/fixture-zone/dns_records", r.URL.Path)
		var result any
		if r.Method == http.MethodPost {
			var record subsiteCloudflareRecord
			require.NoError(t, common.DecodeJson(r.Body, &record))
			records[record.Type+":"+record.Name] = []subsiteCloudflareRecord{record}
			created++
			result = record
		} else {
			result = records[r.URL.Query().Get("type")+":"+r.URL.Query().Get("name")]
		}
		raw, err := common.Marshal(map[string]any{"success": true, "result": result})
		require.NoError(t, err)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	defer server.Close()
	provider := subsiteCloudflareDNS{zoneID: "fixture-zone", token: "fixture-token", baseURL: server.URL, client: server.Client()}
	domain := model.SubsiteDomain{SubsiteID: 35, Domain: model.ManagedSubsiteDomain(35), VerifyToken: strings.Repeat("a", 64), Managed: true}
	require.NoError(t, provider.verify(t.Context(), domain, "sites.mapleai.dev", true))
	require.NoError(t, provider.verify(t.Context(), domain, "sites.mapleai.dev", true))
	require.NoError(t, provider.verify(t.Context(), domain, "sites.mapleai.dev", false))
	assert.Equal(t, 2, created, "retry must not create duplicate records")
	foreign := domain
	foreign.Domain = "unrelated.example.com"
	assert.ErrorIs(t, provider.verify(t.Context(), foreign, "sites.mapleai.dev", true), model.ErrSubsiteInvalid)
	key := "CNAME:" + domain.Domain
	conflict := records[key][0]
	conflict.Content = "other.example.com"
	records[key] = []subsiteCloudflareRecord{conflict}
	assert.ErrorIs(t, provider.verify(t.Context(), domain, "sites.mapleai.dev", true), errSubsiteManagedDNSConflict)
	assert.Equal(t, "other.example.com", records[key][0].Content, "existing foreign records must not be overwritten")
	assert.Equal(t, 2, created)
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
