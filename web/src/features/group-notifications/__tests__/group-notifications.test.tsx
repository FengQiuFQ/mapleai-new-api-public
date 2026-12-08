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
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getGroupNotifications,
  setGroupSubscription,
  updateGroupNotificationPreferences,
  type GroupNotifications,
} from '../api'
import {
  GroupNotificationSettings,
  GroupWatchButton,
} from '../group-watch-button'
import { useGroupNotifications } from '../use-group-notifications'

const scope = vi.hoisted(() => ({ actor: '[9,0,"initial"]' }))
vi.mock('@/hooks/use-actor-scope', () => ({ useActorScope: () => scope.actor }))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, data?: { group?: string }) =>
      key.replace('{{group}}', data?.group ?? ''),
  }),
}))
vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (
    selector: (state: { auth: { user: { id: number } } }) => unknown
  ) => selector({ auth: { user: { id: 9 } } }),
}))
vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))
vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}))

const data: GroupNotifications = {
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
let client: QueryClient
function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}
beforeEach(() => {
  scope.actor = '[9,0,"initial"]'
  vi.clearAllMocks()
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: structuredClone(data) },
  })
})
afterEach(() => {
  client.clear()
  vi.restoreAllMocks()
})

describe('group notification API contracts', () => {
  it('carries arbitrary public group names in JSON or encoded query data', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const remove = vi
      .spyOn(api, 'delete')
      .mockResolvedValue({ data: { success: true } })
    const group = 'GPT / special%_!'
    await setGroupSubscription(group, true)
    expect(put).toHaveBeenCalledWith('/api/group-notifications/subscriptions', {
      group,
    })
    await setGroupSubscription(group, false)
    const query = new URL(
      remove.mock.calls[0]?.[0] ?? '',
      'http://fixture.test'
    ).searchParams
    expect(query.get('group')).toBe(group)
  })

  it('preserves explicit false preferences and cancellation signals', async () => {
    const signal = new AbortController().signal
    await getGroupNotifications(signal)
    expect(api.get).toHaveBeenCalledWith('/api/group-notifications', { signal })
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: { ...data.preferences, enabled: false } },
    })
    expect(
      (await updateGroupNotificationPreferences({ enabled: false })).enabled
    ).toBe(false)
    expect(put).toHaveBeenCalledWith('/api/group-notifications/preferences', {
      enabled: false,
    })
  })
})

describe('group follow interactions', () => {
  it('uses the persisted preferences and leaves missing destinations disabled', async () => {
    const missingDestinations = {
      ...data,
      preferences: { ...data.preferences, email: false },
      channels: { email: false, bark: false },
    }
    vi.mocked(api.get).mockResolvedValue({
      data: { success: true, data: missingDestinations },
    })
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: true,
        data: { ...missingDestinations.preferences, enabled: false },
      },
    })
    render(<GroupNotificationSettings />, { wrapper })
    fireEvent.click(
      screen.getByRole('button', { name: 'Notification preferences' })
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Group notifications',
    })
    await waitFor(() =>
      expect(
        within(dialog).getByRole('switch', { name: 'Email' })
      ).toHaveAttribute('aria-disabled', 'true')
    )
    expect(
      within(dialog).getByRole('switch', { name: 'Bark' })
    ).toHaveAttribute('aria-disabled', 'true')
    expect(
      within(dialog).getByText(
        'Email alerts go to your account email. Bark uses your profile notification settings.'
      )
    ).toBeVisible()
    fireEvent.click(
      within(dialog).getByRole('switch', {
        name: 'Receive group notifications',
      })
    )
    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/group-notifications/preferences', {
        enabled: false,
      })
    )
    await waitFor(() =>
      expect(
        within(dialog).getByRole('switch', { name: 'Price changes' })
      ).toHaveAttribute('aria-disabled', 'true')
    )
  })

  it('renders the persisted follow state and toggles the bell accessibly', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    render(<GroupWatchButton group='gpt' label='GPT' />, { wrapper })
    const bell = await screen.findByRole('button', { name: 'Follow GPT' })
    await waitFor(() => expect(bell).toBeEnabled())
    expect(bell).toHaveAttribute('aria-pressed', 'false')
    fireEvent.click(bell)
    await waitFor(() =>
      expect(put).toHaveBeenCalledWith(
        '/api/group-notifications/subscriptions',
        { group: 'gpt' }
      )
    )
    expect(
      await screen.findByRole('button', { name: 'Unfollow GPT' })
    ).toHaveAttribute('aria-pressed', 'true')
  })

  it('rolls back only the failed group while another group remains followed', async () => {
    let fail: (reason: Error) => void = () => {}
    vi.spyOn(api, 'put').mockImplementation((url, body) => {
      if (
        url.endsWith('/subscriptions') &&
        (body as { group: string }).group === 'failing'
      ) {
        return new Promise((_resolve, reject) => {
          fail = reject
        })
      }
      return Promise.resolve({ data: { success: true } })
    })
    const first = renderHook(() => useGroupNotifications(), { wrapper })
    const second = renderHook(() => useGroupNotifications(), { wrapper })
    await waitFor(() => expect(first.result.current.query.isSuccess).toBe(true))
    act(() => {
      first.result.current.subscriptions.mutate({
        group: 'failing',
        subscribed: true,
      })
    })
    await waitFor(() =>
      expect(first.result.current.query.data?.subscriptions).toContainEqual({
        group: 'failing',
      })
    )
    await act(() =>
      second.result.current.subscriptions.mutateAsync({
        group: 'successful',
        subscribed: true,
      })
    )
    act(() => fail(new Error('fixture failure')))
    await waitFor(() =>
      expect(first.result.current.subscriptions.isError).toBe(true)
    )
    expect(first.result.current.query.data?.subscriptions).toEqual([
      { group: 'successful' },
    ])
  })

  it('cancels an older preference read before saving a new value', async () => {
    client.setQueryData(
      ['group-notifications', scope.actor],
      structuredClone(data)
    )
    let finishRead: (value: unknown) => void = () => {}
    vi.mocked(api.get).mockImplementation(
      () =>
        new Promise((resolve) => {
          finishRead = resolve
        })
    )
    vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: { ...data.preferences, enabled: false } },
    })
    const hook = renderHook(() => useGroupNotifications(), { wrapper })
    act(() => {
      void hook.result.current.query.refetch()
    })
    await act(() =>
      hook.result.current.preferences.mutateAsync({ enabled: false })
    )
    act(() => finishRead({ data: { success: true, data } }))
    await waitFor(() =>
      expect(hook.result.current.query.data?.preferences.enabled).toBe(false)
    )
  })
  it('refreshes a saved Bark destination on remount even while its cache is fresh', async () => {
    client.setQueryData(
      ['group-notifications', scope.actor],
      structuredClone(data)
    )
    vi.mocked(api.get).mockResolvedValue({
      data: {
        success: true,
        data: { ...data, channels: { ...data.channels, bark: true } },
      },
    })
    const hook = renderHook(() => useGroupNotifications(), { wrapper })
    await waitFor(() =>
      expect(hook.result.current.query.data?.channels.bark).toBe(true)
    )
    expect(api.get).toHaveBeenCalledWith('/api/group-notifications', {
      signal: expect.any(AbortSignal),
    })
  })

  it('cancels a read begun during preference save before publishing the saved value', async () => {
    let finishSave: (value: unknown) => void = () => {}
    let finishRead: (value: unknown) => void = () => {}
    vi.spyOn(api, 'put').mockImplementation(
      () =>
        new Promise((resolve) => {
          finishSave = resolve
        })
    )
    const hook = renderHook(() => useGroupNotifications(), { wrapper })
    await waitFor(() => expect(hook.result.current.query.isSuccess).toBe(true))
    act(() => hook.result.current.preferences.mutate({ enabled: false }))
    await waitFor(() => expect(api.put).toHaveBeenCalled())
    vi.mocked(api.get).mockImplementation(
      () =>
        new Promise((resolve) => {
          finishRead = resolve
        })
    )
    act(() => {
      void hook.result.current.query.refetch()
    })
    await waitFor(() =>
      expect(
        client.getQueryState(['group-notifications', scope.actor])?.fetchStatus
      ).toBe('fetching')
    )
    act(() =>
      finishSave({
        data: { success: true, data: { ...data.preferences, enabled: false } },
      })
    )
    await waitFor(() =>
      expect(hook.result.current.preferences.isSuccess).toBe(true)
    )
    act(() => finishRead({ data: { success: true, data } }))
    await waitFor(() =>
      expect(hook.result.current.query.data?.preferences.enabled).toBe(false)
    )
    render(<GroupNotificationSettings />, { wrapper })
    vi.mocked(api.get).mockResolvedValue({
      data: {
        success: true,
        data: { ...data, preferences: { ...data.preferences, enabled: false } },
      },
    })
    fireEvent.click(
      screen.getByRole('button', { name: 'Notification preferences' })
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Group notifications',
    })
    await waitFor(() =>
      expect(
        within(dialog).getByRole('switch', {
          name: 'Receive group notifications',
        })
      ).toHaveAttribute('aria-checked', 'false')
    )
  })
})

describe('notification tenant and session lifecycles', () => {
  it('aborts an old tenant read and never inherits its late data in a new session', async () => {
    let finishRead: (value: unknown) => void = () => {}
    let firstSignal: AbortSignal | undefined
    vi.mocked(api.get)
      .mockImplementationOnce((_url, options) => {
        firstSignal = options?.signal as AbortSignal
        return new Promise((resolve) => {
          finishRead = resolve
        })
      })
      .mockResolvedValue({
        data: {
          success: true,
          data: { ...data, subscriptions: [{ group: 'tenant-b' }] },
        },
      })
    const hook = renderHook(() => useGroupNotifications(), { wrapper })
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(1))
    scope.actor = '[9,2,"initial"]'
    hook.rerender()
    await waitFor(() =>
      expect(hook.result.current.query.data?.subscriptions).toEqual([
        { group: 'tenant-b' },
      ])
    )
    expect(firstSignal?.aborted).toBe(true)
    act(() =>
      finishRead({
        data: {
          success: true,
          data: { ...data, subscriptions: [{ group: 'old-tenant' }] },
        },
      })
    )
    expect(hook.result.current.query.data?.subscriptions).toEqual([
      { group: 'tenant-b' },
    ])
    vi.mocked(api.get).mockResolvedValue({ data: { success: true, data } })
    scope.actor = '[9,2,"replacement-session"]'
    hook.rerender()
    await waitFor(() =>
      expect(hook.result.current.query.data?.subscriptions).toEqual([])
    )
    expect(api.get).toHaveBeenCalledTimes(3)
  })

  it('does not publish a late preference save or toast into another tenant', async () => {
    let finishSave: (value: unknown) => void = () => {}
    vi.spyOn(api, 'put').mockImplementation(
      () =>
        new Promise((resolve) => {
          finishSave = resolve
        })
    )
    const hook = renderHook(() => useGroupNotifications(), { wrapper })
    await waitFor(() => expect(hook.result.current.query.isSuccess).toBe(true))
    act(() => hook.result.current.preferences.mutate({ enabled: false }))
    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
    scope.actor = '[9,2,"another-session"]'
    hook.rerender()
    await waitFor(() =>
      expect(hook.result.current.query.data?.preferences.enabled).toBe(true)
    )
    await act(async () =>
      finishSave({
        data: { success: true, data: { ...data.preferences, enabled: false } },
      })
    )
    expect(hook.result.current.query.data?.preferences.enabled).toBe(true)
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('isolates a late subscription failure even after returning to the same actor', async () => {
    let failSave: (error: Error) => void = () => {}
    vi.spyOn(api, 'put').mockImplementation(
      () =>
        new Promise((_resolve, reject) => {
          failSave = reject
        })
    )
    const hook = renderHook(() => useGroupNotifications(), { wrapper })
    await waitFor(() => expect(hook.result.current.query.isSuccess).toBe(true))
    act(() =>
      hook.result.current.subscriptions.mutate({
        group: 'confirmed',
        subscribed: true,
      })
    )
    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
    scope.actor = '[9,2,"another-session"]'
    hook.rerender()
    await waitFor(() => expect(hook.result.current.query.isSuccess).toBe(true))
    vi.mocked(api.get).mockResolvedValue({
      data: {
        success: true,
        data: { ...data, subscriptions: [{ group: 'confirmed' }] },
      },
    })
    scope.actor = '[9,0,"initial"]'
    hook.rerender()
    await waitFor(() =>
      expect(hook.result.current.query.data?.subscriptions).toEqual([
        { group: 'confirmed' },
      ])
    )
    await act(async () => failSave(new Error('old request failed')))
    expect(hook.result.current.query.data?.subscriptions).toEqual([
      { group: 'confirmed' },
    ])
    expect(handleServerError).not.toHaveBeenCalled()
  })
})
