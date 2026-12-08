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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { SidebarModulesCard } from '../components/sidebar-modules-card'

const storedModules = {
  chat: { enabled: false, playground: false, chat: true },
  console: {
    enabled: true,
    detail: true,
    token: true,
    log: true,
    audit: true,
    midjourney: true,
    task: true,
  },
  personal: { enabled: true, topup: true, personal: true, security: true },
}

function renderCard() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  // No administrator override: every section, the chat area included, is on.
  client.setQueryData(['status'], { checkin_enabled: false })
  return render(
    <QueryClientProvider client={client}>
      <SidebarModulesCard />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { id: 1, sidebar_modules: JSON.stringify(storedModules) },
    },
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

describe('sidebar preferences', () => {
  it('lists the console and personal areas and leaves the chat area out', async () => {
    renderCard()

    expect(
      await screen.findByRole('switch', { name: 'Console Area' })
    ).toBeChecked()
    expect(
      screen.getByRole('switch', { name: 'Personal Center Area' })
    ).toBeChecked()
    expect(screen.queryByText('Chat Area')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('switch', { name: 'Playground' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('switch', { name: 'Chat' })
    ).not.toBeInTheDocument()
  })

  it('saving a changed entry keeps the stored chat area and the other sections as they were', async () => {
    const user = userEvent.setup()
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    renderCard()
    const usageLogs = await screen.findByRole('switch', { name: 'Usage Logs' })
    await waitFor(() => expect(api.get).toHaveBeenCalled())

    await user.click(usageLogs)
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][0]).toBe('/api/user/self')
    const body = put.mock.calls[0][1] as { sidebar_modules: string }
    expect(JSON.parse(body.sidebar_modules)).toEqual({
      ...storedModules,
      console: { ...storedModules.console, log: false },
    })
  })

  it('turning an area off disables the entries under it', async () => {
    const user = userEvent.setup()
    renderCard()
    const area = await screen.findByRole('switch', { name: 'Console Area' })

    await user.click(area)

    expect(area).not.toBeChecked()
    expect(
      screen.getByRole('switch', { name: 'Usage Logs' })
    ).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.getByRole('switch', { name: 'Wallet Management' })
    ).not.toHaveAttribute('aria-disabled', 'true')
  })
})
