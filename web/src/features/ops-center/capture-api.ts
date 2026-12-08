import type { VerificationOperation } from '@/features/auth/secure-verification/types'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

type Response<T> = { success: boolean; message?: string; data: T }
export type CaptureConfig = {
  enabled: boolean
  id1_diagnostic_enabled: boolean
  diagnostic_user_ids: number[]
  quota_mib: number
  retention_days: number
  revision: number
}
export type CaptureTask = {
  id: string
  mode?: string
  target_type: string
  target_id: number
  target_group?: string
  target_name: string
  created_at: string
  expires_at: string
  status: string
  reason?: string
  requests: number
  partial: number
  skipped: number
  bytes: number
}
export type CapturePart = {
  name: string
  stage: string
  content_type: string
  bytes: number
  omitted?: string
}
export type CaptureRecord = {
  id: string
  request_id: string
  created_at: string
  status: number
  is_error: boolean
  partial: boolean
  reason?: string
  client_outcome?: string
  error_code?: string
  model?: string
  bytes: number
  attempts?: {
    number: number
    account_id: number
    status: number
    upstream_request_id?: string
    error?: string
  }[]
  parts?: CapturePart[]
}
export type CaptureStats = {
  used_bytes: number
  buffer_bytes: number
  active_requests: number
  admission_skipped: number
  storage_error: boolean
}
export type CaptureConfiguration = {
  configuration: CaptureConfig
  instance_id: string
  storage_ready: boolean
  stats: CaptureStats | null
}
export type CaptureAction = {
  action: 'configure' | 'create' | 'stop' | 'delete' | 'content' | 'export'
  task_id?: string
  record_id?: string
  part?: string
  offset?: number
}

const root = '/api/ops-center/capture'
const headers = (instance: string, proof?: string) => ({
  'X-Capture-Instance': instance,
  ...(proof ? { 'X-Security-Proof': proof } : {}),
})

export async function getCaptureConfiguration(signal?: AbortSignal) {
  const res = await api.get<Response<CaptureConfiguration>>(`${root}/config`, {
    signal,
  })
  return requireServerSuccess(res.data).data
}
export async function listCaptureTasks(
  instance: string,
  page: number,
  signal?: AbortSignal
) {
  const res = await api.get<
    Response<{ items: CaptureTask[]; has_more: boolean; stats: CaptureStats }>
  >(`${root}/tasks`, {
    params: { page, page_size: 25 },
    headers: headers(instance),
    signal,
  })
  return requireServerSuccess(res.data).data
}
export async function listCaptureRecords(
  instance: string,
  task: string,
  page: number,
  requestId: string,
  signal?: AbortSignal
) {
  const res = await api.get<
    Response<{ items: CaptureRecord[]; has_more: boolean }>
  >(`${root}/tasks/${task}/records`, {
    params: { page, page_size: 25, request_id: requestId || undefined },
    headers: headers(instance),
    signal,
  })
  return requireServerSuccess(res.data).data
}
export async function getCaptureRecord(
  instance: string,
  task: string,
  record: string,
  signal?: AbortSignal
) {
  const res = await api.get<Response<CaptureRecord>>(
    `${root}/tasks/${task}/records/${record}`,
    { headers: headers(instance), signal }
  )
  return requireServerSuccess(res.data).data
}
export async function prepareCaptureAction(
  action: CaptureAction,
  raw: string,
  signal?: AbortSignal
) {
  const res = await api.post<Response<VerificationOperation>>(
    `${root}/prepare`,
    raw || undefined,
    {
      params: action,
      headers: { 'Content-Type': 'application/json' },
      signal,
    }
  )
  return requireServerSuccess(res.data).data
}
export async function submitCaptureAction(
  instance: string,
  action: CaptureAction,
  raw: string,
  proof: string,
  signal?: AbortSignal
) {
  const options = {
    headers: {
      ...headers(instance, proof),
      'Content-Type': 'application/json',
    },
    signal,
  }
  switch (action.action) {
    case 'configure':
      return requireServerSuccess(
        (
          await api.put<Response<CaptureConfiguration>>(
            `${root}/config`,
            raw,
            options
          )
        ).data
      ).data
    case 'create':
      return requireServerSuccess(
        (await api.post<Response<CaptureTask>>(`${root}/tasks`, raw, options))
          .data
      ).data
    case 'stop':
      return requireServerSuccess(
        (
          await api.post<Response<null>>(
            `${root}/tasks/${action.task_id}/stop`,
            undefined,
            options
          )
        ).data
      ).data
    case 'delete':
      return requireServerSuccess(
        (
          await api.delete<Response<null>>(
            `${root}/tasks/${action.task_id}`,
            options
          )
        ).data
      ).data
    case 'content':
      return requireServerSuccess(
        (
          await api.get<
            Response<{ text: string; next_offset: number; has_more: boolean }>
          >(
            `${root}/tasks/${action.task_id}/records/${action.record_id}/content/${action.part}`,
            { ...options, params: { offset: action.offset ?? 0 } }
          )
        ).data
      ).data
    case 'export': {
      const path = action.record_id ? `/records/${action.record_id}` : ''
      const response = await api.get<Blob>(
        `${root}/tasks/${action.task_id}${path}/export`,
        { ...options, responseType: 'blob' }
      )
      if (
        !String(response.headers['content-type'] ?? '').includes(
          'application/gzip'
        )
      ) {
        throw new Error('Capture export did not return a complete archive')
      }
      return response.data
    }
  }
}
