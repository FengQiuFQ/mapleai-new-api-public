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

import { useAnnouncements } from '@/features/dashboard/hooks/use-status-data'
import { useSubsiteAnnouncementRead } from '@/features/subsites/hooks/use-subsite-announcements'
import { useNotifications } from '@/hooks/use-notifications'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

const tenantMessage = {
  id: 17,
  revision: 2,
  title: 'Targeted notice',
  content: 'Tenant text',
  notify_mode: 'silent',
  updated_at: '2026-12-07T14:00:00Z',
  read_at: null as string | null,
}

function identity(id = 7, subsiteID = 9) {
  useAuthStore.getState().auth.setUser({
    id,
    username: `fixture-${id}`,
    role: 1,
    subsite_id: subsiteID,
  })
}
function context() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  client.setQueryData(['status'], {
    announcements_enabled: true,
    announcements: [
      { id: 17, content: 'Main notice' },
      { id: 99, content: 'Public tenant projection', scope: 'subsite' },
    ],
  })
  const wrapper = (props: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
  return { client, wrapper }
}
afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('loads eligible tenant announcements and replaces the public projection without hiding main notices', async () => {
  identity()
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [tenantMessage], total: 1 } },
  })
  const { wrapper } = context()
  const { result } = renderHook(useAnnouncements, { wrapper })
  await waitFor(() => expect(result.current.items).toHaveLength(2))
  expect(result.current.items[0]).toMatchObject({
    id: 17,
    scope: 'subsite',
    plain_text: true,
    title: 'Targeted notice',
  })
  expect(result.current.items[1].content).toBe('Main notice')
  expect(get).toHaveBeenCalledWith(
    '/api/user/subsite-announcements',
    expect.objectContaining({ params: { p: 1, page_size: 20 } })
  )
})

it('opening the timeline leaves tenant notices unread until the server acknowledges the exact notice', async () => {
  identity()
  let readAt: string | null = null
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: String(url).includes('subsite-announcements')
      ? {
          success: true,
          data: { items: [{ ...tenantMessage, read_at: readAt }], total: 1 },
        }
      : { success: true, data: '' },
  }))
  const post = vi.spyOn(api, 'post').mockImplementation(async () => {
    readAt = '2026-12-07T14:01:00Z'
    return { data: { success: true, data: { id: 17, read_at: readAt } } }
  })
  const { wrapper } = context()
  const { result } = renderHook(
    () => ({
      notifications: useNotifications(),
      read: useSubsiteAnnouncementRead(),
    }),
    { wrapper }
  )
  await waitFor(() =>
    expect(
      result.current.notifications.announcements.some(
        (row) => row.scope === 'subsite'
      )
    ).toBe(true)
  )
  act(() => result.current.notifications.openPopover('announcements'))
  expect(result.current.notifications.unreadAnnouncementsCount).toBe(1)
  expect(post).not.toHaveBeenCalled()
  await act(async () => {
    await result.current.read.markRead(17)
  })
  expect(post).toHaveBeenCalledWith(
    '/api/user/subsite-announcements/17/read',
    undefined,
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  await waitFor(() =>
    expect(result.current.notifications.unreadAnnouncementsCount).toBe(0)
  )
})

it('an account switch hides the old tenant list while the new identity request is pending', async () => {
  identity()
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({
      data: { success: true, data: { items: [tenantMessage], total: 1 } },
    })
    .mockImplementation(() => new Promise(() => undefined))
  const { wrapper } = context()
  const { result } = renderHook(useAnnouncements, { wrapper })
  await waitFor(() =>
    expect(result.current.items.some((row) => row.scope === 'subsite')).toBe(
      true
    )
  )
  act(() => identity(8, 10))
  expect(result.current.items.map((row) => row.content)).toEqual([
    'Main notice',
  ])
})

it('main-site users do not call the tenant announcement API', () => {
  identity(7, 0)
  const get = vi.spyOn(api, 'get')
  const { wrapper } = context()
  const { result } = renderHook(useAnnouncements, { wrapper })
  expect(result.current.items[0].content).toBe('Main notice')
  expect(get).not.toHaveBeenCalled()
})
