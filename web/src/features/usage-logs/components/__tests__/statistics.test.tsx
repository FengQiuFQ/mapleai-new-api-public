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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import { getLogStats } from '../../api'
import { CommonLogsStats } from '../common-logs-stats'

const search = vi.hoisted(() => ({
  value: { page: 1, pageSize: 20, startTime: 100000, endTime: 200000 },
}))
vi.mock('@tanstack/react-router', () => ({
  getRouteApi: () => ({ useSearch: () => search.value }),
}))
vi.mock('../../api', () => ({ getLogStats: vi.fn(), getUserLogStats: vi.fn() }))
vi.mock('../usage-logs-provider', () => ({
  useLogsViewScope: () => ({ isAdminView: true }),
  useUsageLogsContext: () => ({ sensitiveVisible: true }),
}))

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
})

describe('usage summary query', () => {
  it('keeps refresh failures in the same scope without replacing measured totals with zero', async () => {
    vi.mocked(getLogStats)
      .mockResolvedValueOnce({
        success: true,
        data: { quota: 500000, rpm: 17, tpm: 111 },
      })
      .mockResolvedValueOnce({
        success: false,
        message: 'statistics unavailable',
      })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={client}>
        <CommonLogsStats />
      </QueryClientProvider>
    )
    expect(await screen.findByText('17')).toBeVisible()
    await act(async () => {
      await client.invalidateQueries({ queryKey: ['usage-logs-stats'] })
    })
    expect(screen.getByText('17')).toBeVisible()
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent('Refresh failed')
    )
  })

  it('isolates a late previous tenant response even when the numeric user ID is the same', async () => {
    let finishOld!: (value: Awaited<ReturnType<typeof getLogStats>>) => void
    vi.mocked(getLogStats)
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            finishOld = resolve
          })
      )
      .mockResolvedValueOnce({
        success: true,
        data: { quota: 1, rpm: 29, tpm: 300 },
      })
    useAuthStore
      .getState()
      .auth.setUser({ id: 7, subsite_id: 1, username: 'first', role: 10 })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={client}>
        <CommonLogsStats />
      </QueryClientProvider>
    )
    await waitFor(() => expect(getLogStats).toHaveBeenCalled())
    await act(async () => {
      useAuthStore
        .getState()
        .auth.setUser({ id: 7, subsite_id: 2, username: 'second', role: 10 })
    })
    expect(await screen.findByText('29')).toBeVisible()
    await act(async () => {
      finishOld({ success: true, data: { quota: 1, rpm: 999, tpm: 999 } })
    })
    expect(screen.queryByText('999')).not.toBeInTheDocument()
    expect(screen.getByText('29')).toBeVisible()
  })

  it('keeps the same totals and does not repeat aggregation when only the page changes', async () => {
    vi.mocked(getLogStats).mockResolvedValue({
      success: true,
      data: { quota: 500000, rpm: 2, tpm: 10 },
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity } },
    })
    const view = () => (
      <QueryClientProvider client={client}>
        <CommonLogsStats />
      </QueryClientProvider>
    )
    const result = render(view())
    await waitFor(() => expect(screen.getByText('2')).toBeTruthy())
    const requests = vi.mocked(getLogStats).mock.calls.length
    search.value = { ...search.value, page: 2, pageSize: 50 }
    result.rerender(view())
    await waitFor(() => expect(screen.getByText('2')).toBeTruthy())
    expect(vi.mocked(getLogStats).mock.calls.length).toBe(requests)
  })

  it('shows failed statistics as unavailable rather than zero', async () => {
    vi.mocked(getLogStats).mockResolvedValue({
      success: false,
      message: 'Failed to load',
      data: { quota: 0, rpm: 0, tpm: 0 },
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={client}>
        <CommonLogsStats />
      </QueryClientProvider>
    )
    await waitFor(() =>
      expect(screen.getByRole('status').textContent).toContain('Failed to load')
    )
    expect(screen.queryByText('0')).toBeNull()
    expect(screen.getAllByText('—')).toHaveLength(3)
  })
})
