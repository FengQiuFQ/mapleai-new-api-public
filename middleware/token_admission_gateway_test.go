package middleware

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func tokenAdmissionGatewayFixture(t *testing.T) (*model.Token, string) {
	t.Helper()
	setupDashboardAuthMiddlewareTest(t)
	require.NoError(t, i18n.Init())
	gin.SetMode(gin.TestMode)
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	entities := append([]any{&model.Token{}, &model.TeamToken{}}, model.TokenAdmissionMigrationModels()...)
	require.NoError(t, model.DB.AutoMigrate(entities...))
	user := &model.User{Username: "gateway-admission", Password: "fixture", AffCode: "gateway-admission", Group: "default", Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, model.DB.Create(user).Error)
	require.NoError(t, model.PublishUserAuthCache(user.Id))
	key := strings.Repeat("G", 48)
	token := &model.Token{UserId: user.Id, Key: key, Status: common.TokenStatusEnabled, Name: "gateway-fixture", ExpiredTime: -1, UnlimitedQuota: true, Admission: model.TokenAdmissionPolicy{ConcurrencyLimit: 1}}
	require.NoError(t, token.Insert())
	return token, key
}

func gatewayLeaseCount(t *testing.T, tokenID int) int64 {
	t.Helper()
	var count int64
	require.NoError(t, model.DB.Model(&model.TokenAdmissionLease{}).Where("token_id = ? AND state = ?", tokenID, "active").Count(&count).Error)
	return count
}

func awaitGatewaySignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("gateway handler deadline")
	}
}

func gatewayGET(t *testing.T, url, key string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer sk-"+key)
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Do(request)
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })
	return response
}

func TestTokenAdmissionGatewayHTTPAndReadOnly(t *testing.T) {
	token, key := tokenAdmissionGatewayFixture(t)
	router := gin.New()
	router.GET("/v1/test", TokenAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	router.GET("/api/usage/token", TokenAuthReadOnly(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	for i := 0; i < 2; i++ {
		response := gatewayGET(t, server.URL+"/v1/test", key)
		require.Equal(t, http.StatusOK, response.StatusCode)
		_ = response.Body.Close()
		require.Eventually(t, func() bool { return gatewayLeaseCount(t, token.Id) == 0 }, time.Second, 5*time.Millisecond)
	}
	require.NoError(t, model.DB.Model(token).Update("admission_ip_blacklist", "127.0.0.1").Error)
	response := gatewayGET(t, server.URL+"/api/usage/token", key)
	require.Equal(t, http.StatusForbidden, response.StatusCode, "read-only authentication must apply the same explicit denylist")
}

func TestTokenAdmissionGatewayCancellationRetainsDrainingHTTP(t *testing.T) {
	token, key := tokenAdmissionGatewayFixture(t)
	started, cancelled, drain := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var drainOnce sync.Once
	finish := func() { drainOnce.Do(func() { close(drain) }) }
	router := gin.New()
	router.GET("/v1/hold", TokenAuth(), func(c *gin.Context) {
		close(started)
		<-c.Request.Context().Done()
		close(cancelled)
		<-drain
		c.Status(http.StatusNoContent)
	})
	router.GET("/v1/test", TokenAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	server := httptest.NewServer(router)
	t.Cleanup(func() { finish(); server.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/hold", nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer sk-"+key)
	clientDone := make(chan error, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		if response != nil {
			_ = response.Body.Close()
		}
		clientDone <- err
	}()
	awaitGatewaySignal(t, started)
	require.Equal(t, int64(1), gatewayLeaseCount(t, token.Id))
	cancel()
	awaitGatewaySignal(t, cancelled)
	require.Error(t, <-clientDone)
	require.Equal(t, int64(1), gatewayLeaseCount(t, token.Id), "cancelled HTTP still owns capacity until its handler drains")
	response := gatewayGET(t, server.URL+"/v1/test", key)
	require.Equal(t, http.StatusTooManyRequests, response.StatusCode)
	finish()
	require.Eventually(t, func() bool { return gatewayLeaseCount(t, token.Id) == 0 }, time.Second, 5*time.Millisecond)
	response = gatewayGET(t, server.URL+"/v1/test", key)
	require.Equal(t, http.StatusOK, response.StatusCode)
}

func TestTokenAdmissionGatewaySSEDisconnectDrainsBeforeRelease(t *testing.T) {
	token, key := tokenAdmissionGatewayFixture(t)
	cancelled, drain := make(chan struct{}), make(chan struct{})
	var drainOnce sync.Once
	finish := func() { drainOnce.Do(func() { close(drain) }) }
	router := gin.New()
	router.GET("/v1/events", TokenAuth(), func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.Write([]byte("data: ready\n\n"))
		c.Writer.Flush()
		<-c.Request.Context().Done()
		close(cancelled)
		<-drain
	})
	router.GET("/v1/test", TokenAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	server := httptest.NewServer(router)
	t.Cleanup(func() { finish(); server.Close() })
	response := gatewayGET(t, server.URL+"/v1/events", key)
	require.Equal(t, http.StatusOK, response.StatusCode)
	line, err := bufio.NewReader(response.Body).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "data: ready\n", line)
	require.Equal(t, int64(1), gatewayLeaseCount(t, token.Id))
	_ = response.Body.Close()
	awaitGatewaySignal(t, cancelled)
	require.Equal(t, int64(1), gatewayLeaseCount(t, token.Id))
	blocked := gatewayGET(t, server.URL+"/v1/test", key)
	require.Equal(t, http.StatusTooManyRequests, blocked.StatusCode)
	finish()
	require.Eventually(t, func() bool { return gatewayLeaseCount(t, token.Id) == 0 }, time.Second, 5*time.Millisecond)
}

func TestTokenAdmissionGatewayWebSocketNormalCloseReleasesAfterDrain(t *testing.T) {
	token, key := tokenAdmissionGatewayFixture(t)
	closed, drain := make(chan struct{}), make(chan struct{})
	var drainOnce sync.Once
	finish := func() { drainOnce.Do(func() { close(drain) }) }
	upgrader := websocket.Upgrader{}
	router := gin.New()
	router.GET("/v1/realtime", TokenAuth(), func(c *gin.Context) {
		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_, _, _ = conn.ReadMessage()
		close(closed)
		<-drain
	})
	router.GET("/v1/test", TokenAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	server := httptest.NewServer(router)
	t.Cleanup(func() { finish(); server.Close() })
	header := http.Header{"Authorization": []string{"Bearer sk-" + key}}
	conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/realtime", header)
	if response != nil {
		t.Logf("upgrade status: %d", response.StatusCode)
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.Equal(t, int64(1), gatewayLeaseCount(t, token.Id))
	require.NoError(t, conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"), time.Now().Add(time.Second)))
	awaitGatewaySignal(t, closed)
	require.Equal(t, int64(1), gatewayLeaseCount(t, token.Id))
	blocked := gatewayGET(t, server.URL+"/v1/test", key)
	require.Equal(t, http.StatusTooManyRequests, blocked.StatusCode)
	finish()
	require.Eventually(t, func() bool { return gatewayLeaseCount(t, token.Id) == 0 }, time.Second, 5*time.Millisecond)
}
