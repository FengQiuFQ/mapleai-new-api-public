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
import type { SystemStatus } from '@/features/auth/types'

import { gatewayOrigin } from './snippet-values'

const LOOPBACK_ORIGIN = /^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?$/i

/**
 * The address clients should call: the operator-configured server address,
 * unless it is missing or still the loopback default, in which case the
 * address the visitor is actually using is the better answer.
 */
export function resolveSiteOrigin(
  configured: unknown,
  current: string
): string {
  const value =
    typeof configured === 'string' ? configured.trim().replace(/\/+$/, '') : ''
  if (!value || LOOPBACK_ORIGIN.test(value)) return gatewayOrigin(current)
  return gatewayOrigin(value)
}

/** Public inference address; console authentication keeps its own origin. */
export function resolveApiOrigin(
  status: SystemStatus | null | undefined,
  current: string
): string {
  const configured = [
    status?.api_address,
    status?.data?.api_address,
    status?.server_address,
    status?.serverAddress,
    status?.data?.server_address,
    status?.data?.serverAddress,
  ].find((value) => typeof value === 'string' && value.trim() !== '')
  return resolveSiteOrigin(configured, current)
}
