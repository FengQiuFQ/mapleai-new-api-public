/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestMapleServeMidjourneyImage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 32)
	testCases := []struct {
		name        string
		status      int
		contentType string
		body        string
		wantStatus  int
		wantType    string
		wantBody    string
	}{
		{name: "declared raster type", status: http.StatusOK, contentType: "image/webp", body: "RIFFxxxxWEBPVP8 ", wantStatus: http.StatusOK, wantType: "image/webp", wantBody: "RIFFxxxxWEBPVP8 "},
		{name: "generic type is sniffed", status: http.StatusOK, contentType: "application/octet-stream", body: png, wantStatus: http.StatusOK, wantType: "image/png", wantBody: png},
		{name: "missing type is sniffed", status: http.StatusOK, body: png, wantStatus: http.StatusOK, wantType: "image/png", wantBody: png},
		{name: "html is refused", status: http.StatusOK, contentType: "text/html", body: "<html><script>alert(1)</script></html>", wantStatus: http.StatusBadGateway, wantBody: "unsupported_image_type"},
		{name: "svg is refused", status: http.StatusOK, contentType: "image/svg+xml", body: "<svg onload=alert(1)></svg>", wantStatus: http.StatusBadGateway, wantBody: "unsupported_image_type"},
		{name: "upstream error body is not echoed", status: http.StatusNotFound, contentType: "text/plain", body: "no such object on cdn.upstream.example", wantStatus: http.StatusNotFound, wantBody: "http_get_image_failed"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/mj/image/1", nil)
			response := &http.Response{StatusCode: testCase.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(testCase.body))}
			if testCase.contentType != "" {
				response.Header.Set("Content-Type", testCase.contentType)
			}

			mapleServeMidjourneyImage(c, response)

			assert.Equal(t, testCase.wantStatus, recorder.Code)
			assert.Contains(t, recorder.Body.String(), testCase.wantBody)
			assert.NotContains(t, recorder.Body.String(), "upstream.example")
			if testCase.wantType != "" {
				assert.Equal(t, testCase.wantType, recorder.Header().Get("Content-Type"))
				assert.Equal(t, "nosniff", recorder.Header().Get("X-Content-Type-Options"))
				assert.Equal(t, "sandbox; default-src 'none'", recorder.Header().Get("Content-Security-Policy"))
			}
		})
	}
}
