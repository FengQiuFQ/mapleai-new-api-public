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
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import {
  useSubsiteAnnouncementRead,
  useUserSubsiteAnnouncements,
} from '../hooks/use-subsite-announcements'
import type { UserAnnouncement } from './types'
import {
  SubsiteAnnouncementPopups,
  UserSubsiteAnnouncementDialog,
} from './user-announcements'

vi.mock('@/components/dialog', () => ({
  Dialog: (props: {
    open: boolean
    title: string
    children: ReactNode
    footer?: ReactNode
    onOpenChange: (open: boolean) => void
  }) =>
    props.open ? (
      <section role='dialog' aria-label={props.title}>
        <h2>{props.title}</h2>
        {props.children}
        {props.footer}
        <button type='button' onClick={() => props.onOpenChange(false)}>
          Close dialog
        </button>
      </section>
    ) : null,
}))

const row: UserAnnouncement = {
  id: 17,
  revision: 2,
  title: 'Tenant message',
  content: '<img src=x onerror="alert(1)"><script>private()</script>',
  notify_mode: 'popup',
  updated_at: '2026-12-07T10:00:00Z',
  read_at: null,
}
const second = { ...row, id: 18, title: 'Next message', content: 'Next body' }

function deferred<T>() {
  let resolve: (value: T) => void = () => undefined
  const promise = new Promise<T>((done) => {
    resolve = done
  })
  return { promise, resolve }
}

function identity(subsiteID = 9, userID = 7) {
  useAuthStore.getState().auth.setUser({
    id: userID,
    username: `fixture-${userID}`,
    role: 1,
    subsite_id: subsiteID,
  })
}

function context() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  return { client, wrapper }
}

beforeEach(() => identity())
afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('renders popup body as plain text and Later advances without an acknowledgement', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [row, second] },
  })
  const post = vi.spyOn(api, 'post')
  const { wrapper } = context()
  const view = render(<SubsiteAnnouncementPopups />, { wrapper })
  expect(await screen.findByText(row.content)).toBeInTheDocument()
  expect(view.container.querySelector('img, script')).toBeNull()
  expect(post).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Later' }))
  expect(
    await screen.findByRole('dialog', { name: second.title })
  ).toBeInTheDocument()
  expect(post).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Close dialog' }))
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(post).not.toHaveBeenCalled()
})

it('keeps a failed acknowledgement open and does not carry that error into the next popup', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [row, second] },
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: false, message: 'Fixture acknowledgement failed' },
  })
  const { wrapper } = context()
  render(<SubsiteAnnouncementPopups />, { wrapper })
  await screen.findByRole('dialog', { name: row.title })
  fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Fixture acknowledgement failed'
  )
  expect(screen.getByRole('dialog', { name: row.title })).toBeInTheDocument()
  expect(post).toHaveBeenCalledTimes(1)
  fireEvent.click(screen.getByRole('button', { name: 'Later' }))
  expect(
    await screen.findByRole('dialog', { name: second.title })
  ).toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(post).toHaveBeenCalledTimes(1)
})

it('waits for a real acknowledgement receipt before removing the popup', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [row] },
  })
  const pending = deferred<{
    data: { success: boolean; data: { id: number; read_at: string } }
  }>()
  const post = vi.spyOn(api, 'post').mockReturnValue(pending.promise)
  const { wrapper } = context()
  render(<SubsiteAnnouncementPopups />, { wrapper })
  await screen.findByRole('dialog', { name: row.title })
  expect(post).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))
  expect(screen.getByRole('dialog', { name: row.title })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Mark as read' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Later' })).toBeDisabled()
  await act(async () => {
    pending.resolve({
      data: {
        success: true,
        data: { id: row.id, read_at: '2026-12-07T10:01:00Z' },
      },
    })
    await pending.promise
  })
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(post).toHaveBeenCalledWith(
    `/api/user/subsite-announcements/${row.id}/read`,
    undefined,
    { signal: expect.any(AbortSignal) }
  )
})

it('hides tenant popup cache when the same browser identity is reattributed to the main site', async () => {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: [row] } })
  const { wrapper } = context()
  render(<SubsiteAnnouncementPopups />, { wrapper })
  await screen.findByText(row.content)
  act(() => identity(0))
  await waitFor(() =>
    expect(screen.queryByText(row.content)).not.toBeInTheDocument()
  )
  expect(get).toHaveBeenCalledTimes(1)
})

it('keeps tenant and main-site announcement list caches separate', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: [row], total: 1, page: 1, page_size: 20 },
    },
  })
  const { wrapper } = context()
  const view = renderHook(() => useUserSubsiteAnnouncements(), { wrapper })
  await waitFor(() =>
    expect(view.result.current.data?.items[0].id).toBe(row.id)
  )
  act(() => identity(0))
  await waitFor(() => expect(view.result.current.enabled).toBe(false))
  expect(view.result.current.data).toBeUndefined()
  expect(get).toHaveBeenCalledTimes(1)
})

it.each(['user', 'tenant'] as const)(
  'retires a late read receipt after %s changes away and back',
  async (change) => {
    const pending = deferred<{
      data: { success: boolean; data: { id: number; read_at: string } }
    }>()
    const post = vi.spyOn(api, 'post').mockReturnValue(pending.promise)
    const { client, wrapper } = context()
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    const view = renderHook(() => useSubsiteAnnouncementRead(), { wrapper })
    let outcome: ReturnType<typeof view.result.current.markRead> =
      Promise.resolve(null)
    act(() => {
      outcome = view.result.current.markRead(row.id)
    })
    act(() => {
      if (change === 'tenant') identity(0)
      else identity(9, 8)
      identity()
    })
    const options = post.mock.calls[0][2]
    expect(options?.signal?.aborted).toBe(true)
    await act(async () => {
      pending.resolve({
        data: {
          success: true,
          data: { id: row.id, read_at: '2026-12-07T10:01:00Z' },
        },
      })
      expect(await outcome).toBeNull()
    })
    expect(invalidate).not.toHaveBeenCalled()
  }
)

it('detail renders plain text, preserves a failed read, and waits for explicit confirmation', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: row } })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: false, message: 'Read failed' } })
  const close = vi.fn()
  const { wrapper } = context()
  const view = render(
    <UserSubsiteAnnouncementDialog id={row.id} onClose={close} />,
    { wrapper }
  )
  expect(await screen.findByText(row.content)).toBeInTheDocument()
  expect(view.container.querySelector('img, script')).toBeNull()
  expect(post).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Mark as read' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Read failed')
  expect(close).not.toHaveBeenCalled()
})

it('does not fetch a tenant announcement detail on the main site', async () => {
  identity(0)
  const get = vi.spyOn(api, 'get')
  const { wrapper } = context()
  render(<UserSubsiteAnnouncementDialog id={row.id} onClose={vi.fn()} />, {
    wrapper,
  })
  await act(async () => undefined)
  expect(get).not.toHaveBeenCalled()
})
