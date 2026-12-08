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
package controller

import (
	"crypto/sha256"
	"fmt"
)

// mapleWebhookBodySummary stands in for a payment webhook body in the log
// until its signature is verified: anyone can post to these anonymous routes,
// so the log keeps the size and a digest prefix (enough to correlate
// retries) instead of attacker-chosen text or payer data.
func mapleWebhookBodySummary[T string | []byte](body T) string {
	sum := sha256.Sum256([]byte(body))
	return fmt.Sprintf("%d bytes, sha256 %x", len(body), sum[:8])
}
