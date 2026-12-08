import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { QualityAuditPanel } from '../components/quality-audit-panel'
import {
  deleteQualityPlan,
  runQualityPlan,
  saveQualityPlan,
  type QualityPlan,
} from '../quality-api'

const { success } = vi.hoisted(() => ({ success: vi.fn() }))
vi.mock('sonner', () => ({ toast: { success, error: vi.fn() } }))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))

const plan: QualityPlan = {
  id: 3,
  channel_id: 8,
  name: 'Fixture quality',
  model: 'fixture-model',
  enabled: true,
  interval_minutes: 60,
  revision: 2,
  next_run_at: 0,
  last_status: '',
  last_message: '',
  config_json: JSON.stringify({
    base_url: 'https://quality.fixture.example',
    protocol: 'auto',
    timeout: 360,
    sections: ['fingerprint'],
    stop_condition: { match: 'any', rules: [{ type: 'fingerprint_mismatch' }] },
  }),
}
function respond<T>(data: T) {
  return { data: { success: true, data } }
}
function renderPanel() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <QualityAuditPanel />
    </QueryClientProvider>
  )
  return { client, ...view }
}
beforeEach(() => {
  vi.restoreAllMocks()
  success.mockReset()
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'fixture-root', role: 100 })
  vi.spyOn(api, 'get').mockResolvedValue(respond([plan]))
})

it('sends the selected revision and cancellation to each mutation and requires server success', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue(respond(plan))
  const remove = vi
    .spyOn(api, 'delete')
    .mockResolvedValue(respond({ deleted: true }))
  const controller = new AbortController()
  await saveQualityPlan(plan, controller.signal)
  expect(post).toHaveBeenLastCalledWith(
    '/api/ops-center/quality/plans',
    { ...plan, share_credential: true },
    { signal: controller.signal }
  )
  await runQualityPlan(plan, controller.signal)
  expect(post).toHaveBeenLastCalledWith(
    '/api/ops-center/quality/plans/3/run',
    { revision: 2 },
    { signal: controller.signal }
  )
  await deleteQualityPlan(plan, controller.signal)
  expect(remove).toHaveBeenCalledWith('/api/ops-center/quality/plans/3', {
    params: { revision: 2 },
    signal: controller.signal,
  })
  post.mockResolvedValue({
    data: { success: false, message: 'fixture conflict' },
  })
  await expect(runQualityPlan(plan)).rejects.toThrow('fixture conflict')
})

it('offers typed pause rules and requires credential-sharing confirmation before saving', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue(respond(plan))
  renderPanel()
  fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))
  const save = screen.getByRole('button', { name: 'Save changes' })
  expect(save).toBeDisabled()
  expect(
    screen.queryByRole('textbox', { name: 'Stop conditions (JSON)' })
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Add condition' }))
  fireEvent.change(screen.getByLabelText('Condition 2'), {
    target: { value: 'total_score_below' },
  })
  fireEvent.change(screen.getByLabelText('Minimum score'), {
    target: { value: '45' },
  })
  fireEvent.change(screen.getByLabelText('Match conditions'), {
    target: { value: 'all' },
  })
  fireEvent.click(screen.getByRole('checkbox', { name: /Use this channel/ }))
  expect(save).toBeEnabled()
  fireEvent.click(save)
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  const body = post.mock.calls[0][1] as { config_json: string }
  expect(JSON.parse(body.config_json).stop_condition).toEqual({
    match: 'all',
    rules: [
      { type: 'fingerprint_mismatch' },
      { type: 'total_score_below', threshold: 45 },
    ],
  })
})

it('keeps section-status conditions consistent with the selected audit sections', async () => {
  renderPanel()
  fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))
  fireEvent.change(screen.getByLabelText('Condition 1'), {
    target: { value: 'section_status' },
  })
  expect(screen.getByRole('checkbox', { name: 'tools' })).toBeChecked()
  expect(screen.getByRole('checkbox', { name: 'tools' })).toBeDisabled()
  fireEvent.change(screen.getByLabelText('Section'), {
    target: { value: 'hidden' },
  })
  expect(screen.getByRole('checkbox', { name: 'hidden' })).toBeChecked()
  expect(screen.getByRole('checkbox', { name: 'hidden' })).toBeDisabled()
  expect(
    screen.getByRole('button', { name: 'Remove condition' })
  ).toBeDisabled()
})

it('aborts a retired session mutation and ignores its late completion', async () => {
  let resolvePost: (value: ReturnType<typeof respond>) => void = () => {}
  const post = vi.spyOn(api, 'post').mockImplementation(
    () =>
      new Promise((resolve) => {
        resolvePost = resolve
      })
  )
  renderPanel()
  fireEvent.click(await screen.findByRole('button', { name: 'Run now' }))
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  const signal = post.mock.calls[0][2]?.signal
  act(() =>
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'new-root', role: 100 })
  )
  expect(signal?.aborted).toBe(true)
  await act(async () => {
    resolvePost(respond({ scheduled: true }))
    await Promise.resolve()
  })
  expect(success).not.toHaveBeenCalled()
  expect(screen.getByRole('button', { name: 'Add quality plan' })).toBeEnabled()
})

it('partitions audit-history caches by browser identity', async () => {
  vi.mocked(api.get).mockImplementation(async (url) =>
    url.endsWith('/results') ? respond([]) : respond([plan])
  )
  const { client } = renderPanel()
  fireEvent.click(await screen.findByRole('button', { name: 'History' }))
  await screen.findByText('No records')
  expect(
    client
      .getQueryCache()
      .getAll()
      .some(
        (query) =>
          JSON.stringify(query.queryKey) ===
          JSON.stringify(['ops-quality-results', '1:undefined', 3])
      )
  ).toBe(true)
  act(() =>
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'new-root', role: 100 })
  )
  await screen.findByRole('button', { name: 'History' })
  fireEvent.click(screen.getByRole('button', { name: 'History' }))
  await screen.findByText('No records')
  expect(
    client
      .getQueryCache()
      .getAll()
      .some(
        (query) =>
          JSON.stringify(query.queryKey) ===
          JSON.stringify(['ops-quality-results', '2:undefined', 3])
      )
  ).toBe(true)
})
