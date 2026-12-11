package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHostProtocolRegistryDrivesProtocolRoutesOnce(t *testing.T) {
	engine := gin.New()
	SetTaskPluginProtocolRouter(engine)

	expected := []string{
		"POST /v1/responses",
		"GET /v1/responses/:response_id",
		"POST /v1/videos",
		"GET /v1/videos/:task_id",
		"GET /v1/videos/:task_id/content",
		"HEAD /v1/videos/:task_id/content",
		"POST /v1/images/generations",
		"POST /v1/images/edits",
	}
	actual := make([]string, 0, len(engine.Routes()))
	for _, route := range engine.Routes() {
		actual = append(actual, fmt.Sprintf("%s %s", route.Method, route.Path))
	}
	sort.Strings(expected)
	sort.Strings(actual)
	assert.Equal(t, expected, actual)
}

type protocolAdmissionReader struct{ reads int }

func (reader *protocolAdmissionReader) Read([]byte) (int, error) {
	reader.reads++
	return 0, io.EOF
}

func TestHostProtocolsAndVideosRejectBeforeReadingWhenSharedBudgetIsFull(t *testing.T) {
	setupRelayRouterTestDB(t)
	previousMax := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 128
	t.Cleanup(func() { constant.MaxRequestBodyMB = previousMax })
	user := model.User{Username: "protocol-budget", Status: common.UserStatusEnabled, Group: "default", Quota: 100}
	require.NoError(t, model.DB.Create(&user).Error)
	require.NoError(t, model.DB.Create(&model.Token{UserId: user.Id, Key: "protocolbudgetkey", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}).Error)
	router := gin.New()
	SetTaskPluginProtocolRouter(router)
	SetVideoRouter(router)
	entered, release, finished := make(chan struct{}, 1), make(chan struct{}), make(chan int, 1)
	var workers sync.WaitGroup
	router.POST("/hold-budget", middleware.RequestBodyAdmission(), func(c *gin.Context) {
		entered <- struct{}{}
		<-release
	})
	t.Cleanup(func() { close(release); workers.Wait() })
	exhausted := false
	for range 33 { // The largest supported budget holds at most 32 × 128 MiB.
		request := httptest.NewRequest(http.MethodPost, "/hold-budget", strings.NewReader("body"))
		request.ContentLength = 128 << 20
		workers.Go(func() {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				finished <- response.Code
			}
		})
		select {
		case <-entered:
		case status := <-finished:
			require.Equal(t, http.StatusServiceUnavailable, status)
			exhausted = true
		case <-time.After(2 * time.Second):
			t.Fatal("shared admission did not respond")
		}
		if exhausted {
			break
		}
	}
	require.True(t, exhausted)
	for _, path := range []string{"/v1/responses", "/v1/images/generations", "/v1/images/edits", "/v1/videos", "/v1/video/generations", "/v1/videos/video/remix"} {
		t.Run(path, func(t *testing.T) {
			reader := &protocolAdmissionReader{}
			request := httptest.NewRequest(http.MethodPost, path, reader)
			request.Header.Set("Authorization", "Bearer protocolbudgetkey")
			request.Header.Set("Content-Type", "application/json")
			request.ContentLength = 4
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			assert.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
			assert.Zero(t, reader.reads)
		})
	}
}
