package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestTokenAdmissionMiddlewareIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	token := &model.Token{Id: 7, Admission: model.TokenAdmissionPolicy{IPBlacklist: "192.0.2.0/24"}}
	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.GET("/read", func(c *gin.Context) {
		if !CheckTokenAdmissionIP(c, token) {
			return
		}
		c.Status(http.StatusNoContent)
	})
	router.POST("/call", func(c *gin.Context) {
		release, ok := BeginTokenAdmission(c, token)
		if !ok {
			return
		}
		defer release()
		c.Status(http.StatusNoContent)
	})
	for _, path := range []string{"/read", "/call"} {
		method := http.MethodGet
		if path == "/call" {
			method = http.MethodPost
		}
		request := httptest.NewRequest(method, path, nil)
		request.RemoteAddr = "192.0.2.9:54321"
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusForbidden, recorder.Code)
		request = httptest.NewRequest(method, path, nil)
		request.RemoteAddr = "198.51.100.9:54321"
		recorder = httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusNoContent, recorder.Code, "zero execution limits must not query a database")
	}
}
