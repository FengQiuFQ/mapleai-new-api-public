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

export type OpsIncident = {
  id: number
  request_id: string
  upstream_request_id?: string
  created_at: number
  user_id: number
  token_id: number
  channel_id: number
  model_name: string
  use_group: string
  status_code: number
  error_code: string
  category: string
  resolved: boolean
  resolved_at: number
  resolved_by: number
  revision: number
}

export type OpsIncidentAction = {
  id: number
  actor_id: number
  created_at: number
  resolved: boolean
  revision: number
}

export type OpsSnapshot = {
  errors: {
    total: number
    unresolved: number
    server_5xx: number
    rate_limit: number
    client_disconnect: number
  }
  traffic: {
    requests: number
    success: number
    total_latency_ms: number
    ttft_sum_ms: number
    ttft_count: number
  }
  start_time: number
  end_time: number
}

export type OpsIncidentFilters = {
  hours: number
  resolved: string
  category: string
  requestId: string
}

type Response<T> = { success: boolean; message?: string; data: T }

function timeRange(hours: number) {
  const end = Math.floor(Date.now() / 1000)
  return { start_time: end - hours * 3600, end_time: end }
}

export async function getOpsSnapshot(hours: number, signal?: AbortSignal) {
  const res = await api.get<Response<OpsSnapshot>>('/api/ops-center/snapshot', {
    params: timeRange(hours),
    signal,
  })
  return requireServerSuccess(res.data).data
}

export async function listOpsIncidents(
  filters: OpsIncidentFilters,
  page: number,
  pageSize: number,
  signal?: AbortSignal
) {
  const res = await api.get<Response<{ items: OpsIncident[]; total: number }>>(
    '/api/ops-center/incidents',
    {
      params: {
        ...timeRange(filters.hours),
        resolved: filters.resolved || undefined,
        category: filters.category || undefined,
        request_id: filters.requestId || undefined,
        page,
        page_size: pageSize,
      },
      signal,
    }
  )
  return requireServerSuccess(res.data).data
}

export async function getOpsIncident(id: number, signal?: AbortSignal) {
  const res = await api.get<
    Response<{ incident: OpsIncident; actions: OpsIncidentAction[] }>
  >(`/api/ops-center/incidents/${id}`, { signal })
  return requireServerSuccess(res.data).data
}

export async function setOpsIncidentResolution(
  incident: OpsIncident,
  signal?: AbortSignal
) {
  const res = await api.put<Response<OpsIncident>>(
    `/api/ops-center/incidents/${incident.id}/resolution`,
    { resolved: !incident.resolved, revision: incident.revision },
    { signal }
  )
  return requireServerSuccess(res.data).data
}

export async function getOpsSettings(signal?: AbortSignal) {
  const res = await api.get<Response<{ retention_days: number }>>(
    '/api/ops-center/settings',
    { signal }
  )
  return requireServerSuccess(res.data).data
}

export async function updateOpsSettings(days: number, signal?: AbortSignal) {
  const res = await api.put<Response<{ retention_days: number }>>(
    '/api/ops-center/settings',
    { retention_days: days },
    { signal }
  )
  return requireServerSuccess(res.data).data
}
