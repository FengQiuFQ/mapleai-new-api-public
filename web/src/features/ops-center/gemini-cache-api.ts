import type { VerificationOperation } from '@/features/auth/secure-verification/types'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

type Response<T> = { success: boolean; message?: string; data: T }
export type GeminiCacheSubmission = {
  id: number
  request_id: string
  public_id: string
  user_id: number
  token_id: number
  subsite_id: number
  group: string
  kind: 'create'
  state: 'submitted' | 'uncertain'
  version: number
  created_at: string
  reconciliation_available_at: string
}

const root = '/api/gemini-cache/submissions'

export async function listGeminiCacheSubmissions(signal?: AbortSignal) {
  const res = await api.get<Response<{ items: GeminiCacheSubmission[] }>>(
    root,
    {
      signal,
    }
  )
  return requireServerSuccess(res.data).data.items
}

export async function prepareGeminiCacheRelease(
  submission: GeminiCacheSubmission,
  reason: string
): Promise<{ raw: string; operation: VerificationOperation }> {
  const raw = JSON.stringify({
    expected_version: submission.version,
    action: 'release_hold',
    reason: reason.trim(),
  })
  const hash = await crypto.subtle.digest(
    'SHA-256',
    new TextEncoder().encode(raw)
  )
  const digest = Array.from(new Uint8Array(hash), (byte) =>
    byte.toString(16).padStart(2, '0')
  ).join('')
  return {
    raw,
    operation: {
      scope: 'gemini.cache.reconcile',
      context: {
        submission_id: submission.id,
        expected_version: submission.version,
        digest,
      },
    },
  }
}

export async function releaseGeminiCacheHold(
  id: number,
  raw: string,
  proof: string,
  signal?: AbortSignal
) {
  const res = await api.post<Response<{ id: number; status: string }>>(
    `${root}/${id}/reconcile`,
    raw,
    {
      signal,
      headers: {
        'Content-Type': 'application/json',
        'X-Security-Proof': proof,
      },
    }
  )
  return requireServerSuccess(res.data).data
}
