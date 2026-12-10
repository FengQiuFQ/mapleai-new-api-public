package model

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestChannelProbeIdentityTracksParameterOverrides(t *testing.T) {
	channel := &Channel{Models: "fixture", Group: "shared"}
	before := ChannelProbeIdentity(channel)
	value := `{"temperature":0}`
	channel.ParamOverride = &value
	require.NotEqual(t, before, ChannelProbeIdentity(channel))
	require.Equal(t, ChannelProbeIdentity(channel), ChannelProbeIdentity(channel))
}

func TestChannelProbeIdentificationIsGPTOnlyAndIndependentlySwitchable(t *testing.T) {
	for _, tc := range []struct {
		models, testModel, identified string
	}{
		{"gpt-6.1-sol", "gpt-4o", "gpt-6.1-sol"},
		{"claude-sonnet,gpt-6.2-sol", "claude-sonnet", "gpt-6.2-sol"},
		{"claude-sonnet,gemini-pro", "", ""},
		{"private-gpt-alias", "", ""},
		{"openai/gpt-6.2-astra", "", "openai/gpt-6.2-astra"},
		{"gpt-6.1-astra", "", "gpt-6.1-astra"},
		{"gpt-4o,o4-mini,gpt-6-sol", "", ""},
		{"gpt-image-1,whisper-1", "", ""},
		{"codex-mini-latest", "", ""},
	} {
		t.Run(tc.models, func(t *testing.T) {
			channel := &Channel{Models: tc.models, TestModel: &tc.testModel, Group: "default", Status: common.ChannelStatusEnabled}
			require.Equal(t, tc.identified, ChannelProbeModel(channel, ChannelProbeIntelligence))
			require.Equal(t, tc.identified != "", ChannelProbeEnabled(channel, ChannelProbeIntelligence))
			require.True(t, ChannelProbeEnabled(channel, ChannelProbeAvailability))
			settings := dto.ChannelOtherSettings{}
			no, yes := false, true
			settings.ModelDetectionEnabled = &no
			channel.SetOtherSettings(settings)
			require.False(t, ChannelProbeEnabled(channel, ChannelProbeIntelligence))
			require.True(t, ChannelProbeEnabled(channel, ChannelProbeAvailability))
			settings.ModelDetectionEnabled, settings.AvailabilityProbeEnabled = &yes, &no
			channel.SetOtherSettings(settings)
			require.Equal(t, tc.identified != "", ChannelProbeEnabled(channel, ChannelProbeIntelligence))
			require.False(t, ChannelProbeEnabled(channel, ChannelProbeAvailability))
			channel.Status = common.ChannelStatusManuallyDisabled
			require.False(t, ChannelProbeEnabled(channel, ChannelProbeIntelligence))
		})
	}
}

func TestChannelProbeDoesNotIdentifyGPTModelsForClaudeGroups(t *testing.T) {
	previous := config.GlobalConfig.ExportAllConfigs()["group_catalog.entries"]
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"claude-fixture":{"platform":"anthropic"},"gpt-fixture":{"platform":"openai"}}`}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": previous}))
	})
	channel := &Channel{Group: "claude-fixture,gpt-fixture", Models: "claude-sonnet,gpt-6.1-sol", Status: common.ChannelStatusEnabled}
	require.Equal(t, []string{"claude-fixture", "gpt-fixture"}, ChannelProbeGroups(channel, ChannelProbeAvailability))
	require.Equal(t, []string{"gpt-fixture"}, ChannelProbeGroups(channel, ChannelProbeIntelligence))
	channel.Group = "claude-fixture"
	require.False(t, ChannelProbeEnabled(channel, ChannelProbeIntelligence))
}

func TestChannelProbeRandomlySelectsOnlySupportedIdentificationCandidates(t *testing.T) {
	configured := "gpt-stale-test-model"
	channel := &Channel{Id: 3, Group: "default", Models: "gpt-6-sol,gpt-6.1-sol,gpt-6.2-sol,gpt-6.2-astra,gpt-6.1-astra,gpt-6.1-sol,codex-auto-review,gpt-image-1", TestModel: &configured, Status: common.ChannelStatusEnabled}
	require.Equal(t, configured, ChannelProbeModel(channel, ChannelProbeAvailability))
	allowed := []string{"gpt-6.1-sol", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-astra"}
	require.Equal(t, allowed, channelIntelligenceProbeModels(channel))
	require.Contains(t, allowed, ChannelProbeModel(channel, ChannelProbeIntelligence))
	channel.Models = "claude-sonnet,gpt-6.2-astra"
	require.Equal(t, "gpt-6.2-astra", ChannelProbeModel(channel, ChannelProbeIntelligence))
	channel.Models = "gpt-6-sol,gpt-4o"
	require.Empty(t, ChannelProbeModel(channel, ChannelProbeIntelligence))
}

func TestChannelProbeDatabaseMatrix(t *testing.T) {
	settings := operation_setting.GetMonitorSetting()
	previous := *settings
	settings.AutoTestChannelMinutes = 2
	t.Cleanup(func() { *settings = previous })
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "active_probe_contract_"}})
			require.NoError(t, err)
			conn, err := db.DB()
			require.NoError(t, err)
			conn.SetMaxOpenConns(1)
			previous, previousType := DB, common.MainDatabaseType()
			DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			t.Cleanup(func() { DB = previous; common.SetMainDatabaseType(previousType); require.NoError(t, conn.Close()) })
			entities := append([]any{&Channel{}, &Ability{}}, ChannelProbeMigrationModels()...)
			for _, entity := range entities {
				require.NoError(t, db.AutoMigrate(entity))
				t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(entity)) })
			}
			channel := Channel{Type: constant.ChannelTypeOpenAI, Key: "fixture-only", Group: "shared", Models: "fixture-model", Status: common.ChannelStatusEnabled}
			require.NoError(t, db.Create(&channel).Error)
			require.NoError(t, db.Create(&Ability{ChannelId: channel.Id, Group: "shared", Model: "fixture-model", Enabled: true}).Error)
			ctx := context.Background()
			longName := strings.Repeat("m", 200)
			first, claimed, err := ClaimChannelProbe(ctx, &channel, ChannelProbeAvailability, 6000, 6001, longName)
			require.NoError(t, err)
			require.True(t, claimed)
			_, claimed, err = ClaimChannelProbe(ctx, &channel, ChannelProbeAvailability, 6000, 6002, "fixture-model")
			require.NoError(t, err)
			require.False(t, claimed, "one durable claim must correspond to at most one HTTP call")
			first.Status, first.FinishedAt, first.LatencyMs = "available", 6002, 250
			first.PublicModelName = longName
			confidence := 0.0
			first.DetectionMethod, first.CandidateModel, first.Confidence = "numeric", "gpt-4o", &confidence
			first.LowConfidence, first.UsedSamples, first.ProbeRequests = true, 3, 6
			require.NoError(t, FinishChannelProbe(ctx, first))
			state, err := GroupProbeAvailability(ctx, 0, "shared", 6010)
			require.NoError(t, err)
			require.Equal(t, "available", state)
			state, err = GroupProbeAvailability(ctx, 0, "shared", 6200)
			require.NoError(t, err)
			require.Equal(t, "available", state, "evidence stays current between two-minute probes")
			state, err = GroupProbeAvailability(ctx, 0, "shared", 6243)
			require.NoError(t, err)
			require.Equal(t, "unknown", state, "stale results cannot establish availability")

			// Upgrade with existing business/probe rows, twice, preserves data.
			for range 2 {
				for _, entity := range entities {
					require.NoError(t, db.AutoMigrate(entity))
				}
			}
			var saved Channel
			require.NoError(t, db.First(&saved, channel.Id).Error)
			require.Equal(t, channel.Key, saved.Key)
			var savedRun ChannelProbeRun
			require.NoError(t, db.First(&savedRun, first.ID).Error)
			require.Equal(t, longName, savedRun.ModelName)
			require.Equal(t, longName, savedRun.PublicModelName)
			require.Equal(t, first.CandidateModel, savedRun.CandidateModel)
			require.NotNil(t, savedRun.Confidence)
			require.Zero(t, *savedRun.Confidence)
			require.True(t, savedRun.LowConfidence)
			require.Equal(t, 3, savedRun.UsedSamples)
			var count int64
			require.NoError(t, db.Model(&ChannelProbeRun{}).Count(&count).Error)
			require.EqualValues(t, 1, count)

			second, claimed, err := ClaimChannelProbe(ctx, &channel, ChannelProbeAvailability, 6060, 6061, "fixture-model")
			require.NoError(t, err)
			require.True(t, claimed)
			require.NoError(t, db.Model(&channel).Update("key", "changed-fixture-only").Error)
			second.Status, second.FinishedAt = "available", 6062
			require.NoError(t, FinishChannelProbe(ctx, second))
			require.Equal(t, "inconclusive", second.Status)
			var samples []ChannelProbeSample
			require.NoError(t, WalkChannelProbeSamples(ctx, 0, []string{"shared"}, ChannelProbeAvailability, 0, 7000, func(row ChannelProbeSample) { samples = append(samples, row) }))
			require.Len(t, samples, 2)
			var denied int
			require.NoError(t, WalkChannelProbeSamples(ctx, 0, []string{"other"}, ChannelProbeAvailability, 0, 7000, func(ChannelProbeSample) { denied++ }))
			require.Zero(t, denied)
			// Identical group names in another tenant are separate evidence.
			tenant := Channel{SubsiteID: 9, Type: constant.ChannelTypeOpenAI, Key: "tenant-fixture-only", Group: "shared", Models: "fixture-model", Status: common.ChannelStatusEnabled}
			require.NoError(t, db.Create(&tenant).Error)
			tenantRun, claimed, err := ClaimChannelProbe(ctx, &tenant, ChannelProbeAvailability, 6060, 6061, "fixture-model")
			require.NoError(t, err)
			require.True(t, claimed)
			tenantRun.Status, tenantRun.FinishedAt = "available", 6062
			require.NoError(t, FinishChannelProbe(ctx, tenantRun))
			var mainRows, tenantRows int
			require.NoError(t, WalkChannelProbeSamples(ctx, 0, []string{"shared"}, ChannelProbeAvailability, 0, 7000, func(ChannelProbeSample) { mainRows++ }))
			require.NoError(t, WalkChannelProbeSamples(ctx, 9, []string{"shared"}, ChannelProbeAvailability, 0, 7000, func(ChannelProbeSample) { tenantRows++ }))
			require.Equal(t, 2, mainRows)
			require.Equal(t, 3, tenantRows)
			require.NoError(t, CleanupChannelProbes(ctx, 6060))
			require.NoError(t, db.Model(&ChannelProbeGroup{}).Where("run_id = ?", first.ID).Count(&count).Error)
			require.Zero(t, count)
			require.NoError(t, db.Model(&ChannelProbeRun{}).Count(&count).Error)
			require.EqualValues(t, 2, count)
			// A probe snapshot cannot undo a manual operation or recover new parameters.
			var tested Channel
			require.NoError(t, db.First(&tested, channel.Id).Error)
			require.NoError(t, db.Model(&Channel{}).Where("id = ?", tested.Id).Update("status", common.ChannelStatusManuallyDisabled).Error)
			require.False(t, RecoverChannelProbe(&tested, tested.Key))
			override := `{"temperature":0.4}`
			require.NoError(t, db.Model(&Channel{}).Where("id = ?", tested.Id).Updates(map[string]any{"status": common.ChannelStatusAutoDisabled, "param_override": override}).Error)
			require.False(t, RecoverChannelProbe(&tested, tested.Key))
			require.NoError(t, db.First(&tested, channel.Id).Error)
			require.True(t, RecoverChannelProbe(&tested, tested.Key))
			var recovered Channel
			require.NoError(t, db.First(&recovered, channel.Id).Error)
			require.Equal(t, common.ChannelStatusEnabled, recovered.Status)
			require.True(t, DisableChannelProbe(&recovered, "Channel test failed"))
			var ability Ability
			require.NoError(t, db.Where("channel_id = ?", recovered.Id).First(&ability).Error)
			require.False(t, ability.Enabled)
			require.NoError(t, db.Model(&Channel{}).Where("id = ?", recovered.Id).Update("status", common.ChannelStatusManuallyDisabled).Error)
			require.False(t, DisableChannelProbe(&recovered, "Channel test failed"), "a late probe must preserve an administrator's disable")
			require.NoError(t, db.Model(&Channel{}).Where("id = ?", recovered.Id).Updates(map[string]any{"status": common.ChannelStatusEnabled, "auto_ban": 0}).Error)
			require.False(t, DisableChannelProbe(&recovered, "Channel test failed"), "the stored AutoBan setting takes precedence over the probe snapshot")
			failed := Channel{Type: 1, Key: "outage-fixture", Group: "outage", Models: "fixture-model", Status: common.ChannelStatusEnabled}
			require.NoError(t, db.Create(&failed).Error)
			for at := int64(6000); at <= 6600; at += 120 {
				run, claimed, err := ClaimChannelProbe(ctx, &failed, ChannelProbeAvailability, at, at, failed.Models)
				require.NoError(t, err)
				require.True(t, claimed)
				run.Status, run.FinishedAt = "unavailable", at+1
				require.NoError(t, FinishChannelProbe(ctx, run))
			}
			since, err := ChannelProbeFailureSince(ctx, &failed, 6601)
			require.NoError(t, err)
			require.EqualValues(t, 6000, since, "durable samples retain the full outage after a restart")
			since, err = ChannelProbeFailureSince(ctx, &failed, 6842)
			require.NoError(t, err)
			require.Zero(t, since, "stale evidence does not disable a route")
			run, claimed, err := ClaimChannelProbe(ctx, &failed, ChannelProbeAvailability, 6720, 6720, failed.Models)
			require.NoError(t, err)
			require.True(t, claimed)
			run.Status, run.FinishedAt = "inconclusive", 6721
			require.NoError(t, FinishChannelProbe(ctx, run))
			since, err = ChannelProbeFailureSince(ctx, &failed, 6722)
			require.NoError(t, err)
			require.Zero(t, since, "unknown results interrupt the streak")
			failed.Key = "changed-outage-fixture"
			since, err = ChannelProbeFailureSince(ctx, &failed, 6601)
			require.NoError(t, err)
			require.Zero(t, since, "new configuration never inherits old failures")
			identified := Channel{Type: 1, Key: "model-fixture", Group: "shared", Models: "gpt-6.1-sol,gpt-6.2-sol,gpt-6.2-astra,gpt-6.1-astra", Status: common.ChannelStatusEnabled}
			require.NoError(t, db.Create(&identified).Error)
			for i, name := range identified.GetModels() {
				at := int64(i) * ChannelProbeIntelligenceInterval
				selected, claimed, err := ClaimChannelProbe(ctx, &identified, ChannelProbeIntelligence, at, at, name)
				require.NoError(t, err)
				require.True(t, claimed, "a chosen candidate must not be randomized again when claiming")
				require.Equal(t, name, selected.ModelName)
				_, claimed, err = ClaimChannelProbe(ctx, &identified, ChannelProbeIntelligence, at, at, name)
				require.NoError(t, err)
				require.False(t, claimed, "a dispatch still has one durable claim")
			}
			_, claimed, err = ClaimChannelProbe(ctx, &identified, ChannelProbeIntelligence, 5*ChannelProbeIntelligenceInterval, 5*ChannelProbeIntelligenceInterval, "gpt-4o")
			require.NoError(t, err)
			require.False(t, claimed)
		})
	}
}
