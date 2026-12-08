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
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import { useSubsiteResource } from '../hooks/use-subsite-resource'

const read = vi.hoisted(() => vi.fn())
vi.mock('../api', () => ({ subsiteRead: read }))

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.resetAllMocks()
})

it('separates cached owner resources and ignores a late response from another identity', async () => {
  let finishOld!: (value: { name: string }) => void
  let oldSignal: AbortSignal | undefined
  const pending = new Promise<{ name: string }>((resolve) => {
    finishOld = resolve
  })
  read
    .mockImplementationOnce((_path: string, signal?: AbortSignal) => {
      oldSignal = signal
      return pending
    })
    .mockResolvedValueOnce({ name: 'Current owner' })
  useAuthStore.getState().auth.setUser({ id: 1, username: 'first', role: 1 })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  const view = renderHook(
    () => useSubsiteResource<{ name: string }>('/subsite-admin/wallet'),
    { wrapper }
  )
  await waitFor(() => expect(read).toHaveBeenCalledTimes(1))
  act(() =>
    useAuthStore.getState().auth.setUser({ id: 2, username: 'second', role: 1 })
  )
  await waitFor(() =>
    expect(view.result.current.data?.name).toBe('Current owner')
  )
  expect(oldSignal?.aborted).toBe(true)
  await act(async () => {
    finishOld({ name: 'Private previous owner' })
    await pending
  })
  expect(view.result.current.data?.name).toBe('Current owner')
  expect(read).toHaveBeenCalledTimes(2)
})

it('does not reuse a higher-role cache after permissions change', async () => {
  read
    .mockResolvedValueOnce({ name: 'Administrator' })
    .mockResolvedValueOnce({ name: 'Member' })
  useAuthStore.getState().auth.setUser({ id: 7, username: 'same', role: 100 })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  const view = renderHook(
    () => useSubsiteResource<{ name: string }>('/subsite/mine'),
    { wrapper }
  )
  await waitFor(() =>
    expect(view.result.current.data?.name).toBe('Administrator')
  )
  act(() =>
    useAuthStore.getState().auth.setUser({ id: 7, username: 'same', role: 1 })
  )
  await waitFor(() => expect(view.result.current.data?.name).toBe('Member'))
  expect(read).toHaveBeenCalledTimes(2)
})
