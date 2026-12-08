package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestChannelModelDiscoveryCancellationStopsUpstreamAndCommit(t *testing.T) {
	for _, channelType := range []int{constant.ChannelTypeOpenAI, constant.ChannelTypeOllama} {
		t.Run(fmt.Sprint(channelType), func(t *testing.T) {
			setupChannelCreateTest(t)
			started := make(chan struct{})
			stopped := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-r.Context().Done()
				close(stopped)
			}))
			defer server.Close()
			channel := &model.Channel{Name: "Cancelled discovery", Type: channelType, Key: "fixture-secret", Models: "gpt-old", Group: "default", BaseURL: &server.URL, Status: common.ChannelStatusEnabled}
			settings := dto.ChannelOtherSettings{UpstreamModelUpdateCheckEnabled: true, UpstreamModelUpdateAutoSyncEnabled: true}
			channel.SetOtherSettings(settings)
			require.NoError(t, channel.Insert())
			t.Cleanup(func() { assert.NoError(t, channel.Delete()) })
			before := *channel
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, _, err := checkAndPersistChannelUpstreamModelUpdatesContext(ctx, channel, &settings, true, true)
				result <- err
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("model discovery did not reach fixture")
			}
			cancel()
			select {
			case err := <-result:
				require.ErrorIs(t, err, context.Canceled)
			case <-time.After(5 * time.Second):
				t.Fatal("model discovery ignored cancellation")
			}
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("upstream request remained active")
			}
			stored, err := model.GetMainChannelByID(channel.Id, true)
			require.NoError(t, err)
			assert.Equal(t, before.Models, stored.Models)
			assert.Equal(t, before.OtherSettings, stored.OtherSettings)
		})
	}
}

func TestChannelModelDiscoveryCancelledCommitDoesNotMutate(t *testing.T) {
	setupChannelCreateTest(t)
	channel := &model.Channel{Name: "Cancelled commit", Type: constant.ChannelTypeOpenAI, Key: "fixture-secret", Models: "gpt-old", Group: "default"}
	require.NoError(t, channel.Insert())
	t.Cleanup(func() { assert.NoError(t, channel.Delete()) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := model.SaveChannelModelDiscoveryContext(ctx, *channel, "gpt-new", dto.ChannelOtherSettings{UpstreamModelUpdateLastCheckTime: 88}, true)
	require.ErrorIs(t, err, context.Canceled)
	stored, err := model.GetMainChannelByID(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, channel.Models, stored.Models)
	assert.Equal(t, channel.OtherSettings, stored.OtherSettings)
}

func TestChannelModelDiscoveryPreservesConcurrentAdministratorEdits(t *testing.T) {
	for _, changed := range []string{"models", "mapping", "toggle", "key", "unrelated setting"} {
		t.Run(changed, func(t *testing.T) {
			setupChannelCreateTest(t)
			channel := &model.Channel{Name: "CAS fixture", Type: constant.ChannelTypeOpenAI, Key: "original-credential", Models: "gpt-old", Group: "default", Status: common.ChannelStatusEnabled}
			settings := dto.ChannelOtherSettings{UpstreamModelUpdateCheckEnabled: true, UpstreamModelUpdateAutoSyncEnabled: true}
			channel.SetOtherSettings(settings)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch changed {
				case "models":
					assert.NoError(t, model.DB.Model(channel).Update("models", "manual-model").Error)
				case "mapping":
					assert.NoError(t, model.DB.Model(channel).Update("model_mapping", `{"public":"manual"}`).Error)
				case "key":
					assert.NoError(t, model.DB.Model(channel).Update("key", "new-credential").Error)
				case "toggle", "unrelated setting":
					next := settings
					if changed == "toggle" {
						next.UpstreamModelUpdateAutoSyncEnabled = false
					} else {
						next.AllowSpeed = true
					}
					copy := *channel
					copy.SetOtherSettings(next)
					assert.NoError(t, model.DB.Model(channel).Update("settings", copy.OtherSettings).Error)
				}
				_, _ = w.Write([]byte(`{"data":[{"id":"gpt-old"},{"id":"gpt-new"}]}`))
			}))
			defer server.Close()
			channel.BaseURL = &server.URL
			require.NoError(t, channel.Insert())
			t.Cleanup(func() { assert.NoError(t, channel.Delete()) })
			changedModels, _, err := checkAndPersistChannelUpstreamModelUpdates(channel, &settings, true, true)
			stored, getErr := model.GetMainChannelByID(channel.Id, true)
			require.NoError(t, getErr)
			if changed == "unrelated setting" {
				require.NoError(t, err)
				assert.True(t, changedModels)
				assert.Equal(t, "gpt-old,gpt-new", stored.Models)
				assert.True(t, stored.GetOtherSettings().AllowSpeed)
				assert.Positive(t, stored.GetOtherSettings().UpstreamModelUpdateLastCheckTime)
				var count int64
				require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", channel.Id).Count(&count).Error)
				assert.Equal(t, int64(2), count)
				return
			}
			require.ErrorIs(t, err, model.ErrChannelModelSyncConflict)
			assert.False(t, changedModels)
			assert.NotContains(t, err.Error(), "credential")
			if changed == "models" {
				assert.Equal(t, "manual-model", stored.Models)
			} else {
				assert.Equal(t, "gpt-old", stored.Models)
			}
			if changed == "toggle" {
				assert.False(t, stored.GetOtherSettings().UpstreamModelUpdateAutoSyncEnabled)
			}
			if changed == "key" {
				assert.Equal(t, "new-credential", stored.Key)
			}
			if changed == "mapping" {
				require.NotNil(t, stored.ModelMapping)
				assert.Equal(t, `{"public":"manual"}`, *stored.ModelMapping)
			}
		})
	}
}

func TestChannelModelDiscoveryAndAbilitiesCommitAtomically(t *testing.T) {
	setupChannelCreateTest(t)
	channel := &model.Channel{Name: "Atomic model fixture", Type: constant.ChannelTypeOpenAI, Key: "fixture-secret", Models: "gpt-old", Group: "default"}
	settings := dto.ChannelOtherSettings{UpstreamModelUpdateCheckEnabled: true}
	channel.SetOtherSettings(settings)
	require.NoError(t, channel.Insert())
	t.Cleanup(func() { assert.NoError(t, channel.Delete()) })
	before := *channel
	settings.UpstreamModelUpdateLastCheckTime = 99
	failure := errors.New("ability fixture failure")
	const callbackName = "channel-model-sync-ability-failure"
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "Ability" {
			tx.AddError(failure)
		}
	}))
	t.Cleanup(func() { model.DB.Callback().Create().Remove(callbackName) })
	_, err := model.SaveChannelModelDiscovery(before, "gpt-old,gpt-new", settings, true)
	require.ErrorIs(t, err, failure)
	stored, err := model.GetMainChannelByID(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, before.Models, stored.Models)
	assert.Equal(t, before.OtherSettings, stored.OtherSettings)
	var abilities []model.Ability
	require.NoError(t, model.DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	require.Len(t, abilities, 1)
	assert.Equal(t, "gpt-old", abilities[0].Model)
}

func TestChannelAutoSyncExplicitFalseAndOmittedSettings(t *testing.T) {
	setupChannelCreateTest(t)
	channel := &model.Channel{Name: "Toggle fixture", Type: constant.ChannelTypeOpenAI, Key: "toggle-secret", Models: "gpt-test", Group: "default"}
	channel.SetOtherSettings(dto.ChannelOtherSettings{UpstreamModelUpdateCheckEnabled: true, UpstreamModelUpdateAutoSyncEnabled: true, UpstreamModelUpdateLastCheckTime: 55})
	require.NoError(t, channel.Insert())
	t.Cleanup(func() { assert.NoError(t, channel.Delete()) })
	for _, body := range []string{
		fmt.Sprintf(`{"id":%d,"settings":%q}`, channel.Id, `{"upstream_model_update_check_enabled":true,"upstream_model_update_auto_sync_enabled":false,"upstream_model_update_last_check_time":55}`),
		fmt.Sprintf(`{"id":%d,"name":"Renamed toggle fixture"}`, channel.Id),
	} {
		response, raw := callChannelAPI(t, UpdateChannel, http.MethodPut, "/api/channel", body)
		require.True(t, response.Success, raw)
		stored, err := model.GetMainChannelByID(channel.Id, true)
		require.NoError(t, err)
		settings := stored.GetOtherSettings()
		assert.False(t, settings.UpstreamModelUpdateAutoSyncEnabled)
		assert.True(t, settings.UpstreamModelUpdateCheckEnabled)
		assert.Equal(t, int64(55), settings.UpstreamModelUpdateLastCheckTime)
	}
}
