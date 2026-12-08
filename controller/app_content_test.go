package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAppContentController(t *testing.T) *model.User {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:app_content_"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	previous, previousAddress := model.DB, system_setting.ServerAddress
	model.DB, system_setting.ServerAddress = db, "https://mapleai.dev"
	t.Cleanup(func() {
		model.DB, system_setting.ServerAddress = previous, previousAddress
		require.NoError(t, connection.Close())
	})
	require.NoError(t, db.AutoMigrate(append([]any{&model.User{}}, model.AppContentMigrationModels()...)...))
	user := &model.User{Username: "app-content", AffCode: "app-content", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	return user
}

func appContentContext(method, path, body string, userID int) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if userID > 0 {
		c.Set("id", userID)
		c.Set("role", common.RoleCommonUser)
		c.Set("session_id", "app-content-session")
		c.Set("auth_version", int64(1))
		c.Set("session_version", int64(1))
	}
	return c, recorder
}

func TestAppShareHTTPPrivacyExpiryAndRevocation(t *testing.T) {
	user := setupAppContentController(t)
	input := `{"title":"<img src=x onerror=alert(1)>","format":"maple_chat_v1","messages":[{"role":"user","content":"<script>fetch('https://evil.example')</script>","created_at":1}],"expires_in":86400}`
	c, recorder := appContentContext(http.MethodPost, "/api/app/share", input, user.Id)
	c.Request.Host = "untrusted.example"
	CreateAppShare(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	var created struct {
		Data struct{ ID, URL string }
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &created))
	require.Equal(t, "https://mapleai.dev/s/"+created.Data.ID, created.Data.URL)
	page := func() *httptest.ResponseRecorder {
		c, recorder := appContentContext(http.MethodGet, "/s/"+created.Data.ID, "", 0)
		c.Params = gin.Params{{Key: "id", Value: created.Data.ID}}
		PublicAppShare(c)
		return recorder
	}
	public := page()
	require.Equal(t, http.StatusOK, public.Code)
	require.Contains(t, public.Body.String(), "&lt;script&gt;")
	require.NotContains(t, public.Body.String(), "<script>")
	require.NotContains(t, public.Body.String(), "<img src=x")
	require.NotContains(t, public.Body.String(), user.Username)
	require.Contains(t, public.Header().Get("Content-Security-Policy"), "default-src 'none'")
	require.Contains(t, public.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
	require.Contains(t, public.Header().Get("Cache-Control"), "no-store")
	require.Equal(t, "no-referrer", public.Header().Get("Referrer-Policy"))
	c, recorder = appContentContext(http.MethodGet, "/api/app/share", "", user.Id)
	ListAppShares(c)
	require.NotContains(t, recorder.Body.String(), "messages")
	require.Contains(t, recorder.Body.String(), `"views":1`)
	c, recorder = appContentContext(http.MethodDelete, "/api/app/share/"+created.Data.ID, "", user.Id+1)
	c.Params = gin.Params{{Key: "id", Value: created.Data.ID}}
	RevokeAppShare(c)
	require.Equal(t, http.StatusNotFound, recorder.Code)
	c, recorder = appContentContext(http.MethodDelete, "/api/app/share/"+created.Data.ID, "", user.Id)
	c.Params = gin.Params{{Key: "id", Value: created.Data.ID}}
	RevokeAppShare(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	public = page()
	require.Equal(t, http.StatusNotFound, public.Code)
	require.Contains(t, public.Body.String(), "分享已失效")
	require.NotContains(t, public.Body.String(), "evil.example")
	row, err := model.CreateAppShare(context.Background(), 0, user.Id, model.AppShareInput{Title: "Expired", Format: "maple_chat_v1", Messages: []model.AppShareMessage{{Role: "assistant", Content: "Expired secret"}}, ExpiresIn: 86400})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(row).Update("expires_at", common.GetTimestamp()).Error)
	created.Data.ID = row.ID
	public = page()
	require.Equal(t, http.StatusNotFound, public.Code)
	require.NotContains(t, public.Body.String(), "Expired secret")
}

func TestAppShareHTTPRequiresSessionTenantAndBoundedJSON(t *testing.T) {
	for _, mode := range []string{"anonymous", "pat", "machine", "tenant"} {
		t.Run(mode, func(t *testing.T) {
			c, recorder := appContentContext(http.MethodPost, "/api/app/share", "{}", 1)
			switch mode {
			case "anonymous":
				c.Set("session_id", "")
			case "pat":
				c.Set("use_access_token", true)
			case "machine":
				c.Set("session_id", model.AccessTokenSessionID(1))
			case "tenant":
				c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7}))
			}
			CreateAppShare(c)
			require.Equal(t, http.StatusUnauthorized, recorder.Code)
		})
	}
	for _, body := range []string{`{} {}`, `{"unknown":"secret"}`, `{"messages":[]} ` + strings.Repeat(" ", model.AppShareMaxBodyBytes)} {
		c, recorder := appContentContext(http.MethodPost, "/api/app/share", body, 1)
		CreateAppShare(c)
		if len(body) > model.AppShareMaxBodyBytes {
			require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code)
		} else {
			require.Equal(t, http.StatusBadRequest, recorder.Code)
		}
	}
}

func TestAppReleaseHTTPManifestAndUnconfiguredState(t *testing.T) {
	user := setupAppContentController(t)
	c, recorder := appContentContext(http.MethodGet, "/api/app/release/manifest.json", "", 0)
	GetAppReleaseManifest(c)
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Contains(t, recorder.Body.String(), "release_not_configured")
	config := model.AppReleaseConfig{Enabled: true, Latest: &model.AppRelease{VersionName: "1.1.0", VersionCode: 2026120701, PublishedAt: 1796600000, APK: model.AppReleaseAPK{URL: "https://downloads.example.com/app.apk", Size: 1000, SHA256: strings.Repeat("a", 64)}, SigningCertSHA256: strings.Repeat("b", 64)}, MinSupportedVersionCode: 2026120601}
	encoded, err := common.Marshal(config)
	require.NoError(t, err)
	c, recorder = appContentContext(http.MethodPut, "/api/admin/app-release", string(encoded), user.Id)
	c.Set("role", common.RoleRootUser)
	UpdateAppReleaseConfiguration(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	c, recorder = appContentContext(http.MethodGet, "/api/app/release?platform=android&track=stable&version_code=2026120501", "", 0)
	GetAppRelease(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), `"force_update":true`)
	beta := config
	betaRelease := *config.Latest
	beta.Latest = &betaRelease
	beta.Latest.VersionName = "1.2.0"
	_, err = model.SaveAppReleaseConfig(context.Background(), "android:beta", beta)
	require.NoError(t, err)
	c, recorder = appContentContext(http.MethodGet, "/api/app/release?platform=android&track=beta", "", 0)
	GetAppRelease(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), `"version_name":"1.2.0"`)
	for _, query := range []string{"track=beta&channel=stable", "track=unknown"} {
		c, recorder = appContentContext(http.MethodGet, "/api/app/release?platform=android&"+query, "", 0)
		GetAppRelease(c)
		require.Equal(t, http.StatusBadRequest, recorder.Code)
	}
	c, recorder = appContentContext(http.MethodGet, "/api/app/release/manifest.json", "", 0)
	GetAppReleaseManifest(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	var manifest map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &manifest))
	require.Len(t, manifest, 5)
	require.Equal(t, "1.1.0", manifest["version"])
	require.NotContains(t, manifest, "data")
	require.NotContains(t, manifest, "success")
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	config.Enabled, config.Revision = false, 1
	_, err = model.SaveAppReleaseConfig(context.Background(), "android:stable", config)
	require.NoError(t, err)
	c, recorder = appContentContext(http.MethodGet, "/api/app/release/manifest.json", "", 0)
	GetAppReleaseManifest(c)
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
}

func TestAppReleaseAdminSessionBoundary(t *testing.T) {
	for _, mode := range []string{"root", "admin", "pat", "machine", "tenant", "subsite", "anonymous"} {
		t.Run(mode, func(t *testing.T) {
			c, recorder := appContentContext(http.MethodGet, "/api/admin/app-release", "", 1)
			c.Set("role", common.RoleRootUser)
			switch mode {
			case "admin":
				c.Set("role", common.RoleAdminUser)
			case "pat":
				c.Set("use_access_token", true)
			case "machine":
				c.Set("session_id", model.AccessTokenSessionID(1))
			case "tenant":
				c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7}))
			case "subsite":
				c.Set("user_subsite_id", 7)
			case "anonymous":
				c.Set("session_id", "")
			}
			allowed := appReleaseRoot(c)
			require.Equal(t, mode == "root", allowed)
			if !allowed {
				require.Equal(t, http.StatusForbidden, recorder.Code)
			}
		})
	}
}
