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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { ServiceStatus } from '..'
import type { ServiceStatusData, ServiceStatusGroup } from '../types'

const windowStart = 1789387200
const step = 3600
const notificationData = {
  subscriptions: [],
  preferences: {
    enabled: true,
    price_changes: true,
    availability: true,
    email: true,
    bark: false,
  },
  channels: { email: true, bark: false },
  delivery_summary: {},
}

function group(
  name: string,
  requests: number,
  successes: number
): ServiceStatusGroup {
  return {
    group: name,
    request_count: requests,
    success_count: successes,
    avg_latency_ms: requests > 0 ? 1500 : null,
    avg_ttft_ms: null,
    buckets: [
      {
        start: windowStart,
        request_count: requests,
        success_count: successes,
        avg_latency_ms: requests > 0 ? 1500 : null,
        avg_ttft_ms: null,
      },
    ],
  }
}

function statusData(groups: ServiceStatusGroup[]): ServiceStatusData {
  const requests = groups.reduce((sum, item) => sum + item.request_count, 0)
  const successes = groups.reduce((sum, item) => sum + item.success_count, 0)
  return {
    range: '24h',
    step_seconds: step,
    bucket_seconds: step,
    window_start: windowStart,
    window_end: windowStart + 1800,
    overall: {
      request_count: requests,
      success_count: successes,
      avg_latency_ms: requests > 0 ? 1500 : null,
      avg_ttft_ms: null,
    },
    groups,
  }
}

let client: QueryClient
let getSpy: ReturnType<typeof vi.spyOn>

function mockStatus(responses: Array<ServiceStatusData | Error>) {
  const queue = [...responses]
  getSpy.mockImplementation(async (url: string) => {
    if (url === '/api/group-notifications') {
      return {
        data: { success: true, data: notificationData },
      }
    }
    if (url === '/api/user/self/groups') {
      return {
        data: {
          success: true,
          data: {
            'line-b': {
              desc: 'Fast line',
              ratio: 1.5,
              platform: 'openai',
              free_fast_enabled: true,
            },
            'line-a': {
              desc: 'Claude route',
              ratio: 0.4,
              platform: 'anthropic',
            },
          },
        },
      }
    }
    const next = queue.length > 1 ? queue.shift() : queue[0]
    if (next instanceof Error) throw next
    return { data: { success: true, data: next } }
  })
}

function renderPage(onRangeChange = vi.fn()) {
  render(
    <QueryClientProvider client={client}>
      <ServiceStatus range='24h' onRangeChange={onRangeChange} />
    </QueryClientProvider>
  )
  return onRangeChange
}

beforeEach(() => {
  useAuthStore.getState().auth.reset()
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  getSpy = vi.spyOn(api, 'get')
})

afterEach(() => {
  client.clear()
  getSpy.mockRestore()
})

describe('ServiceStatus page', () => {
  it('uses the 24-hour availability totals while keeping recent health, first token and history', async () => {
    const row = group('line-b', 1, 1)
    row.current = { ...row.buckets[0], p50_ttft_ms: 137 }
    const report = statusData([row])
    row.availability = { request_count: 4, success_count: 3 }
    report.availability = { request_count: 10, success_count: 8 }
    mockStatus([report])
    renderPage()

    const card = (
      await screen.findByRole('heading', { level: 4, name: 'line-b' })
    ).closest('[data-slot="card"]') as HTMLElement
    expect(within(card).getByText('75%')).toBeVisible()
    expect(screen.getByText('80%')).toBeVisible()
    expect(within(card).getByText('Healthy')).toBeVisible()
    expect(within(card).getByText('137ms')).toBeVisible()
    const records = within(card).getAllByRole('listitem')
    expect(records).toHaveLength(1)
    expect(records[0]).toHaveAccessibleName(/Healthy.*100%/)
  })

  it('leaves empty rolling availability unknown instead of using recent history', async () => {
    const row = group('line-b', 1, 1)
    row.current = { ...row.buckets[0], p50_ttft_ms: 137 }
    row.availability = { request_count: 0, success_count: 0 }
    const report = statusData([row])
    report.availability = { request_count: 0, success_count: 0 }
    mockStatus([report])
    renderPage()

    const card = (
      await screen.findByRole('heading', { level: 4, name: 'line-b' })
    ).closest('[data-slot="card"]') as HTMLElement
    const availability = within(card).getByText(
      '24-hour availability'
    ).parentElement
    expect(availability).toHaveTextContent('—')
    expect(within(card).getByText('Healthy')).toBeVisible()
    expect(within(card).getByText('137ms')).toBeVisible()
    expect(
      within(card).getByRole('listitem', { name: /Healthy.*100%/ })
    ).toBeVisible()
  })

  it('labels partial availability as unstable in both the card and history', async () => {
    const row = group('line-b', 3, 2)
    row.current = { ...row.buckets[0] }
    mockStatus([statusData([row])])
    renderPage()

    const card = (
      await screen.findByRole('heading', { level: 4, name: 'line-b' })
    ).closest('[data-slot="card"]') as HTMLElement
    expect(within(card).getByText('66.67%')).toBeVisible()
    expect(
      within(card).getByText('Unstable').closest('[data-slot="status-badge"]')
    ).toHaveClass('text-(--service-unstable)')
    expect(
      within(card).getByRole('listitem', { name: /Unstable/ })
    ).toHaveClass('bg-(--service-unstable)')
    expect(within(card).queryByText('Down')).not.toBeInTheDocument()
  })

  it('aligns matching card sections even when model monitoring is empty or disabled', async () => {
    const rows = ['line-b', 'empty-checks', 'unchecked'].map((name) =>
      group(name, 1, 1)
    )
    rows[0].quality_enabled = true
    rows[0].quality_history = [
      { event_id: 'check-pass', checked_at: windowStart, status: 'healthy' },
    ]
    rows[1].quality_enabled = true
    rows[2].quality_enabled = false
    const report = statusData(rows)
    report.coverage_kind = 'active_probes'
    mockStatus([report])
    renderPage()

    const heading = await screen.findByRole('heading', {
      level: 4,
      name: 'line-b',
    })
    const card = heading.closest('[data-slot="card"]') as HTMLElement
    const item = card.parentElement as HTMLElement
    expect(item).toHaveClass('grid-rows-subgrid', 'row-span-5')
    expect(card).toHaveClass('grid-rows-subgrid', 'row-span-5')
    expect(
      within(card).getByRole('list', { name: /Status history of/ })
        .parentElement
    ).toHaveClass('row-start-4', 'self-start')
    expect(
      within(card).getByRole('region', {
        name: 'Real-time model integrity monitoring',
      })
    ).toHaveClass('row-start-5', 'self-start')

    const empty = screen
      .getByRole('heading', { name: 'empty-checks' })
      .closest('[data-slot="card"]') as HTMLElement
    expect(
      within(empty).getByText('No completed model identification results yet')
    ).toBeVisible()
    const unchecked = screen
      .getByRole('heading', { name: 'unchecked' })
      .closest('[data-slot="card"]') as HTMLElement
    expect(
      within(unchecked).queryByRole('region', {
        name: 'Real-time model integrity monitoring',
      })
    ).not.toBeInTheDocument()
  })

  it('rounds raw first-token milliseconds to two decimal seconds in cards and history', async () => {
    const row = group('line-b', 1, 1)
    row.buckets[0].p50_ttft_ms = 1237
    mockStatus([statusData([row])])
    renderPage()

    const card = (
      await screen.findByRole('heading', { level: 4, name: 'line-b' })
    ).closest('[data-slot="card"]') as HTMLElement
    expect(within(card).getByText('1.24s')).toBeVisible()
    expect(
      within(card).getByRole('listitem', { name: /First token 1\.24s/ })
    ).toBeVisible()
  })

  it('shows the latest 30 measured records without gaps and keeps failed checks', async () => {
    const row = group('line-b', 39, 38)
    row.buckets = Array.from({ length: 80 }, (_, index) => ({
      start: windowStart + index * 60,
      request_count: index % 2 === 0 ? 1 : 0,
      success_count: index % 2 === 0 && index !== 70 ? 1 : 0,
      aggregated: index !== 76,
      avg_latency_ms: null,
      avg_ttft_ms: null,
      p50_ttft_ms: index % 2 === 0 ? index : null,
    }))
    row.current = row.buckets[79]
    const report = statusData([row])
    report.coverage_kind = 'active_probes'
    report.step_seconds = 60
    report.window_end = windowStart + 80 * 60
    mockStatus([report])
    renderPage()

    const card = (
      await screen.findByRole('heading', { level: 4, name: 'line-b' })
    ).closest('[data-slot="card"]') as HTMLElement
    const history = within(card).getByRole('list', {
      name: 'Status history of line-b, oldest first',
    })
    const records = within(history).getAllByRole('listitem')
    expect(records).toHaveLength(30)
    expect(within(card).getByText('Recent 30 records')).toBeVisible()
    expect(records[0]).toHaveAccessibleName(/First token 18ms/)
    expect(records[29]).toHaveAccessibleName(/First token 78ms/)
    expect(
      within(history).getByRole('listitem', { name: /Down, Availability 0%/ })
    ).toBeVisible()
    expect(
      within(history).queryByRole('listitem', {
        name: /No data|First token 76ms/,
      })
    ).not.toBeInTheDocument()
    expect(within(card).getByText('No data')).toBeVisible()
  })

  it('shows hybrid metrics and automatic refresh without customer traffic', async () => {
    const row = group('line-b', 1, 1)
    row.current = {
      request_count: 1,
      success_count: 1,
      minimum_sample: 1,
      p50_ttft_ms: 100,
      avg_latency_ms: 250,
      avg_ttft_ms: 100,
    }
    row.quality_enabled = true
    row.quality_history = [
      {
        event_id: 'check-pass',
        checked_at: windowStart,
        status: 'healthy',
        method: 'numeric',
      },
    ]
    const report = statusData([row])
    report.coverage_kind = 'hybrid'
    report.probe_interval_seconds = 180
    mockStatus([report])
    renderPage()
    expect(
      await screen.findByText(
        'Live requests first · idle checks every 180 seconds'
      )
    ).toBeVisible()
    const card = screen
      .getByRole('heading', { level: 4, name: 'line-b' })
      .closest('[data-slot="card"]') as HTMLElement
    expect(within(card).getByText('100ms')).toBeVisible()
    expect(within(card).getByText('24-hour availability')).toBeVisible()
    expect(within(card).getByText('First token')).toBeVisible()
    expect(within(card).queryByText('Cache hit rate')).not.toBeInTheDocument()
    expect(within(card).queryByText('P50 latency')).not.toBeInTheDocument()
    expect(within(card).getByText('Refresh in 180s')).toBeVisible()
    expect(
      within(card).getByRole('button', { name: /Model matches/ })
    ).toBeVisible()
    expect(
      screen.queryByText('Measured on live requests')
    ).not.toBeInTheDocument()
  })
  it('shows a loading skeleton until the first response arrives', () => {
    getSpy.mockImplementation(() => new Promise(() => undefined))
    renderPage()

    expect(screen.getByRole('status', { name: 'Loading...' })).toBeVisible()
  })

  it('requests the selected range and organizes channels under their configured provider', async () => {
    mockStatus([statusData([group('line-a', 0, 0), group('line-b', 10, 10)])])
    renderPage()

    const cards = await screen.findAllByRole('heading', { level: 4 })
    expect(cards.map((heading) => heading.textContent)).toEqual([
      'line-a',
      'line-b',
    ])
    expect(
      document.querySelectorAll('[data-slot="free-fast-availability"]')
    ).toHaveLength(1)
    expect(
      screen.getByRole('heading', { name: 'Claude · Anthropic', level: 3 })
    ).toBeVisible()
    expect(
      screen.getByRole('heading', { name: 'GPT · OpenAI', level: 3 })
    ).toBeVisible()
    expect(getSpy).toHaveBeenCalledWith(
      '/api/service-status',
      expect.objectContaining({
        params: { range: '24h' },
        signal: expect.any(AbortSignal),
      })
    )
  })

  it('renders genuine p50 facts and never substitutes the historical average', async () => {
    const row = group('line-b', 10, 10)
    Object.assign(row.buckets[0], {
      p50_latency_ms: 250,
      p50_ttft_ms: 100,
      latency_sample_count: 10,
      ttft_sample_count: 10,
      avg_latency_ms: 9200,
      avg_ttft_ms: 8800,
    })
    mockStatus([statusData([row])])
    renderPage()
    const card = (
      await screen.findByRole('heading', { level: 4, name: 'line-b' })
    ).closest('[data-slot="card"]') as HTMLElement
    expect(within(card).getByText('First token')).toBeVisible()
    expect(within(card).getByText('100ms')).toBeVisible()
    expect(within(card).getByText('24-hour availability')).toBeVisible()
    expect(within(card).getByText('First token')).toBeVisible()
    expect(within(card).queryByText('Cache hit rate')).not.toBeInTheDocument()
    expect(within(card).queryByText('P50 latency')).not.toBeInTheDocument()
    expect(within(card).queryByText(/250ms/)).not.toBeInTheDocument()
    expect(within(card).queryByText(/9.2s|8.8s/)).not.toBeInTheDocument()
    expect(
      within(card).queryByText(/requests|latency samples|first-token samples/i)
    ).not.toBeInTheDocument()
  })

  it('isolates a pending previous tenant response from the current account', async () => {
    let resolveOld: (value: unknown) => void = () => undefined
    let calls = 0
    getSpy.mockImplementation((url: string) => {
      if (url === '/api/group-notifications') {
        return Promise.resolve({
          data: { success: true, data: notificationData },
        })
      }
      if (url === '/api/user/self/groups') {
        return Promise.resolve({ data: { success: true, data: {} } })
      }
      if (url !== '/api/service-status') {
        throw new Error(`Unexpected GET ${url}`)
      }
      calls++
      if (calls === 1) {
        return new Promise((resolve) => {
          resolveOld = resolve
        })
      }
      return Promise.resolve({
        data: {
          success: true,
          data: statusData([group('current-tenant', 1, 1)]),
        },
      })
    })
    renderPage()
    await act(async () => {
      useAuthStore
        .getState()
        .auth.setUser({ id: 77, subsite_id: 7, username: 'tenant', role: 1 })
    })
    expect(
      await screen.findByRole('heading', { name: 'current-tenant', level: 4 })
    ).toBeVisible()
    await act(async () => {
      resolveOld({
        data: { success: true, data: statusData([group('old-tenant', 1, 1)]) },
      })
    })
    expect(
      screen.queryByRole('heading', { name: 'old-tenant', level: 4 })
    ).not.toBeInTheDocument()
  })

  it('labels each group with its health and the group description', async () => {
    mockStatus([statusData([group('line-a', 0, 0), group('line-b', 10, 10)])])
    renderPage()

    const card = (
      await screen.findByRole('heading', { level: 4, name: 'line-b' })
    ).closest('[data-slot="card"]') as HTMLElement
    expect(within(card).getByText('Healthy')).toBeVisible()
    expect(
      within(card).getByText('Healthy').closest('[data-slot="status-badge"]')
    ).toHaveClass('text-(--service-healthy)')
    expect(await within(card).findByText('Fast line')).toBeVisible()
    expect(within(card).getByText('1.5x')).toBeVisible()
  })

  it('keeps no-traffic channels visible with an explicit no-data state', async () => {
    mockStatus([statusData([group('line-a', 0, 0)])])
    renderPage()

    expect(
      await screen.findByText('No traffic in this period yet')
    ).toBeVisible()
    expect(
      screen.getByRole('heading', { level: 4, name: 'line-a' })
    ).toBeVisible()
    expect(screen.getByText('No data')).toBeVisible()
    const card = screen
      .getByRole('heading', { level: 4, name: 'line-a' })
      .closest('[data-slot="card"]') as HTMLElement
    expect(within(card).queryByRole('list')).not.toBeInTheDocument()
  })

  it('shows the no-groups state when the account can use no group', async () => {
    mockStatus([statusData([])])
    renderPage()

    expect(await screen.findByText('No groups available')).toBeVisible()
  })

  it('shows the no-groups state when every status group is hidden', async () => {
    mockStatus([statusData([group('line-a', 4, 4)])])
    client.setQueryData(['user-groups', '[0,0,""]'], {
      success: true,
      data: { 'line-a': { platform: 'anthropic', ratio: 1, hidden: true } },
    })
    renderPage()

    expect(await screen.findByText('No groups available')).toBeVisible()
    expect(screen.getByText('No groups are currently displayed.')).toBeVisible()
    expect(screen.queryByRole('heading', { level: 4 })).not.toBeInTheDocument()
  })

  it('shows an error with a retry that loads the report', async () => {
    const user = userEvent.setup()
    mockStatus([new Error('offline'), statusData([group('line-b', 4, 4)])])
    renderPage()

    expect(
      await screen.findByText('Could not load service status')
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Retry' }))

    expect(
      await screen.findByRole('heading', { level: 4, name: 'line-b' })
    ).toBeVisible()
  })

  it('reports a range change from the range tabs', async () => {
    const user = userEvent.setup()
    mockStatus([statusData([group('line-b', 4, 4)])])
    const onRangeChange = renderPage()

    await user.click(screen.getByRole('tab', { name: '7 days' }))

    expect(onRangeChange).toHaveBeenCalledWith('7d')
  })
})

it('refreshes the current report with the refresh button', async () => {
  const user = userEvent.setup()
  mockStatus([
    statusData([group('line-b', 4, 4)]),
    statusData([group('line-b', 5, 0)]),
  ])
  renderPage()
  await screen.findByRole('heading', { level: 4, name: 'line-b' })
  await user.click(
    screen.getByRole('button', { name: 'Refresh channel status' })
  )
  expect(await screen.findByText('Down')).toBeVisible()
})
