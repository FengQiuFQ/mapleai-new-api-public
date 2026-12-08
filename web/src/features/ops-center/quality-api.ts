import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export type QualityConfig = {
  base_url: string
  protocol: 'auto' | 'chat' | 'openai' | 'anthropic'
  timeout: number
  sections: string[]
  stop_condition: {
    match: 'any' | 'all'
    expected_model?: string
    rules: Array<{
      type: string
      threshold?: number
      section?: string
      status?: string
    }>
  }
}
export type QualityPlan = {
  id: number
  channel_id: number
  name: string
  model: string
  enabled: boolean
  interval_minutes: number
  config_json: string
  revision: number
  next_run_at: number
  last_status: string
  last_message: string
}
export type QualityResult = {
  id: number
  plan_id: number
  channel_id: number
  status: string
  message: string
  report: string
  started_at: number
  finished_at: number
}
type Response<T> = { success: boolean; message?: string; data: T }
const base = '/api/ops-center/quality/plans'

export async function listQualityPlans(signal?: AbortSignal) {
  const response = await api.get<Response<QualityPlan[]>>(base, { signal })
  return requireServerSuccess(response.data).data
}
export async function saveQualityPlan(plan: QualityPlan, signal?: AbortSignal) {
  const response = await api.post<Response<QualityPlan>>(
    base,
    { ...plan, share_credential: true },
    { signal }
  )
  return requireServerSuccess(response.data).data
}
export async function runQualityPlan(plan: QualityPlan, signal?: AbortSignal) {
  const response = await api.post<Response<unknown>>(
    `${base}/${plan.id}/run`,
    { revision: plan.revision },
    { signal }
  )
  return requireServerSuccess(response.data).data
}
export async function deleteQualityPlan(
  plan: QualityPlan,
  signal?: AbortSignal
) {
  const response = await api.delete<Response<unknown>>(`${base}/${plan.id}`, {
    params: { revision: plan.revision },
    signal,
  })
  return requireServerSuccess(response.data).data
}
export async function listQualityResults(id: number, signal?: AbortSignal) {
  const response = await api.get<Response<QualityResult[]>>(
    `${base}/${id}/results`,
    { signal }
  )
  return requireServerSuccess(response.data).data
}
