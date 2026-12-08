import type { VerificationOperation } from '@/features/auth/secure-verification/types'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

type Response<T> = { success: boolean; message?: string; data: T }
export type SmallConfig = {
  enabled: boolean
  ready: boolean
  revision: number
  retention_hours: number
  input_token_limit: number
  request_bytes: number
  response_bytes: number
  stored_bytes_limit: number
}
export type SmallRecord = {
  id: number
  user_id: number
  api_key_id: number
  model: string
  status: number
  first_seen: string
  last_seen: string
  expires_at: string
  repeat_count: number
  input_tokens: number
  output_tokens: number
  actual_cost: string
  raw_bytes: number
  omitted_responses: number
  request_ids: string[]
  data: { method: string; path: string; replay_reasons: string[] }
}
export type SmallDetail = {
  record: SmallRecord
  request_headers: Record<string, string[]>
  request_body: string
  responses: {
    fingerprint: string
    repeat_count: number
    headers: Record<string, string[]>
    body: string
    data: { status: number; partial: boolean; replay_reasons: string[] }
  }[]
  curl: string
}
export type SmallStats = {
  records: number
  requests: number
  duplicates: number
  stored_bytes: number
  stored_limit_bytes: number
  quota_full: boolean
  skipped: Record<string, number>
  ready: boolean
}
export type SmallFilters = {
  user_id?: number
  api_key_id?: number
  model?: string
  request_id?: string
  status?: number
  min_repeats?: number
}
export type SmallAction = {
  action: 'configure' | 'clear' | 'detail' | 'export'
  record_id?: number
}
const root = '/api/ops-center/small'
export async function getSmallConfig(signal?: AbortSignal) {
  const response = await api.get<Response<SmallConfig>>(`${root}/config`, {
    signal,
  })
  return requireServerSuccess(response.data).data
}
export async function getSmallStats(signal?: AbortSignal) {
  const response = await api.get<Response<SmallStats>>(`${root}/stats`, {
    signal,
  })
  return requireServerSuccess(response.data).data
}
export async function listSmallRecords(
  filters: SmallFilters,
  page: number,
  signal?: AbortSignal
) {
  const response = await api.get<
    Response<{ items: SmallRecord[]; has_more: boolean }>
  >(`${root}/records`, {
    params: { ...filters, limit: 25, offset: (page - 1) * 25 },
    signal,
  })
  return requireServerSuccess(response.data).data
}
export async function prepareSmallAction(
  action: SmallAction,
  raw: string,
  signal?: AbortSignal
) {
  const response = await api.post<Response<VerificationOperation>>(
    `${root}/prepare`,
    raw || undefined,
    {
      params: action,
      headers: { 'Content-Type': 'application/json' },
      signal,
    }
  )
  return requireServerSuccess(response.data).data
}
export async function submitSmallAction(
  action: SmallAction,
  raw: string,
  proof: string,
  signal?: AbortSignal
) {
  const options = {
    headers: { 'Content-Type': 'application/json', 'X-Security-Proof': proof },
    signal,
  }
  switch (action.action) {
    case 'configure':
      return requireServerSuccess(
        (await api.put<Response<SmallConfig>>(`${root}/config`, raw, options))
          .data
      ).data
    case 'clear':
      return requireServerSuccess(
        (
          await api.delete<Response<{ cleared: boolean }>>(`${root}/records`, {
            ...options,
            data: raw || undefined,
          })
        ).data
      ).data
    case 'detail':
      return requireServerSuccess(
        (
          await api.get<Response<SmallDetail>>(
            `${root}/records/${action.record_id}`,
            options
          )
        ).data
      ).data
    case 'export': {
      const response = await api.get<Blob>(
        `${root}/records/${action.record_id}`,
        { ...options, params: { download: 1 }, responseType: 'blob' }
      )
      const value: unknown = JSON.parse(await response.data.text())
      if (
        !value ||
        typeof value !== 'object' ||
        !('record' in value) ||
        !('responses' in value) ||
        !Array.isArray(value.responses)
      ) {
        throw new Error('Small request export did not return a complete record')
      }
      return response.data
    }
  }
}
