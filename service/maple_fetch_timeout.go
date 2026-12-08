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
package service

import (
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	// mapleProtectedFetchTLSHandshakeTimeout and
	// mapleProtectedFetchResponseHeaderTimeout bound the phases of a fetch of
	// a user-supplied URL before its body starts; the media proxy applies its
	// own, equal, response header deadline.
	mapleProtectedFetchTLSHandshakeTimeout   = 10 * time.Second
	mapleProtectedFetchResponseHeaderTimeout = 60 * time.Second
)

// mapleProtectedFetchTimeout bounds a whole fetch of a user-supplied URL
// (file and image downloads, notifications, the Midjourney image proxy) when
// RELAY_TIMEOUT is unset, so a server that accepts and then trickles cannot
// hold a goroutine forever. PROTECTED_FETCH_TIMEOUT_SECONDS sets it (default
// 300, 0 disables). Relay streams use another client, and the task media
// proxy clears this timeout for its body.
func mapleProtectedFetchTimeout() time.Duration {
	seconds := common.GetEnvOrDefault("PROTECTED_FETCH_TIMEOUT_SECONDS", 300)
	if seconds <= 0 {
		return 0
	}
	return time.Duration(min(seconds, 86400)) * time.Second
}
