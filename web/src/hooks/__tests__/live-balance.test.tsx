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
import {
  QueryClient,
  QueryClientProvider,
  useQuery,
} from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { dashboardUsageQueryOptions } from '@/features/dashboard/hooks/use-dashboard-usage'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { SELF_BALANCE_QUERY_KEY, useLiveBalance } from '../use-live-balance'

const clients: QueryClient[] = []

beforeEach(() => {
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'alice',
    role: 1,
    quota: 500000,
    used_quota: 10000,
  })
})

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

function balanceHooks() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const hook = renderHook(() => useLiveBalance(), { wrapper: Wrapper })
  return { ...hook, client, Wrapper }
}

describe('live balance query state', () => {
  it('an in-flight request keeps the confirmed balance and reports loading', async () => {
    let finish!: (value: { data: unknown }) => void
    const response = new Promise<{ data: unknown }>((resolve) => {
      finish = resolve
    })
    vi.spyOn(api, 'get').mockReturnValue(response)
    const hook = balanceHooks()
    expect(hook.result.current).toEqual({ quota: 500000, syncState: 'loading' })

    await act(async () => {
      finish({
        data: { success: true, data: { quota: 750000, used_quota: 20000 } },
      })
      await response
    })
    await waitFor(() => expect(hook.result.current.syncState).toBe('fresh'))
    expect(hook.result.current.quota).toBe(750000)
    expect(useAuthStore.getState().auth.user?.used_quota).toBe(20000)
  })

  it('a transport error preserves the confirmed balance and reports failed', async () => {
    vi.spyOn(api, 'get').mockRejectedValue(new Error('Network unavailable'))
    const hook = balanceHooks()
    await waitFor(() => expect(hook.result.current.syncState).toBe('failed'))
    expect(hook.result.current.quota).toBe(500000)
  })

  it('a business failure preserves the confirmed balance and reports failed', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: false, message: 'Balance refresh failed' },
    })
    const hook = balanceHooks()
    await waitFor(() => expect(hook.result.current.syncState).toBe('failed'))
    expect(hook.result.current.quota).toBe(500000)
  })

  it('a failed later refresh retains the last successful balance', async () => {
    const request = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { quota: 750000, used_quota: 20000 } },
    })
    const hook = balanceHooks()
    await waitFor(() => expect(hook.result.current.quota).toBe(750000))

    request.mockRejectedValueOnce(new Error('Refresh failed'))
    await act(async () => {
      await hook.client.invalidateQueries({ queryKey: SELF_BALANCE_QUERY_KEY })
    })
    await waitFor(() => expect(hook.result.current.syncState).toBe('failed'))
    expect(hook.result.current.quota).toBe(750000)
  })

  it('header and sidebar consumers share one in-flight balance request', async () => {
    let finish!: (value: { data: unknown }) => void
    const response = new Promise<{ data: unknown }>((resolve) => {
      finish = resolve
    })
    const request = vi.spyOn(api, 'get').mockReturnValue(response)
    const first = balanceHooks()
    const second = renderHook(() => useLiveBalance(), {
      wrapper: first.Wrapper,
    })
    expect(request).toHaveBeenCalledTimes(1)
    expect(second.result.current.syncState).toBe('loading')
    await act(async () => {
      finish({ data: { success: true, data: { quota: 750000 } } })
      await response
    })
    await waitFor(() => expect(second.result.current.quota).toBe(750000))
    expect(first.result.current.quota).toBe(750000)
  })

  it('switching users never applies the previous user cached balance', async () => {
    const request = vi.spyOn(api, 'get').mockResolvedValueOnce({
      data: { success: true, data: { quota: 750000 } },
    })
    const hook = balanceHooks()
    await waitFor(() => expect(hook.result.current.quota).toBe(750000))
    request.mockReturnValue(new Promise(() => undefined))

    act(() => {
      useAuthStore.getState().auth.setUser({
        id: 2,
        username: 'bob',
        role: 1,
        quota: 250000,
      })
    })

    expect(hook.result.current.quota).toBe(250000)
    expect(hook.result.current.syncState).toBe('loading')
    expect(request).toHaveBeenCalledTimes(2)
  })

  it('a previous user late response never overwrites the active balance', async () => {
    let finishPrevious!: (value: { data: unknown }) => void
    const previous = new Promise<{ data: unknown }>((resolve) => {
      finishPrevious = resolve
    })
    vi.spyOn(api, 'get')
      .mockReturnValueOnce(previous)
      .mockResolvedValue({ data: { success: true, data: { quota: 300000 } } })
    const hook = balanceHooks()
    act(() => {
      useAuthStore.getState().auth.setUser({
        id: 2,
        username: 'bob',
        role: 1,
        quota: 250000,
      })
    })
    await waitFor(() => expect(hook.result.current.quota).toBe(300000))
    await act(async () => {
      finishPrevious({ data: { success: true, data: { quota: 900000 } } })
      await previous
    })
    expect(hook.result.current.quota).toBe(300000)
    expect(useAuthStore.getState().auth.user?.id).toBe(2)
  })

  it.each([
    {
      usedQuota: 20000,
      expectedReads: 2,
      reason: 'changed spending refreshes usage once',
    },
    {
      usedQuota: 10000,
      expectedReads: 1,
      reason: 'a top-up alone keeps the usage cache',
    },
  ])('$reason across shared header and sidebar consumers', async (scenario) => {
    let serverQuota = 500000
    let serverUsedQuota = 10000
    let usageReads = 0
    vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
      if (url === '/api/user/self') {
        return {
          data: {
            success: true,
            data: { quota: serverQuota, used_quota: serverUsedQuota },
          },
        }
      }
      if (url === '/api/data/self') {
        usageReads += 1
        return { data: { success: true, data: [] } }
      }
      throw new Error(`Unexpected GET ${url}`)
    })
    const first = balanceHooks()
    renderHook(() => useLiveBalance(), { wrapper: first.Wrapper })
    const usage = renderHook(
      () => useQuery(dashboardUsageQueryOptions('24h')),
      {
        wrapper: first.Wrapper,
      }
    )
    await waitFor(() => expect(usage.result.current.isSuccess).toBe(true))
    expect(usageReads).toBe(1)

    serverQuota = 750000
    serverUsedQuota = scenario.usedQuota
    await act(async () => {
      await first.client.invalidateQueries({ queryKey: SELF_BALANCE_QUERY_KEY })
    })
    await waitFor(() => expect(first.result.current.quota).toBe(750000))
    await waitFor(() => expect(usageReads).toBe(scenario.expectedReads))
  })
})
