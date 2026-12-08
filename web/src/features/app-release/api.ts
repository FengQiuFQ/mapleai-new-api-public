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
import { requireServerSuccess } from '@/lib/server-error-message'

export type ReleaseChannel = 'stable' | 'beta'
export interface AppReleaseConfig {
  enabled: boolean
  revision: number
  min_supported_version_code: number
  latest: {
    version_name: string
    version_code: number
    published_at: number
    notes: string
    apk: { url: string; size: number; sha256: string }
    signing_cert_sha256: string
  } | null
}
interface Response {
  success: boolean
  message: string
  data: AppReleaseConfig
}
export const appReleaseQueryKey = (channel: ReleaseChannel) =>
  ['admin-app-release', channel] as const

export async function getAppRelease(
  channel: ReleaseChannel,
  signal?: AbortSignal
) {
  const response = await api.get<Response>('/api/admin/app-release', {
    params: { platform: 'android', channel },
    signal,
  })
  return requireServerSuccess(response.data).data
}

export async function saveAppRelease(
  channel: ReleaseChannel,
  config: AppReleaseConfig
) {
  const response = await api.put<Response>('/api/admin/app-release', config, {
    params: { platform: 'android', channel },
  })
  return requireServerSuccess(response.data).data
}
