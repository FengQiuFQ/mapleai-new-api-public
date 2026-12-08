package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup/urlvalidator"
	"github.com/QuantumNous/new-api/pkg/chanshui"
	"github.com/stretchr/testify/require"
)

type qualityFixtureTransport func(*http.Request) (*http.Response, error)

func (transport qualityFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func qualityResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func qualityFixture(t *testing.T, dialect string) (*model.Channel, *model.ChannelQualityPlan, context.Context) {
	t.Helper()
	if dialect == "mysql" && os.Getenv("TEST_MYSQL_DSN") == "" || dialect == "postgres" && os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("database fixture DSN is not configured")
	}
	t.Setenv("TEST_TASK_DB_DIALECT", dialect)
	database := useProviderPluginDatabase(t)
	tables := append(model.ChannelQualityMigrationModels(), &model.SystemTask{})
	require.NoError(t, database.AutoMigrate(tables...))
	t.Cleanup(func() { require.NoError(t, database.Migrator().DropTable(tables...)) })
	base := "https://upstream.fixture.example/v1"
	channel := &model.Channel{Type: constant.ChannelTypeOpenAI, Key: "sk-quality-fixture-secret", BaseURL: &base, Name: "quality fixture", Status: common.ChannelStatusEnabled, Models: "fixture-model", Group: "default"}
	require.NoError(t, database.Create(channel).Error)
	require.NoError(t, database.Create(&model.Ability{Group: "default", Model: "fixture-model", ChannelId: channel.Id, Enabled: true}).Error)
	plan := &model.ChannelQualityPlan{ChannelID: channel.Id, Name: "fixture", Model: "fixture-model", Enabled: true, IntervalMinutes: 5, ConfigJSON: `{"base_url":"https://audit.fixture.example","sections":["fingerprint"]}`}
	require.NoError(t, model.SaveChannelQualityPlan(context.Background(), plan))
	ctx := urlvalidator.WithResolver(context.Background(), func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	})
	return channel, plan, ctx
}

func claimQualityFixture(t *testing.T, plan *model.ChannelQualityPlan) *model.ChannelQualityPlan {
	t.Helper()
	require.NoError(t, model.RunChannelQualityPlanNow(context.Background(), plan.ID, plan.Revision))
	claimed, err := model.ClaimDueChannelQualityPlan(context.Background(), common.GetTimestamp())
	require.NoError(t, err)
	require.NotNil(t, claimed)
	require.Equal(t, plan.ID, claimed.ID)
	return claimed
}

func TestChannelQualityRuntimeDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			channel, plan, ctx := qualityFixture(t, dialect)
			calls := 0
			client := &http.Client{Transport: qualityFixtureTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				require.Empty(t, req.Header.Get("Authorization"))
				require.Empty(t, req.Header.Get("Cookie"))
				if req.Method == http.MethodPost {
					raw, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var body map[string]any
					require.NoError(t, json.Unmarshal(raw, &body))
					require.Equal(t, channel.Key, body["api_key"])
					require.Equal(t, channel.GetBaseURL(), body["base_url"])
					return qualityResponse(202, fmt.Sprintf(`{"id":"fixture-audit","status":"queued","poll_url":"/api/v1/audits/fixture-audit","expires_at":%d}`, time.Now().Add(time.Hour).Unix())), nil
				}
				require.Equal(t, "/api/v1/audits/fixture-audit", req.URL.Path)
				return qualityResponse(200, `{"id":"fixture-audit","status":"partial","verdict":{"fingerprint":{"top_model":"different-model"}},"probes":[],"model":"sk-quality-fixture-secret"}`), nil
			})}
			require.NoError(t, runChannelQualityPlan(ctx, client, claimQualityFixture(t, plan)))
			var pending model.ChannelQualityPlan
			require.NoError(t, model.DB.First(&pending, plan.ID).Error)
			require.NotContains(t, pending.StateJSON, channel.Key)
			require.Contains(t, pending.StateJSON, "fixture-audit")
			require.NoError(t, runChannelQualityPlan(ctx, client, claimQualityFixture(t, plan)))
			require.Equal(t, 2, calls)
			var result model.ChannelQualityResult
			require.NoError(t, model.DB.Where("plan_id = ?", plan.ID).First(&result).Error)
			require.Equal(t, "audit_fail", result.Status)
			require.NotContains(t, result.Report, channel.Key)
			stored, err := model.GetMainChannelByID(channel.Id, true)
			require.NoError(t, err)
			require.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
			require.True(t, model.HasChannelQualityPause(stored))
			var ability model.Ability
			require.NoError(t, model.DB.Where("channel_id = ?", channel.Id).First(&ability).Error)
			require.False(t, ability.Enabled)
		})
	}
}

func TestChannelQualityUncertainSubmissionIsNotReplayed(t *testing.T) {
	_, plan, ctx := qualityFixture(t, "sqlite")
	claimed := claimQualityFixture(t, plan)
	cancelCtx, cancel := context.WithCancel(ctx)
	calls := 0
	client := &http.Client{Transport: qualityFixtureTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		cancel()
		return nil, errors.New("transport ended after submission")
	})}
	require.ErrorIs(t, runChannelQualityPlan(cancelCtx, client, claimed), context.Canceled)
	var interrupted model.ChannelQualityPlan
	require.NoError(t, model.DB.First(&interrupted, plan.ID).Error)
	require.Contains(t, interrupted.StateJSON, "submitting")
	require.NoError(t, model.DB.Model(&interrupted).Updates(map[string]any{"lease_until": 0, "next_run_at": common.GetTimestamp()}).Error)
	require.NoError(t, runChannelQualityPlan(ctx, client, claimQualityFixture(t, plan)))
	require.Equal(t, 1, calls)
	var result model.ChannelQualityResult
	require.NoError(t, model.DB.Where("plan_id = ?", plan.ID).First(&result).Error)
	require.Equal(t, "unknown", result.Status)
}

func TestChannelQualityPauseOwnersAndStaleEvidenceDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			channel, first, _ := qualityFixture(t, dialect)
			second := *first
			second.ID = 0
			second.Name = "second"
			require.NoError(t, model.SaveChannelQualityPlan(context.Background(), &second))
			// Keep only the requested plan due to make each claim deterministic.
			finish := func(plan *model.ChannelQualityPlan, status string, fingerprint string) {
				require.NoError(t, model.DB.Model(&model.ChannelQualityPlan{}).Where("id <> ?", plan.ID).Update("next_run_at", common.GetTimestamp()+3600).Error)
				claimed := claimQualityFixture(t, plan)
				require.NoError(t, model.FinishChannelQualityPlan(context.Background(), claimed, fingerprint, &model.ChannelQualityResult{Status: status, StartedAt: common.GetTimestamp(), FinishedAt: common.GetTimestamp(), Report: "{}"}))
			}
			identity := model.ChannelQualityIdentity(channel)
			finish(first, "audit_fail", identity)
			finish(&second, "audit_fail", identity)
			finish(first, "audit_pass", identity)
			stored, err := model.GetMainChannelByID(channel.Id, true)
			require.NoError(t, err)
			require.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
			// Rotation invalidates a previous success; it must not release the remaining pause.
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("key", "rotated-key").Error)
			finish(&second, "audit_pass", identity)
			require.NoError(t, model.DB.First(stored, channel.Id).Error)
			require.True(t, model.HasChannelQualityPause(stored))
			require.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
			var latest model.ChannelQualityResult
			require.NoError(t, model.DB.Order("id DESC").First(&latest).Error)
			require.Equal(t, "unknown", latest.Status)
			// An explicit manual disable keeps its own ownership after audit recovery.
			info := stored.GetOtherInfo()
			info["status_reason"] = "manual"
			stored.SetOtherInfo(info)
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", channel.Id).Updates(map[string]any{"status": common.ChannelStatusManuallyDisabled, "other_info": stored.OtherInfo}).Error)
			finish(&second, "audit_pass", model.ChannelQualityIdentity(stored))
			require.NoError(t, model.DB.First(stored, channel.Id).Error)
			require.False(t, model.HasChannelQualityPause(stored))
			require.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)
		})
	}
}

func TestChannelQualityServiceClientRejectsRedirect(t *testing.T) {
	client := newChannelQualityClient()
	defer client.CloseIdleConnections()
	require.ErrorIs(t, client.CheckRedirect(nil, nil), http.ErrUseLastResponse)
	state := chanshui.State{Status: "submitting"}
	raw, err := common.Marshal(state)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "api_key")
}
