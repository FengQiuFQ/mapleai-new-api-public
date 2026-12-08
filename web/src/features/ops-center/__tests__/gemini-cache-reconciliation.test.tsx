import { createHash, webcrypto } from 'node:crypto'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { GeminiCacheReconciliationPanel } from '../components/gemini-cache-reconciliation-panel'
import {
  prepareGeminiCacheRelease,
  releaseGeminiCacheHold,
  type GeminiCacheSubmission,
} from '../gemini-cache-api'

const { requestVerification } = vi.hoisted(() => ({
  requestVerification: vi.fn(),
}))
vi.mock(
  '@/features/auth/secure-verification/hooks/use-secure-verification',
  () => ({
    useSecureVerification: () => ({ requestVerification, dialogProps: {} }),
  })
)
vi.mock(
  '@/features/auth/secure-verification/components/secure-verification-dialog',
  () => ({
    SecureVerificationDialog: () => null,
  })
)
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))

const submission: GeminiCacheSubmission = {
  id: 12,
  request_id: 'gcache:create:opaque-fixture',
  public_id: 'opaque-fixture',
  user_id: 42,
  token_id: 17,
  subsite_id: 0,
  group: 'Gemini',
  kind: 'create',
  state: 'uncertain',
  version: 2,
  created_at: '2026-01-01T00:00:00Z',
  reconciliation_available_at: '2026-01-01T00:06:00Z',
}

function respond<T>(data: T) {
  return { data: { success: true, data } }
}
function renderPanel() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  return render(
    <QueryClientProvider client={client}>
      <GeminiCacheReconciliationPanel />
    </QueryClientProvider>
  )
}
async function openDecision() {
  fireEvent.click(
    await screen.findByRole('button', { name: /gcache:create:opaque-fixture/ })
  )
  fireEvent.change(
    screen.getByRole('textbox', { name: 'Reconciliation reason' }),
    {
      target: { value: 'Reviewed original reservation' },
    }
  )
  fireEvent.click(
    screen.getByRole('button', { name: 'Verify and release original hold' })
  )
}

beforeEach(() => {
  vi.stubGlobal('crypto', webcrypto)
  vi.spyOn(api, 'get').mockResolvedValue(respond({ items: [submission] }))
  vi.spyOn(api, 'post').mockResolvedValue(
    respond({ id: 1, status: 'completed' })
  )
  requestVerification.mockReset()
  requestVerification.mockResolvedValue({ proof_token: 'fixture-proof' })
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
})
afterEach(() => {
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
})

it('binds the exact decision bytes and immutable version to a single-use proof', async () => {
  const prepared = await prepareGeminiCacheRelease(
    submission,
    '  确认原始预留  '
  )
  expect(prepared.raw).toBe(
    '{"expected_version":2,"action":"release_hold","reason":"确认原始预留"}'
  )
  expect(prepared.operation).toEqual({
    scope: 'gemini.cache.reconcile',
    context: {
      submission_id: 12,
      expected_version: 2,
      digest: createHash('sha256').update(prepared.raw).digest('hex'),
    },
  })
  await releaseGeminiCacheHold(submission.id, prepared.raw, 'fixture-proof')
  expect(api.post).toHaveBeenCalledWith(
    '/api/gemini-cache/submissions/12/reconcile',
    prepared.raw,
    expect.objectContaining({
      headers: {
        'Content-Type': 'application/json',
        'X-Security-Proof': 'fixture-proof',
      },
    })
  )
  expect(prepared.raw).not.toContain('amount')
})

it('requires verification before submission and refreshes after a recorded decision', async () => {
  renderPanel()
  await openDecision()
  await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
  const operation = requestVerification.mock.calls[0][0]
  const raw = vi.mocked(api.post).mock.calls[0][1] as string
  expect(operation.context.digest).toBe(
    createHash('sha256').update(raw).digest('hex')
  )
  await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2))
  expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
})

it('keeps the hold unchanged after cancelled verification', async () => {
  requestVerification.mockResolvedValue(null)
  renderPanel()
  await openDecision()
  await waitFor(() => expect(requestVerification).toHaveBeenCalledTimes(1))
  expect(api.post).not.toHaveBeenCalled()
  expect(screen.getByRole('textbox')).toHaveValue(
    'Reviewed original reservation'
  )
})

it('does not submit a late proof after unmount', async () => {
  let finish: (value: { proof_token: string }) => void = () => {}
  requestVerification.mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      })
  )
  const { unmount } = renderPanel()
  await openDecision()
  await waitFor(() => expect(requestVerification).toHaveBeenCalledTimes(1))
  unmount()
  await act(async () => {
    finish({ proof_token: 'late-proof' })
    await Promise.resolve()
  })
  expect(api.post).not.toHaveBeenCalled()
})

it('isolates a pending proof after the current account changes', async () => {
  let finish: (value: { proof_token: string }) => void = () => {}
  requestVerification.mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      })
  )
  renderPanel()
  await openDecision()
  await waitFor(() => expect(requestVerification).toHaveBeenCalledTimes(1))
  await act(async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'other', role: 100 })
    finish({ proof_token: 'old-account-proof' })
    await Promise.resolve()
  })
  expect(api.post).not.toHaveBeenCalled()
  expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
})

it('keeps a recently submitted provider request inside its deadline', async () => {
  vi.mocked(api.get).mockResolvedValue(
    respond({
      items: [
        { ...submission, reconciliation_available_at: '2099-01-01T00:00:00Z' },
      ],
    })
  )
  renderPanel()
  fireEvent.click(
    await screen.findByRole('button', { name: /gcache:create:opaque-fixture/ })
  )
  fireEvent.change(
    screen.getByRole('textbox', { name: 'Reconciliation reason' }),
    { target: { value: 'Reviewed' } }
  )
  expect(
    screen.getByRole('button', { name: 'Verify and release original hold' })
  ).toBeDisabled()
  expect(requestVerification).not.toHaveBeenCalled()
  expect(api.post).not.toHaveBeenCalled()
})

it('lets the administrator cancel the decision without requesting proof', async () => {
  renderPanel()
  fireEvent.click(
    await screen.findByRole('button', { name: /gcache:create:opaque-fixture/ })
  )
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
  )
  expect(requestVerification).not.toHaveBeenCalled()
  expect(api.post).not.toHaveBeenCalled()
})

it('bounds the reason by UTF-8 bytes before requesting verification', async () => {
  renderPanel()
  fireEvent.click(
    await screen.findByRole('button', { name: /gcache:create:opaque-fixture/ })
  )
  fireEvent.change(
    screen.getByRole('textbox', { name: 'Reconciliation reason' }),
    {
      target: { value: '中'.repeat(171) },
    }
  )
  expect(
    screen.getByRole('button', { name: 'Verify and release original hold' })
  ).toBeDisabled()
  expect(requestVerification).not.toHaveBeenCalled()
})

it('preserves the decision after a submission error without replaying it', async () => {
  const error = new Error('submission result unknown')
  vi.mocked(api.post).mockRejectedValue(error)
  renderPanel()
  await openDecision()
  await waitFor(() => expect(handleServerError).toHaveBeenCalledWith(error))
  expect(await screen.findByRole('textbox')).toHaveValue(
    'Reviewed original reservation'
  )
  expect(api.post).toHaveBeenCalledTimes(1)
  expect(requestVerification).toHaveBeenCalledTimes(1)
})
