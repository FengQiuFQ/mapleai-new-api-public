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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { Profile } from '../index'
import type { UserProfile } from '../types'

const profile: UserProfile = {
  id: 42,
  username: 'alice',
  display_name: 'Alice',
  role: 1,
  group: 'default',
  email: 'alice@example.com',
  quota: 1000000,
  used_quota: 0,
  request_count: 7,
  status: 1,
  aff_count: 0,
  aff_quota: 0,
  aff_history_quota: 0,
  created_time: 0,
  setting: JSON.stringify({
    notify_type: 'email',
    quota_warning_threshold: 500000,
  }),
}

type PageOptions = {
  /** Fragment the page is opened with, without the leading # */
  fragment?: string
  checkinEnabled?: boolean
  sidebarSettings?: boolean
}

function renderPage(options: PageOptions = {}) {
  window.history.replaceState(null, '', `/profile#${options.fragment ?? ''}`)
  useAuthStore.getState().auth.setUser({
    ...profile,
    permissions: { sidebar_settings: options.sidebarSettings ?? true },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {
    checkin_enabled: options.checkinEnabled ?? false,
  })
  return render(
    <QueryClientProvider client={client}>
      <Profile />
    </QueryClientProvider>
  )
}

function tab(name: string): HTMLElement {
  return screen.getByRole('tab', { name })
}

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/self') {
      return { data: { success: true, data: profile } }
    }
    if (url.startsWith('/api/user/checkin?month=')) {
      return {
        data: {
          success: true,
          data: {
            enabled: true,
            stats: {
              checked_in_today: false,
              total_checkins: 3,
              total_quota: 0,
              records: [],
            },
          },
        },
      }
    }
    if (url === '/api/user/access_tokens/catalog') {
      return { data: { success: true, data: { groups: [], max_tokens: 10 } } }
    }
    if (url === '/api/user/access_tokens') {
      return { data: { success: true, data: { items: [] } } }
    }
    return { data: { success: true, data: [] } }
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
  window.history.replaceState(null, '', '/')
  vi.restoreAllMocks()
})

describe('profile tabs', () => {
  it('opening the page without a fragment selects Basic Info and shows the account summary', async () => {
    renderPage()

    const panel = await screen.findByRole('tabpanel')
    expect(await within(panel).findByText('@alice')).toBeVisible()
    expect(within(panel).getByText('alice@example.com')).toBeVisible()
    expect(
      within(panel).getByRole('button', { name: 'Copy user ID' })
    ).toBeVisible()
    expect(tab('Basic Info')).toHaveAttribute('aria-selected', 'true')
    expect(screen.getAllByRole('tabpanel')).toHaveLength(1)
  })

  it('the tabs follow the account layout: basic, sign-in, security, notifications', async () => {
    renderPage({ sidebarSettings: false })
    await screen.findByText('@alice')

    expect(screen.getAllByRole('tab').map((item) => item.textContent)).toEqual([
      'Basic Info',
      'Sign-in methods',
      'Account security',
      'Notifications',
    ])
  })

  it('choosing Notifications replaces the summary with the form and moves the selection', async () => {
    const user = userEvent.setup()
    renderPage()
    await screen.findByText('@alice')

    await user.click(tab('Notifications'))

    expect(
      await screen.findByRole('button', { name: 'Save Settings' })
    ).toBeVisible()
    expect(tab('Notifications')).toHaveAttribute('aria-selected', 'true')
    expect(tab('Basic Info')).toHaveAttribute('aria-selected', 'false')
    expect(screen.queryByText('@alice')).not.toBeInTheDocument()
  })

  it('choosing a tab records it in the URL fragment', async () => {
    const user = userEvent.setup()
    renderPage()
    await screen.findByText('@alice')

    await user.click(tab('Sidebar'))

    expect(window.location.hash).toBe('#sidebar')
  })

  it('a fragment naming a tab reopens that tab', async () => {
    renderPage({ fragment: 'notifications' })

    expect(
      await screen.findByRole('button', { name: 'Save Settings' })
    ).toBeVisible()
    expect(tab('Notifications')).toHaveAttribute('aria-selected', 'true')
  })

  it('a fragment naming a tab that is not offered falls back to Basic Info', async () => {
    renderPage({ fragment: 'check-in', checkinEnabled: false })

    expect(await screen.findByText('@alice')).toBeVisible()
    expect(tab('Basic Info')).toHaveAttribute('aria-selected', 'true')
  })

  it('an account that cannot configure the sidebar is not offered the Sidebar tab', async () => {
    renderPage({ sidebarSettings: false })
    await screen.findByText('@alice')

    expect(screen.queryByRole('tab', { name: 'Sidebar' })).toBeNull()
    expect(screen.getAllByRole('tab')).toHaveLength(4)
  })

  it('the Daily Check-in tab is offered only while check-in is enabled', async () => {
    const disabled = renderPage({ checkinEnabled: false })
    await screen.findByText('@alice')
    expect(screen.queryByRole('tab', { name: 'Daily Check-in' })).toBeNull()
    disabled.unmount()

    const user = userEvent.setup()
    renderPage({ checkinEnabled: true })
    await user.click(tab('Daily Check-in'))

    expect(
      await screen.findByRole('button', { name: 'Check in now' })
    ).toBeEnabled()
    expect(tab('Daily Check-in')).toHaveAttribute('aria-selected', 'true')
  })

  it('the arrow keys move focus along the tab row and Enter selects the focused tab', async () => {
    const user = userEvent.setup()
    renderPage({ fragment: 'notifications' })
    await screen.findByRole('button', { name: 'Save Settings' })

    tab('Notifications').focus()
    await user.keyboard('{ArrowRight}')
    expect(tab('Sidebar')).toHaveFocus()
    expect(tab('Notifications')).toHaveAttribute('aria-selected', 'true')

    await user.keyboard('{Enter}')

    await waitFor(() =>
      expect(tab('Sidebar')).toHaveAttribute('aria-selected', 'true')
    )
  })

  it('saving a new display name sends only that name', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = userEvent.setup()
    renderPage()
    const field = await screen.findByLabelText('Display name')

    await user.clear(field)
    await user.type(field, 'Alicia')
    await user.click(screen.getByRole('button', { name: 'Update profile' }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith(
        '/api/user/self',
        { display_name: 'Alicia' },
        expect.anything()
      )
    )
  })
})

describe('daily check-in card', () => {
  it('marks today in the calendar as the current date', async () => {
    const user = userEvent.setup()
    renderPage({ checkinEnabled: true })
    await user.click(tab('Daily Check-in'))
    await screen.findByText('Total check-ins')

    const today = screen
      .getAllByRole('button')
      .filter((button) => button.getAttribute('aria-current') === 'date')

    expect(today).toHaveLength(1)
    expect(today[0]).toHaveTextContent(String(new Date().getDate()))
  })
})
