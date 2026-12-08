package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type subsiteChannelFixture struct {
	rootID int
	owners [2]model.User
	sites  [2]model.Subsite
}

func setupSubsiteChannelsTest(t *testing.T) subsiteChannelFixture {
	t.Helper()
	fixture := subsiteChannelFixture{rootID: setupChannelCreateTest(t)}
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteMigrationModels()...))
	require.NoError(t, model.DB.AutoMigrate(&model.UserSession{}, &model.AuthFlow{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	for i := range fixture.owners {
		fixture.owners[i] = model.User{Username: fmt.Sprintf("soc-owner-%d-%d", fixture.rootID, i), AffCode: fmt.Sprintf("soc-%d-%d", fixture.rootID, i), Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
		require.NoError(t, model.DB.Create(&fixture.owners[i]).Error)
		require.NoError(t, model.DB.Create(&model.TwoFA{UserId: fixture.owners[i].Id, Secret: "fixture-only", IsEnabled: true}).Error)
		now := time.Now().Unix()
		require.NoError(t, model.CreateUserSession(&model.UserSession{SID: fmt.Sprintf("owner-browser-session-%d", fixture.owners[i].Id), UserID: fixture.owners[i].Id,
			Version: 1, UserAuthVersion: fixture.owners[i].AuthVersion, Status: model.UserSessionStatusActive, RefreshHash: "fixture-refresh", LoginMethod: "password", LastActiveAt: now, ExpiresAt: now + 3600}))
		fixture.sites[i] = model.Subsite{OwnerUserID: fixture.owners[i].Id, Status: model.SubsiteActive, Revision: 1, SiteName: fmt.Sprintf("Site %d", i)}
		require.NoError(t, model.DB.Create(&fixture.sites[i]).Error)
	}
	t.Cleanup(func() {
		ids := []int{fixture.sites[0].ID, fixture.sites[1].ID}
		var channelIDs []int
		assert.NoError(t, model.DB.Model(&model.Channel{}).Where("subsite_id IN ?", ids).Pluck("id", &channelIDs).Error)
		if len(channelIDs) > 0 {
			assert.NoError(t, model.DB.Where("channel_id IN ?", channelIDs).Delete(&model.Ability{}).Error)
		}
		assert.NoError(t, model.DB.Where("subsite_id IN ?", ids).Delete(&model.Channel{}).Error)
		assert.NoError(t, model.DB.Where("subsite_id IN ?", ids).Delete(&model.SubsiteGroupConfig{}).Error)
		assert.NoError(t, model.DB.Where("subsite_id IN ?", ids).Delete(&model.SubsiteAuditLog{}).Error)
		assert.NoError(t, model.DB.Where("id IN ?", ids).Delete(&model.Subsite{}).Error)
		ownerIDs := []int{fixture.owners[0].Id, fixture.owners[1].Id}
		assert.NoError(t, model.DB.Where("user_id IN ?", ownerIDs).Delete(&model.UserSession{}).Error)
		assert.NoError(t, model.DB.Where("user_id IN ?", ownerIDs).Delete(&model.AuthFlow{}).Error)
		assert.NoError(t, model.DB.Unscoped().Where("user_id IN ?", ownerIDs).Delete(&model.TwoFA{}).Error)
		assert.NoError(t, model.DB.Unscoped().Where("id IN ?", ownerIDs).Delete(&model.User{}).Error)
	})
	return fixture
}

func callSubsiteChannelAPI(t *testing.T, actorID int, handler gin.HandlerFunc, method, body string, channelID int, configure func(*gin.Context)) (int, channelAPIResponse, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set("id", actorID)
	c.Set("role", common.RoleCommonUser)
	c.Set("session_id", fmt.Sprintf("owner-browser-session-%d", actorID))
	c.Set("auth_version", int64(1))
	c.Set("session_version", int64(1))
	c.Request = httptest.NewRequest(method, "/api/subsite-admin/self-operated/channels", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{idParam(channelID)}
	if configure != nil {
		configure(c)
	}
	handler(c)
	var response channelAPIResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	return recorder.Code, response, recorder.Body.String()
}

func subsiteChannelProof(t *testing.T, siteID int, action string, target int, body string) func(*gin.Context) {
	t.Helper()
	return func(c *gin.Context) {
		if body == "" {
			body = "{}"
		}
		digest := sha256.Sum256([]byte(body))
		context, err := common.Marshal(service.SubsiteManageContext{SubsiteID: siteID, Action: action, TargetID: target, Digest: hex.EncodeToString(digest[:])})
		require.NoError(t, err)
		operation := service.VerificationOperation{Scope: service.VerificationScopeSubsiteManage, Context: context}
		identity := service.AuthIdentity{UserID: c.GetInt("id"), SessionID: c.GetString("session_id"), UserAuthVersion: c.GetInt64("auth_version"), SessionVersion: c.GetInt64("session_version")}
		binding, err := service.BindVerificationOperation(operation)
		require.NoError(t, err)
		proof, _, err := service.IssueSecurityProof(identity, service.VerificationMethodTwoFA, binding)
		require.NoError(t, err)
		c.Request.Header.Set("X-Security-Proof", proof)
	}
}

func TestSelfOperatedChannelLifecycleAndWriteOnlyCredential(t *testing.T) {
	fixture := setupSubsiteChannelsTest(t)
	owner, site := fixture.owners[0], fixture.sites[0]
	const secret = "self-operated-private-key"
	body := `{"name":"Private connection","public_name":"GPT","type":1,"key":"` + secret + `","base_url":"https://1.1.1.1","models":"gpt-test,gpt-test","subsite_id":999,"group":"default","setting":"{\"proxy\":\"http://localhost\"}"}`
	status, response, raw := callSubsiteChannelAPI(t, owner.Id, CreateSelfOperatedChannel, http.MethodPost, body, 0, nil)
	assert.Equal(t, http.StatusForbidden, status, raw)
	assert.False(t, response.Success)
	status, response, raw = callSubsiteChannelAPI(t, owner.Id, CreateSelfOperatedChannel, http.MethodPost, body, 0, subsiteChannelProof(t, site.ID, "channel_create", 0, body))
	require.Equal(t, http.StatusOK, status)
	require.True(t, response.Success, raw)
	assert.NotContains(t, raw, secret)
	assert.NotContains(t, string(response.Data), `"key":`)
	var created subsiteChannelView
	require.NoError(t, json.Unmarshal(response.Data, &created))
	assert.Equal(t, site.ID, created.SubsiteID)
	assert.Equal(t, fmt.Sprintf("s%d:ch-%d", site.ID, created.ID), created.Group)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, created.Status)
	assert.Equal(t, "gpt-test", created.Models)
	assert.True(t, created.KeyConfigured)
	assert.Equal(t, model.SubsiteFundingModeBalanceOnly, created.FundingMode)
	var stored model.Channel
	require.NoError(t, model.DB.First(&stored, created.ID).Error)
	assert.Equal(t, secret, stored.Key)
	assert.Equal(t, model.SubsiteFundingModeBalanceOnly, stored.SubsiteFundingMode)
	assert.Nil(t, stored.Setting)
	var group model.SubsiteGroupConfig
	require.NoError(t, model.DB.Where("subsite_id = ? AND route = ?", site.ID, created.Group).First(&group).Error)
	assert.False(t, group.Enabled)
	assert.Equal(t, "GPT", group.DisplayName)
	assert.Equal(t, 1.0, group.RateMultiplier)
	var currentOwner model.User
	require.NoError(t, model.DB.First(&currentOwner, owner.Id).Error)
	assert.Equal(t, common.RoleCommonUser, currentOwner.Role)
	for _, handler := range []gin.HandlerFunc{GetSelfOperatedChannel, GetSelfOperatedChannels} {
		_, result, text := callSubsiteChannelAPI(t, owner.Id, handler, http.MethodGet, "", created.ID, nil)
		require.True(t, result.Success, text)
		assert.NotContains(t, text, secret)
	}
	updateBody := `{"name":"Renamed","public_name":"GPT renamed","models":"gpt-test,gpt-next","subsite_id":999,"group":"default"}`
	_, response, raw = callSubsiteChannelAPI(t, owner.Id, UpdateSelfOperatedChannel, http.MethodPut, updateBody, created.ID, subsiteChannelProof(t, site.ID, "channel_update", created.ID, updateBody))
	require.True(t, response.Success, raw)
	require.NoError(t, model.DB.First(&stored, created.ID).Error)
	assert.Equal(t, secret, stored.Key, "an omitted key must preserve the current stored credential")
	assert.Equal(t, site.ID, stored.SubsiteID)
	assert.Equal(t, created.Group, stored.Group)
	changedDestination := `{"base_url":"https://8.8.8.8"}`
	status, response, _ = callSubsiteChannelAPI(t, owner.Id, UpdateSelfOperatedChannel, http.MethodPut, changedDestination, created.ID, subsiteChannelProof(t, site.ID, "channel_update", created.ID, changedDestination))
	assert.Equal(t, http.StatusBadRequest, status)
	assert.False(t, response.Success, "a new destination needs a newly entered key")
	_, response, raw = callSubsiteChannelAPI(t, owner.Id, DeleteSelfOperatedChannel, http.MethodDelete, "", created.ID, subsiteChannelProof(t, site.ID, "channel_delete", created.ID, ""))
	require.True(t, response.Success, raw)
	var count int64
	for _, query := range []*gorm.DB{
		model.DB.Model(&model.Channel{}).Where("id = ?", created.ID),
		model.DB.Model(&model.Ability{}).Where("channel_id = ?", created.ID),
		model.DB.Model(&model.SubsiteGroupConfig{}).Where("subsite_id = ? AND route = ?", site.ID, created.Group),
	} {
		require.NoError(t, query.Count(&count).Error)
		assert.Zero(t, count)
	}
	var logs []model.SubsiteAuditLog
	require.NoError(t, model.DB.Where("subsite_id = ?", site.ID).Find(&logs).Error)
	require.Len(t, logs, 3)
	audit, err := json.Marshal(logs)
	require.NoError(t, err)
	assert.NotContains(t, string(audit), secret)
}

func TestSelfOperatedChannelFundingModeIsPersistentAndProofBound(t *testing.T) {
	fixture := setupSubsiteChannelsTest(t)
	owner, site := fixture.owners[0], fixture.sites[0]
	createBody := `{"name":"Funding fixture","public_name":"GPT","type":1,"key":"funding-fixture-key","base_url":"https://1.1.1.1","models":"gpt-test","funding_mode":"bonus_only"}`
	status, response, raw := callSubsiteChannelAPI(t, owner.Id, CreateSelfOperatedChannel, http.MethodPost, createBody, 0, subsiteChannelProof(t, site.ID, "channel_create", 0, createBody))
	require.Equal(t, http.StatusOK, status, raw)
	require.True(t, response.Success, raw)
	var created subsiteChannelView
	require.NoError(t, json.Unmarshal(response.Data, &created))
	assert.Equal(t, model.SubsiteFundingModeBonusOnly, created.FundingMode)
	var stored model.Channel
	require.NoError(t, model.DB.First(&stored, created.ID).Error)
	assert.Equal(t, model.SubsiteFundingModeBonusOnly, stored.SubsiteFundingMode)

	// A normal edit keeps the selected wallet. Choosing another wallet requires
	// a proof for those exact submitted bytes, including funding_mode.
	update := `{"name":"Funding fixture renamed"}`
	status, response, raw = callSubsiteChannelAPI(t, owner.Id, UpdateSelfOperatedChannel, http.MethodPut, update, created.ID, subsiteChannelProof(t, site.ID, "channel_update", created.ID, update))
	require.Equal(t, http.StatusOK, status, raw)
	require.True(t, response.Success, raw)
	require.NoError(t, model.DB.First(&stored, created.ID).Error)
	assert.Equal(t, model.SubsiteFundingModeBonusOnly, stored.SubsiteFundingMode)

	change := `{"funding_mode":"balance_only"}`
	status, response, raw = callSubsiteChannelAPI(t, owner.Id, UpdateSelfOperatedChannel, http.MethodPut, change, created.ID, subsiteChannelProof(t, site.ID, "channel_update", created.ID, `{"funding_mode":"bonus_only"}`))
	assert.Equal(t, http.StatusForbidden, status, raw)
	assert.False(t, response.Success)
	require.NoError(t, model.DB.First(&stored, created.ID).Error)
	assert.Equal(t, model.SubsiteFundingModeBonusOnly, stored.SubsiteFundingMode)

	status, response, raw = callSubsiteChannelAPI(t, owner.Id, UpdateSelfOperatedChannel, http.MethodPut, change, created.ID, subsiteChannelProof(t, site.ID, "channel_update", created.ID, change))
	require.Equal(t, http.StatusOK, status, raw)
	require.True(t, response.Success, raw)
	require.NoError(t, model.DB.First(&stored, created.ID).Error)
	assert.Equal(t, model.SubsiteFundingModeBalanceOnly, stored.SubsiteFundingMode)
	for _, mode := range []string{"", "personal", "team", "balance_and_bonus"} {
		body := fmt.Sprintf(`{"funding_mode":%q}`, mode)
		status, response, raw = callSubsiteChannelAPI(t, owner.Id, UpdateSelfOperatedChannel, http.MethodPut, body, created.ID, subsiteChannelProof(t, site.ID, "channel_update", created.ID, body))
		assert.Equal(t, http.StatusBadRequest, status, raw)
		assert.False(t, response.Success)
		require.NoError(t, model.DB.First(&stored, created.ID).Error)
		assert.Equal(t, model.SubsiteFundingModeBalanceOnly, stored.SubsiteFundingMode)
	}
	_, err := model.UpdateSubsiteChannel(t.Context(), site.ID, owner.Id, created.ID, nil, func(channel *model.Channel) error {
		channel.SubsiteFundingMode = "team"
		return nil
	})
	assert.ErrorIs(t, err, model.ErrSubsiteInvalid, "direct mutations must not bypass the persisted enum")
	require.NoError(t, model.DB.First(&stored, created.ID).Error)
	assert.Equal(t, model.SubsiteFundingModeBalanceOnly, stored.SubsiteFundingMode)
}

func TestSelfOperatedChannelConnectorAndFundingValidation(t *testing.T) {
	for _, connector := range []int{constant.ChannelTypeOpenAI, constant.ChannelTypeAnthropic, constant.ChannelTypeGemini,
		constant.ChannelTypeNewAPI, constant.ChannelTypeDeepSeek, constant.ChannelTypeMoonshot, constant.ChannelTypeAli,
		constant.ChannelTypeOpenRouter, constant.ChannelTypeZhipu_v4, constant.ChannelTypeVolcEngine,
		constant.ChannelTypeXai, constant.ChannelTypeMiniMax} {
		t.Run(constant.GetChannelTypeName(connector), func(t *testing.T) {
			base := "https://1.1.1.1"
			row := model.Channel{Name: "Connector fixture", Type: connector, Key: "connector-fixture-key", BaseURL: &base,
				Models: "fixture-model", Status: common.ChannelStatusManuallyDisabled}
			assert.NoError(t, validateSubsiteChannel(&row, true))
			row.SubsiteFundingMode = model.SubsiteFundingModeBonusOnly
			assert.NoError(t, validateSubsiteChannel(&row, true))
			row.SubsiteFundingMode = "invalid"
			assert.ErrorIs(t, validateSubsiteChannel(&row, true), model.ErrSubsiteInvalid)
		})
	}
}

func TestSelfOperatedChannelRejectsCrossScopeAndNonSession(t *testing.T) {
	fixture := setupSubsiteChannelsTest(t)
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer upstream.Close()
	for _, siteID := range []int{0, fixture.sites[1].ID} {
		channel := model.Channel{SubsiteID: siteID, Name: "Other scope", Key: "other-scope-secret", Type: constant.ChannelTypeOpenAI, BaseURL: &upstream.URL, Models: "gpt-test", Group: "fixture"}
		require.NoError(t, channel.Insert())
		t.Cleanup(func() { assert.NoError(t, channel.Delete()) })
		for _, operation := range []struct {
			handler gin.HandlerFunc
			method  string
			body    string
		}{
			{GetSelfOperatedChannel, http.MethodGet, ""},
			{UpdateSelfOperatedChannel, http.MethodPut, `{"name":"stolen"}`},
			{DeleteSelfOperatedChannel, http.MethodDelete, ""},
			{FetchSelfOperatedChannelModels, http.MethodGet, ""},
			{PreviewSelfOperatedChannelModels, http.MethodPost, `{"type":1,"key":"preview-key","base_url":"https://1.1.1.1","models":"gpt-test"}`},
			{TestSelfOperatedChannel, http.MethodPost, ""},
		} {
			status, response, raw := callSubsiteChannelAPI(t, fixture.owners[0].Id, operation.handler, operation.method, operation.body, channel.Id, nil)
			assert.Equal(t, http.StatusNotFound, status, raw)
			assert.False(t, response.Success)
			assert.NotContains(t, raw, channel.Key)
		}
		stored, err := model.GetChannelById(channel.Id, true)
		require.NoError(t, err)
		assert.Equal(t, channel.Name, stored.Name)
	}
	assert.Zero(t, upstreamCalls.Load())
	status, response, raw := callSubsiteChannelAPI(t, fixture.owners[0].Id, PreviewSelfOperatedChannelModels, http.MethodPost,
		fmt.Sprintf(`{"type":1,"key":"preview-key","base_url":%q,"models":"gpt-test"}`, upstream.URL), 0, nil)
	assert.Equal(t, http.StatusBadRequest, status, raw)
	assert.False(t, response.Success)
	assert.Zero(t, upstreamCalls.Load(), "private preview destinations must be rejected before network access")
	for _, configure := range []func(*gin.Context){
		func(c *gin.Context) { c.Set("session_id", "") },
		func(c *gin.Context) { c.Set("use_access_token", true) },
		func(c *gin.Context) { c.Set("user_subsite_id", fixture.sites[0].ID) },
		func(c *gin.Context) {
			c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: fixture.sites[0].ID}))
		},
	} {
		status, response, raw := callSubsiteChannelAPI(t, fixture.owners[0].Id, GetSelfOperatedChannels, http.MethodGet, "", 0, configure)
		assert.Equal(t, http.StatusForbidden, status, raw)
		assert.False(t, response.Success)
	}
	require.NoError(t, model.DB.Model(&fixture.sites[0]).Update("status", model.SubsiteSuspended).Error)
	status, _, _ = callSubsiteChannelAPI(t, fixture.owners[0].Id, GetSelfOperatedChannels, http.MethodGet, "", 0, nil)
	assert.Equal(t, http.StatusForbidden, status)
}

func TestSelfOperatedChannelTransactionRollbackAndFreshOwnership(t *testing.T) {
	fixture := setupSubsiteChannelsTest(t)
	owner, site := fixture.owners[0], fixture.sites[0]
	channel := model.Channel{Name: "Atomic private", Key: "atomic-secret", Models: "gpt-test", Status: common.ChannelStatusManuallyDisabled}
	failure := errors.New("audit fixture failure")
	callbackName := "subsite-channel-test-audit"
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "SubsiteAuditLog" {
			tx.AddError(failure)
		}
	}))
	_, err := model.CreateSubsiteChannel(t.Context(), site.ID, owner.Id, channel, "GPT")
	require.ErrorIs(t, err, failure)
	require.NoError(t, model.DB.Callback().Create().Remove(callbackName))
	for _, value := range []any{&model.Channel{}, &model.SubsiteGroupConfig{}, &model.SubsiteAuditLog{}} {
		var count int64
		require.NoError(t, model.DB.Model(value).Where("subsite_id = ?", site.ID).Count(&count).Error)
		assert.Zero(t, count, "the complete failed creation must roll back")
	}
	saved, err := model.CreateSubsiteChannel(t.Context(), site.ID, owner.Id, channel, "GPT")
	require.NoError(t, err)
	_, err = model.UpdateSubsiteChannel(t.Context(), site.ID, owner.Id, saved.Id, nil, func(row *model.Channel) error {
		row.Name, row.Key = "changed", "changed-secret"
		return failure
	})
	require.ErrorIs(t, err, failure)
	stored, err := model.GetSubsiteChannel(t.Context(), site.ID, owner.Id, saved.Id)
	require.NoError(t, err)
	assert.Equal(t, channel.Key, stored.Key)
	assert.Equal(t, channel.Name, stored.Name)
	require.NoError(t, model.DB.Model(&site).Update("owner_user_id", fixture.rootID).Error)
	_, err = model.GetSubsiteChannel(t.Context(), site.ID, owner.Id, saved.Id)
	assert.ErrorIs(t, err, model.ErrSubsiteForbidden)
	assert.ErrorIs(t, model.DeleteSubsiteChannel(t.Context(), site.ID, owner.Id, saved.Id), model.ErrSubsiteForbidden)
	_, err = model.UpdateSubsiteChannel(t.Context(), site.ID, owner.Id, saved.Id, nil, func(*model.Channel) error { t.Fatal("stale owner callback executed"); return nil })
	assert.ErrorIs(t, err, model.ErrSubsiteForbidden)
}
