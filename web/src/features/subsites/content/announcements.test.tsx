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
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import type { SubsiteFormAction } from '../components/action-form'
import {
  AnnouncementAudienceDialog,
  AnnouncementReadStatusDialog,
} from './announcement-audience'
import { serializeAnnouncementAudience } from './announcement-audience-model'
import { SubsiteAnnouncements } from './announcements'
import type { Announcement } from './types'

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
      </section>
    ) : null,
}))

const announcement: Announcement = {
  id: 17,
  revision: 4,
  title: 'Published notice',
  content: '<img src=x onerror="alert(1)"><script>private()</script>',
  status: 'active',
  notify_mode: 'popup',
  updated_at: '2026-12-07T10:00:00Z',
  targeting: {
    any_of: [
      {
        all_of: [
          { type: 'balance', operator: 'gte', value: -500000 },
          { type: 'subscription', operator: 'in', groups: ['gpt-route'] },
        ],
      },
      { all_of: [{ type: 'balance', operator: 'eq', value: 0 }] },
    ],
  },
}

function wrapper({ children }: { children: ReactNode }) {
  return (
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {children}
    </QueryClientProvider>
  )
}

beforeEach(() => {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'owner', role: 1 })
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})
afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('renders announcement bodies as text and preserves targeting when editing content', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: [announcement], total: 1, page: 1, page_size: 20 },
    },
  })
  const opened: SubsiteFormAction[] = []
  const actions = {
    busy: false,
    run: vi.fn(),
    open: (form: SubsiteFormAction) => {
      opened.push(form)
    },
    confirm: vi.fn(),
  }
  const view = render(<SubsiteAnnouncements active actions={actions} />, {
    wrapper,
  })
  expect(await screen.findByText(announcement.content)).toBeInTheDocument()
  expect(view.container.querySelector('img, script')).toBeNull()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Edit' }))
  expect(opened).toHaveLength(1)
  const action = opened[0].build({
    title: 'Updated',
    content: 'Updated content',
    status: 'active',
    notify_mode: 'popup',
    starts_at: '',
    ends_at: '',
  })
  expect(action).toMatchObject({
    method: 'put',
    path: '/subsite-admin/announcements/17',
    body: { revision: 4, title: 'Updated', targeting: announcement.targeting },
  })
})

it('keeps OR and AND sets, negative quota thresholds and canonical subscription routes when saving audience', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        items: [
          {
            id: 1,
            route: 'gpt-route',
            display_name: 'GPT display',
            enabled: true,
          },
        ],
      },
    },
  })
  const run = vi.fn().mockResolvedValue(true)
  const close = vi.fn()
  render(
    <AnnouncementAudienceDialog row={announcement} run={run} onClose={close} />,
    { wrapper }
  )
  await screen.findByText('GPT display')
  expect(screen.getAllByRole('group')).toHaveLength(2)
  expect(
    screen.getAllByRole('spinbutton', { name: 'Balance threshold' })[0]
  ).toHaveValue(-1)
  expect(screen.getByRole('checkbox', { name: 'GPT display' })).toBeChecked()
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(run).toHaveBeenCalledTimes(1))
  expect(run.mock.calls[0][0]).toMatchObject({
    method: 'put',
    path: '/subsite-admin/announcements/17',
    body: { revision: 4, targeting: announcement.targeting },
  })
  expect(JSON.stringify(run.mock.calls[0][0])).not.toContain('GPT display')
  expect(close).toHaveBeenCalledTimes(1)
})

it('rejects empty sets, display labels used as routes, nonfinite thresholds and unsafe quota values', () => {
  expect(serializeAnnouncementAudience([], [])).toEqual({ any_of: [] })
  expect(() => serializeAnnouncementAudience([[]], [])).toThrow(
    'Invalid announcement audience'
  )
  expect(() =>
    serializeAnnouncementAudience(
      [
        [
          {
            type: 'subscription',
            operator: 'in',
            groups: ['GPT display'],
            value: '',
          },
        ],
      ],
      ['gpt-route']
    )
  ).toThrow('Select an available subscription group.')
  for (const value of ['', 'NaN', 'Infinity', '1e40']) {
    expect(() =>
      serializeAnnouncementAudience(
        [[{ type: 'balance', operator: 'gte', value, groups: [] }]],
        []
      )
    ).toThrow('Enter a valid balance threshold.')
  }
})

it('keeps the audience dialog open when the real mutation fails', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: [{ route: 'gpt-route', display_name: 'GPT display' }] },
    },
  })
  const close = vi.fn()
  const run = vi.fn().mockResolvedValue(false)
  render(
    <AnnouncementAudienceDialog row={announcement} run={run} onClose={close} />,
    { wrapper }
  )
  await screen.findByText('GPT display')
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(run).toHaveBeenCalledTimes(1))
  expect(close).not.toHaveBeenCalled()
  expect(
    screen.getByRole('dialog', { name: 'Announcement audience' })
  ).toBeInTheDocument()
})

it('reads report pages and resets to page one when searching for a user', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => ({
    data: {
      success: true,
      data: {
        items: [
          {
            user_id: url.includes('p=2') ? 42 : 7,
            username: url.includes('p=2')
              ? 'Last user'
              : '<script>user</script>',
            quota: 500000,
            eligible: true,
            read_at: null,
          },
        ],
        total: 21,
        page: url.includes('p=2') ? 2 : 1,
        page_size: 20,
      },
    },
  }))
  const view = render(
    <AnnouncementReadStatusDialog row={announcement} onClose={vi.fn()} />,
    { wrapper }
  )
  expect(
    await screen.findByText('<script>user</script> (#7)')
  ).toBeInTheDocument()
  expect(view.container.querySelector('script')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Next' }))
  expect(await screen.findByText('Last user (#42)')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled()
  fireEvent.change(
    screen.getByRole('textbox', { name: 'Search by user ID or username' }),
    { target: { value: '42' } }
  )
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/subsite-admin/announcements/17/read-status?p=1&page_size=20&search=42',
      { signal: expect.any(AbortSignal) }
    )
  )
})
