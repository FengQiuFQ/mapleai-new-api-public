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
package common

import (
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

// MapleHardenHTTPServer sets the connection limits of the public listener.
// It deliberately leaves ReadTimeout and WriteTimeout at zero: they would cut
// long uploads and SSE streams. A value of 0 or less in the environment
// disables the corresponding limit.
//
//   - HTTP_READ_HEADER_TIMEOUT_SECONDS (default 15) closes slowloris
//     connections that never finish their request headers.
//   - HTTP_IDLE_TIMEOUT_SECONDS (default 120) closes idle keep-alive
//     connections; it stays above cloudflared's 90 second keepAliveTimeout.
//   - HTTP_MAX_HEADER_KB (default 128, Cloudflare's own request header limit)
//     bounds the request line plus headers.
func MapleHardenHTTPServer(server *http.Server) {
	if seconds := GetEnvOrDefault("HTTP_READ_HEADER_TIMEOUT_SECONDS", 15); seconds > 0 {
		server.ReadHeaderTimeout = time.Duration(min(seconds, 3600)) * time.Second
	}
	if seconds := GetEnvOrDefault("HTTP_IDLE_TIMEOUT_SECONDS", 120); seconds > 0 {
		server.IdleTimeout = time.Duration(min(seconds, 86400)) * time.Second
	}
	if kilobytes := GetEnvOrDefault("HTTP_MAX_HEADER_KB", 128); kilobytes > 0 {
		server.MaxHeaderBytes = min(kilobytes, 16384) << 10
	}
}

// MaplePprofHost is the address the optional pprof listener binds to:
// PPROF_HOST, loopback by default, so ENABLE_PPROF never exposes profiles on
// every interface.
func MaplePprofHost() string {
	return GetEnvOrDefaultString("PPROF_HOST", "127.0.0.1")
}

// MapleWebSocketReadLimit bounds one client WebSocket message, the same way
// the Responses WebSocket already does: MAX_REQUEST_BODY_MB.
func MapleWebSocketReadLimit() int64 {
	maxMB := constant.MaxRequestBodyMB
	if maxMB <= 0 {
		maxMB = 128
	}
	return int64(maxMB) << 20
}

// applyMapleClientIPHeader makes gin read the client address only from
// CLIENT_IP_HEADER (for example CF-Connecting-IP) instead of X-Forwarded-For
// and X-Real-IP. gin honours the header only when the connecting peer is a
// trusted proxy, so a direct peer cannot spoof it. Unset keeps gin's default.
func applyMapleClientIPHeader(engine *gin.Engine) {
	header := strings.TrimSpace(os.Getenv("CLIENT_IP_HEADER"))
	if header == "" {
		return
	}
	for i := 0; i < len(header); i++ {
		character := header[i]
		if !(character == '-' || character >= '0' && character <= '9' || character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z') {
			SysError(LogText("CLIENT_IP_HEADER %q is not a header name; keeping the default client IP headers", header))
			return
		}
	}
	engine.RemoteIPHeaders = []string{http.CanonicalHeaderKey(header)}
}
