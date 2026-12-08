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

export type SelfOperatedChannel = {
  id: number
  subsite_id: number
  name: string
  type: number
  base_url: string
  models: string
  group: string
  model_mapping: string | null
  test_model: string | null
  status: number
  weight: number
  priority: number
  key_configured: boolean
  funding_mode: 'balance_only' | 'bonus_only'
}

export type SelfOperatedChannelInput = {
  name: string
  public_name?: string
  type: number
  base_url: string
  key?: string
  models: string
  model_mapping: string
  test_model: string
  status?: number
  weight: number
  priority: number
  funding_mode: 'balance_only' | 'bonus_only'
}

export const SELF_OPERATED_CHANNEL_PATH =
  '/subsite-admin/self-operated/channels'

export async function readSelfOperatedChannels(
  page: number,
  signal: AbortSignal
) {
  const response = await api.get<{
    success: boolean
    data: { items: SelfOperatedChannel[]; total: number }
  }>(`/api${SELF_OPERATED_CHANNEL_PATH}`, {
    params: { p: page, page_size: 20 },
    signal,
  })
  return requireServerSuccess(response.data).data
}

export async function readSelfOperatedChannel(id: number, signal: AbortSignal) {
  const response = await api.get<{
    success: boolean
    data: SelfOperatedChannel
  }>(`/api${SELF_OPERATED_CHANNEL_PATH}/${id}`, { signal })
  return requireServerSuccess(response.data).data
}

export async function previewSelfOperatedModels(
  id: number | undefined,
  input: Pick<SelfOperatedChannelInput, 'type' | 'base_url' | 'key'>,
  signal: AbortSignal
) {
  const path = id ? `/${id}/models/preview` : '/models/preview'
  const response = await api.post<{ success: boolean; data: string[] }>(
    `/api${SELF_OPERATED_CHANNEL_PATH}${path}`,
    input,
    { signal }
  )
  return requireServerSuccess(response.data).data
}

export async function testSelfOperatedChannel(
  id: number,
  model: string,
  signal: AbortSignal
) {
  const response = await api.post<{ success: boolean; time: number }>(
    `/api${SELF_OPERATED_CHANNEL_PATH}/${id}/test`,
    {},
    { params: { model }, signal }
  )
  return requireServerSuccess(response.data).time
}
