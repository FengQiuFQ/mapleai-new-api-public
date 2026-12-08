import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { prepareCaptureAction, submitCaptureAction } from '../capture-api'
import { RequestCapturePanel } from '../components/request-capture-panel'

const { requestVerification } = vi.hoisted(() => ({ requestVerification: vi.fn() }))
vi.mock('@/features/auth/secure-verification/hooks/use-secure-verification', () => ({
  useSecureVerification: () => ({ requestVerification, dialogProps: {} }),
}))
vi.mock('@/features/auth/secure-verification/components/secure-verification-dialog', () => ({
  SecureVerificationDialog: () => null,
}))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))

const taskId = 'f47ac10b-58cc-4372-a567-0e02b2c3d479'
const recordId = '21ec2020-3aea-4069-a2dd-08002b30309d'
const task = { id: taskId, target_type: 'user', target_id: 1, target_name: 'fixture', status: 'stopped', requests: 1, partial: 0, skipped: 0, bytes: 100 }
const record = { id: recordId, request_id: 'request-fixture', status: 502, parts: [{ name: 'client_request.txt', stage: 'client_request', bytes: 100 }], bytes: 100 }
const configuration = {
  configuration: { enabled: false, id1_diagnostic_enabled: false, diagnostic_user_ids: [], quota_mib: 1024, retention_days: 7, revision: 1 },
  instance_id: 'instance-fixture', storage_ready: true, stats: { used_bytes: 100, active_requests: 0 },
}
const operation = { scope: 'ops.capture', context: { action: 'content', task_id: taskId, record_id: recordId, part: 'client_request.txt', offset: 0, digest: 'a'.repeat(64) } }

function respond<T>(data: T) { return { data: { success: true, data } } }
function renderPanel() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } })
  const view = render(<QueryClientProvider client={client}><RequestCapturePanel /></QueryClientProvider>)
  return { client, ...view }
}
function mockMetadata() {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/config')) return respond(configuration)
    if (url.endsWith('/tasks')) return respond({ items: [task], has_more: false, stats: configuration.stats })
    if (url.endsWith('/records')) return respond({ items: [record], has_more: false })
    if (url.endsWith(recordId)) return respond(record)
    if (url.includes('/content/')) return respond({ text: 'fixture-private-prompt', next_offset: 22, has_more: false })
    throw new Error(`Unexpected fixture URL ${url}`)
  })
  vi.spyOn(api, 'post').mockResolvedValue(respond(operation))
}

beforeEach(() => { vi.restoreAllMocks(); requestVerification.mockReset(); requestVerification.mockResolvedValue({ proof_token: 'fixture-proof' }) })
afterEach(() => vi.restoreAllMocks())

it('prepares and submits exactly the same configuration bytes with the instance and one-use proof', async () => {
  const raw = '{"enabled":true,"quota_mib":128,"retention_days":2,"revision":1}'
  const post = vi.spyOn(api, 'post').mockResolvedValue(respond(operation))
  const put = vi.spyOn(api, 'put').mockResolvedValue(respond(configuration))
  await prepareCaptureAction({ action: 'configure' }, raw)
  await submitCaptureAction('instance-fixture', { action: 'configure' }, raw, 'proof')
  expect(post.mock.calls[0][1]).toBe(raw)
  expect(put.mock.calls[0][1]).toBe(raw)
  expect(put.mock.calls[0][2]?.headers).toMatchObject({ 'X-Capture-Instance': 'instance-fixture', 'X-Security-Proof': 'proof' })
})

it('keeps capture disabled by default and does not retain payload previews in query or mutation caches', async () => {
  mockMetadata()
  const { client } = renderPanel()
  await screen.findByText('fixture')
  expect(screen.getByRole('button', { name: 'Start capture' })).toBeDisabled()
  fireEvent.click(screen.getByText('fixture'))
  fireEvent.click(await screen.findByText('request-fixture'))
  fireEvent.click(await screen.findByRole('button', { name: 'client_request · 100 B' }))
  expect(await screen.findByText('fixture-private-prompt')).toBeInTheDocument()
  expect(requestVerification).toHaveBeenCalledWith(operation)
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  expect(JSON.stringify(client.getQueryCache().getAll().map((query) => query.state.data))).not.toContain('fixture-private-prompt')
})

it('does not submit a body read after verification is cancelled', async () => {
  mockMetadata(); requestVerification.mockResolvedValue(null)
  renderPanel()
  fireEvent.click(await screen.findByText('fixture'))
  fireEvent.click(await screen.findByText('request-fixture'))
  fireEvent.click(await screen.findByRole('button', { name: 'client_request · 100 B' }))
  await waitFor(() => expect(requestVerification).toHaveBeenCalledTimes(1))
  expect(vi.mocked(api.get).mock.calls.some(([url]) => url.includes('/content/'))).toBe(false)
})

it('does not open late verification when the capture panel unmounts during prepare', async () => {
  mockMetadata()
  let resolvePrepare: (value: ReturnType<typeof respond>) => void = () => {}
  vi.mocked(api.post).mockImplementation(() => new Promise((resolve) => { resolvePrepare = resolve }))
  const { unmount } = renderPanel()
  await screen.findByText('fixture')
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
  await waitFor(() => expect(api.post).toHaveBeenCalled())
  unmount()
  await act(async () => { resolvePrepare(respond(operation)); await Promise.resolve() })
  expect(requestVerification).not.toHaveBeenCalled()
})

it('removes private content when hidden and partitions capture metadata across root actors', async () => {
  mockMetadata()
  useAuthStore.getState().auth.setUser({ id: 1, username: 'fixture-root', role: 100 })
  const { client } = renderPanel()
  fireEvent.click(await screen.findByText('fixture'))
  fireEvent.click(await screen.findByText('request-fixture'))
  fireEvent.click(await screen.findByRole('button', { name: 'client_request · 100 B' }))
  await screen.findByText('fixture-private-prompt')
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
  act(() => { document.dispatchEvent(new Event('visibilitychange')) })
  expect(screen.queryByText('fixture-private-prompt')).not.toBeInTheDocument()
  visibility.mockRestore()
  act(() => { useAuthStore.getState().auth.setUser({ id: 2, username: 'second-root', role: 100 }) })
  await waitFor(() => expect(client.getQueryCache().getAll().some((query) => String(query.queryKey[1]).startsWith('2:'))).toBe(true))
})
