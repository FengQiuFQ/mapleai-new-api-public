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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { SidebarProvider } from '@/components/ui/sidebar'
import { SELF_BALANCE_QUERY_KEY } from '@/hooks/use-live-balance'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { SidebarBalanceCard } from '../sidebar-balance-card'

let serverQuota = 500000
const clients: QueryClient[] = []

beforeEach(() => {
  serverQuota = 500000
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }))
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'alice', role: 1, quota: serverQuota })
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/self') {
      return { data: { success: true, data: { quota: serverQuota } } }
    }
    if (url === '/api/data/self') {
      return { data: { success: true, data: [] } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
})

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

async function renderCard() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute({
    component: () => (
      <SidebarProvider>
        <SidebarBalanceCard />
      </SidebarProvider>
    ),
  })
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  const view = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { ...view, client }
}

function balanceCard() {
  return screen.getByRole('link', { name: /Balance/ })
}

describe('sidebar balance synchronization ring', () => {
  it('initial loading keeps the balance visible and marks the card busy until fresh', async () => {
    let finish!: (value: { data: unknown }) => void
    const response = new Promise<{ data: unknown }>((resolve) => {
      finish = resolve
    })
    vi.mocked(api.get).mockImplementation(async (url: string) => {
      if (url === '/api/user/self') return response
      if (url === '/api/data/self') {
        return { data: { success: true, data: [] } }
      }
      throw new Error(`Unexpected GET ${url}`)
    })
    await renderCard()

    expect(await screen.findByText('Balance')).toBeVisible()
    expect(balanceCard()).toHaveAttribute('aria-busy', 'true')
    expect(balanceCard()).toHaveAttribute('data-sync', 'loading')
    expect(balanceCard()).toHaveAttribute('href', '/wallet?section=topup')
    await act(async () => {
      finish({ data: { success: true, data: { quota: serverQuota } } })
      await response
    })
    await waitFor(() =>
      expect(balanceCard()).toHaveAttribute('data-sync', 'fresh')
    )
    expect(balanceCard()).toHaveAttribute('aria-busy', 'false')
  })

  it('a successful refresh updates the session and returns to the live ring', async () => {
    const { client } = await renderCard()
    await waitFor(() =>
      expect(balanceCard()).toHaveAttribute('data-sync', 'fresh')
    )

    serverQuota = 750000
    await act(async () => {
      await client.invalidateQueries({ queryKey: SELF_BALANCE_QUERY_KEY })
    })

    await waitFor(() =>
      expect(useAuthStore.getState().auth.user?.quota).toBe(750000)
    )
    await waitFor(() =>
      expect(balanceCard()).toHaveAttribute('data-sync', 'fresh')
    )
    expect(balanceCard()).toHaveAttribute('aria-busy', 'false')
  })

  it('a failed refresh preserves the last balance and stops claiming a live balance', async () => {
    const { client } = await renderCard()
    await waitFor(() =>
      expect(balanceCard()).toHaveAttribute('data-sync', 'fresh')
    )
    const confirmedText = balanceCard().textContent
    vi.mocked(api.get).mockRejectedValueOnce(new Error('Refresh failed'))

    await act(async () => {
      await client.invalidateQueries({ queryKey: SELF_BALANCE_QUERY_KEY })
    })

    await waitFor(() =>
      expect(balanceCard()).toHaveAttribute('data-sync', 'failed')
    )
    expect(balanceCard()).toHaveAttribute('aria-busy', 'false')
    expect(balanceCard().textContent).toBe(confirmedText)
    expect(useAuthStore.getState().auth.user?.quota).toBe(500000)
  })
})
