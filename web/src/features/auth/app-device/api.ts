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
import { api } from '@/lib/api'
import { authRequestOptions, authResult } from '@/lib/secure-verification'

export interface DeviceAuthorization {
  request_id: string
  user_code: string
  client: string
  device_name: string
  expires_at: number
  operation: { scope: 'app.device.authorize'; context: { request_id: string } }
}

export function inspectDevice(
  code: string,
  signal: AbortSignal
): Promise<DeviceAuthorization> {
  return authResult(
    api.get('/api/app/device/authorization', {
      ...authRequestOptions,
      params: { code },
      signal,
    })
  )
}

export function decideDevice(
  requestID: string,
  approve: boolean,
  proof?: string
): Promise<{ approved: boolean }> {
  return authResult(
    api.post(
      `/api/app/device/${approve ? 'approve' : 'deny'}`,
      { request_id: requestID },
      {
        ...authRequestOptions,
        headers: proof ? { 'X-Security-Proof': proof } : undefined,
      }
    )
  )
}
