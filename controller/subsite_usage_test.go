package controller

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubsiteUsageRoutesAndSingleUseCSVProof(t *testing.T) {
	fixture := setupSubsiteChannelsTest(t)
	previousLogs := model.LOG_DB
	model.LOG_DB = model.DB
	t.Cleanup(func() { model.LOG_DB = previousLogs })
	require.NoError(t, model.DB.AutoMigrate(&model.Log{}, &model.Token{}))
	site := fixture.sites[0]
	actorID := fixture.owners[0].Id
	user := model.User{Username: "=usage-fixture", AffCode: fmt.Sprintf("usage-%d", site.ID), SubsiteID: site.ID, Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&user).Error)
	group := model.SubsiteGroupConfig{SubsiteID: site.ID, Route: "private-route-fixture", DisplayName: "GPT"}
	require.NoError(t, model.DB.Create(&group).Error)
	now := time.Now().Unix()
	log := model.Log{SubsiteID: site.ID, UserId: user.Id, Username: user.Username, CreatedAt: now, Type: model.LogTypeConsume, Quota: 42, Group: group.Route, ModelName: "model-fixture", TokenName: "+key-fixture", ChannelId: 899, Ip: "192.0.2.9", Content: "private upstream diagnostic", Other: `{"secret":"never-export"}`}
	require.NoError(t, model.DB.Create(&log).Error)
	t.Cleanup(func() {
		assert.NoError(t, model.DB.Where("id = ?", log.Id).Delete(&model.Log{}).Error)
		assert.NoError(t, model.DB.Unscoped().Where("id = ?", user.Id).Delete(&model.User{}).Error)
	})
	var proof string
	call := func(method, path, body string, issueProof, reuseProof bool) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", actorID)
		c.Set("role", common.RoleCommonUser)
		c.Set("session_id", fmt.Sprintf("owner-browser-session-%d", actorID))
		c.Set("auth_version", int64(1))
		c.Set("session_version", int64(1))
		c.Set("managed_subsite", &site)
		c.Set("subsite_actor_id", actorID)
		if issueProof {
			subsiteChannelProof(t, site.ID, "usage_export", 0, body)(c)
			proof = c.Request.Header.Get("X-Security-Proof")
		} else if reuseProof {
			c.Request.Header.Set("X-Security-Proof", proof)
		}
		if method == http.MethodPost {
			exportSubsiteUsage(c)
		} else {
			listSubsiteUsage(c)
		}
		return recorder
	}
	list := call(http.MethodGet, "/usage", "", false, false)
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	assert.Contains(t, list.Body.String(), `"total":1`)
	assert.Contains(t, list.Body.String(), `"group":"GPT"`)
	for _, secret := range []string{"never-export", "private upstream", "private-route-fixture", "192.0.2.9", `"channel"`, `"other"`} {
		assert.NotContains(t, list.Body.String(), secret)
	}
	actorID = fixture.owners[1].Id
	assert.Equal(t, http.StatusForbidden, call(http.MethodGet, "/usage", "", false, false).Code)
	actorID = fixture.owners[0].Id
	for _, query := range []string{"start_timestamp=-1", "user_id=not-an-id", "start_timestamp=0&end_timestamp=9999999999"} {
		assert.Equal(t, http.StatusBadRequest, call(http.MethodGet, "/usage?"+query, "", false, false).Code)
	}
	body := fmt.Sprintf(`{"start_timestamp":%d,"end_timestamp":%d,"user_id":0,"token_id":0,"model_name":"","group":"","request_id":""}`, now-3600, now+1)
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, "/usage/export", body, false, false).Code)
	exported := call(http.MethodPost, "/usage/export", body, true, false)
	require.Equal(t, http.StatusOK, exported.Code, exported.Body.String())
	assert.Equal(t, "nosniff", exported.Header().Get("X-Content-Type-Options"))
	assert.Contains(t, exported.Header().Get("Content-Disposition"), "subsite-usage.csv")
	assert.Contains(t, exported.Header().Get("Content-Type"), "text/csv")
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(exported.Body.String(), "\xef\xbb\xbf"))).ReadAll()
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "'=usage-fixture", rows[1][2])
	assert.Equal(t, "GPT", rows[1][4])
	assert.Equal(t, "'+key-fixture", rows[1][5])
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, "/usage/export", body, false, true).Code, "a successful export consumes its proof")
}
