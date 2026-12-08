import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { SmallRequestPanel } from '../components/small-request-panel'
import { prepareSmallAction, submitSmallAction } from '../small-api'

const { requestVerification, success } = vi.hoisted(() => ({
  requestVerification: vi.fn(),
  success: vi.fn(),
}))
vi.mock(
  '@/features/auth/secure-verification/hooks/use-secure-verification',
  () => ({
    useSecureVerification: () => ({ requestVerification, dialogProps: {} }),
  })
)
vi.mock(
  '@/features/auth/secure-verification/components/secure-verification-dialog',
  () => ({ SecureVerificationDialog: () => null })
)
vi.mock('sonner', () => ({ toast: { success, error: vi.fn() } }))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))
const config = {
  enabled: false,
  ready: true,
  revision: 4,
  retention_hours: 24,
  input_token_limit: 1000,
  request_bytes: 16384,
  response_bytes: 262144,
  stored_bytes_limit: 4294967296,
}
const record = {
  id: 8,
  user_id: 11,
  api_key_id: 12,
  model: 'fixture-model',
  status: 200,
  first_seen: '',
  last_seen: '',
  expires_at: '',
  repeat_count: 3,
  input_tokens: 999,
  output_tokens: 2,
  actual_cost: '0.01',
  raw_bytes: 100,
  omitted_responses: 0,
  request_ids: ['fixture-request'],
  data: { method: 'POST', path: '/v1/responses', replay_reasons: [] },
}
const detail = {
  record,
  request_headers: { 'content-type': ['application/json'] },
  request_body: 'fixture-private-prompt',
  responses: [
    {
      fingerprint: 'fixture-response',
      repeat_count: 3,
      headers: {},
      body: 'fixture-private-response',
      data: { status: 200, partial: false, replay_reasons: [] },
    },
  ],
  curl: 'curl https://example.invalid',
}
const operation = {
  scope: 'ops.small',
  context: { action: 'detail', record_id: 8, digest: 'a'.repeat(64) },
}
function respond<T>(data: T) {
  return { data: { success: true, data } }
}
function fixture() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <SmallRequestPanel />
    </QueryClientProvider>
  )
  return { client, ...view }
}
beforeEach(() => {
  vi.restoreAllMocks()
  success.mockReset()
  requestVerification
    .mockReset()
    .mockResolvedValue({ proof_token: 'fixture-proof' })
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'fixture-root', role: 100 })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/config')) return respond(config)
    if (url.endsWith('/stats')) {
      return respond({
        requests: 3,
        records: 1,
        duplicates: 2,
        stored_bytes: 100,
        stored_limit_bytes: 4294967296,
        skipped: {},
        ready: true,
        quota_full: false,
      })
    }
    if (url.endsWith('/records')) {
      return respond({ items: [record], has_more: false })
    }
    if (url.endsWith('/records/8')) return respond(detail)
    throw new Error(`Unexpected fixture URL ${url}`)
  })
  vi.spyOn(api, 'post').mockResolvedValue(respond(operation))
})
it('binds the exact configuration bytes and record identity to one-use proof and cancellation', async () => {
  const raw = '{"enabled":true,"revision":4}'
  const put = vi.spyOn(api, 'put').mockResolvedValue(respond(config))
  const controller = new AbortController()
  await prepareSmallAction({ action: 'configure' }, raw, controller.signal)
  await submitSmallAction(
    { action: 'configure' },
    raw,
    'proof',
    controller.signal
  )
  expect(api.post).toHaveBeenCalledWith('/api/ops-center/small/prepare', raw, {
    params: { action: 'configure' },
    headers: { 'Content-Type': 'application/json' },
    signal: controller.signal,
  })
  expect(put).toHaveBeenCalledWith('/api/ops-center/small/config', raw, {
    headers: {
      'Content-Type': 'application/json',
      'X-Security-Proof': 'proof',
    },
    signal: controller.signal,
  })
  await submitSmallAction(
    { action: 'detail', record_id: 8 },
    '',
    'proof',
    controller.signal
  )
  expect(api.get).toHaveBeenLastCalledWith('/api/ops-center/small/records/8', {
    headers: {
      'Content-Type': 'application/json',
      'X-Security-Proof': 'proof',
    },
    signal: controller.signal,
  })
})
it('does not accept an API failure envelope as an exported diagnostic record', async () => {
  const body = Object.assign(new Blob(), {
    text: async () =>
      JSON.stringify({ success: false, message: 'fixture proof expired' }),
  })
  vi.mocked(api.get).mockResolvedValue({ data: body })
  await expect(
    submitSmallAction({ action: 'export', record_id: 8 }, '', 'proof')
  ).rejects.toThrow('complete record')
})
it('shows metadata without private body and opens verified content outside query and mutation caches', async () => {
  const { client } = fixture()
  await screen.findByText('fixture-model')
  expect(screen.queryByText('fixture-private-prompt')).not.toBeInTheDocument()
  expect(
    vi.mocked(api.get).mock.calls.some(([url]) => url.endsWith('/records/8'))
  ).toBe(false)
  fireEvent.click(
    screen.getByRole('button', { name: 'View retained request 8' })
  )
  expect(await screen.findByText(/fixture-private-prompt/)).toBeInTheDocument()
  expect(requestVerification).toHaveBeenCalledWith(operation)
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  expect(
    JSON.stringify(
      client
        .getQueryCache()
        .getAll()
        .map((query) => query.state.data)
    )
  ).not.toContain('fixture-private-prompt')
})
it('does not read private content when verification is cancelled', async () => {
  requestVerification.mockResolvedValue(null)
  fixture()
  fireEvent.click(
    await screen.findByRole('button', { name: 'View retained request 8' })
  )
  await waitFor(() => expect(requestVerification).toHaveBeenCalledTimes(1))
  expect(
    vi.mocked(api.get).mock.calls.some(([url]) => url.endsWith('/records/8'))
  ).toBe(false)
})
it('retires a pending prepare on a session change and partitions metadata by actor', async () => {
  let resolve: (value: unknown) => void = () => {}
  vi.mocked(api.post).mockImplementation(
    () =>
      new Promise((done) => {
        resolve = done
      })
  )
  const { client } = fixture()
  fireEvent.click(
    await screen.findByRole('button', { name: 'View retained request 8' })
  )
  await waitFor(() => expect(api.post).toHaveBeenCalledTimes(1))
  const signal = vi.mocked(api.post).mock.calls[0][2]?.signal
  act(() => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'second-root', role: 100 })
  })
  await act(async () => {
    resolve(respond(operation))
    await Promise.resolve()
  })
  expect(signal?.aborted).toBe(true)
  expect(requestVerification).not.toHaveBeenCalled()
  await waitFor(() =>
    expect(
      client
        .getQueryCache()
        .getAll()
        .some((query) => String(query.queryKey[1]).startsWith('2:'))
    ).toBe(true)
  )
})
it('drops private content when the page is hidden and does not replay an uncertain write', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockRejectedValue(new Error('fixture transport unknown'))
  fixture()
  fireEvent.click(
    await screen.findByRole('button', { name: 'View retained request 8' })
  )
  await screen.findByText(/fixture-private-prompt/)
  const visibility = vi
    .spyOn(document, 'visibilityState', 'get')
    .mockReturnValue('hidden')
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'))
  })
  expect(screen.queryByText(/fixture-private-prompt/)).not.toBeInTheDocument()
  visibility.mockRestore()
  fireEvent.click(
    screen.getByRole('button', { name: 'Enable small request retention' })
  )
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  await act(async () => {
    await Promise.resolve()
  })
  expect(put).toHaveBeenCalledTimes(1)
  expect(success).not.toHaveBeenCalled()
})
