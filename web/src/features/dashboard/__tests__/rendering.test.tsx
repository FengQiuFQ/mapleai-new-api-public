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
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as DashboardRoute } from '@/routes/_authenticated/dashboard/$section'
import { useAuthStore } from '@/stores/auth-store'

import { Dashboard } from '..'
import { DASHBOARD_CHART_PREFERENCES_STORAGE_KEY } from '../constants'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

let queryClient: QueryClient
const getAnimationsDescriptor = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'getAnimations'
)

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
})

afterAll(() => {
  if (getAnimationsDescriptor) {
    Object.defineProperty(
      HTMLElement.prototype,
      'getAnimations',
      getAnimationsDescriptor
    )
  } else {
    Reflect.deleteProperty(HTMLElement.prototype, 'getAnimations')
  }
})

async function renderDashboard(role: number) {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'fixture-user', role })
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const dashboard = createRoute({
    getParentRoute: () => authenticated,
    path: '/dashboard/$section',
    beforeLoad: DashboardRoute.options.beforeLoad as (context: {
      params: { section: string }
    }) => void,
    component: Dashboard,
  })
  const router = createRouter({
    routeTree: root.addChildren([authenticated.addChildren([dashboard])]),
    history: createMemoryHistory({ initialEntries: ['/dashboard/models'] }),
  })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await act(() => router.load())
  await screen.findByRole('button', { name: 'Preferences' })
  return router
}

beforeEach(() => {
  localStorage.clear()
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url === '/api/data/perf-metrics/summary' ? { models: [] } : [],
    },
  }))
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  useAuthStore.getState().auth.reset()
  localStorage.clear()
})

describe('dashboard rendering', () => {
  it('keeps working model controls without redundant section tabs for users', async () => {
    await renderDashboard(ROLE.USER)
    expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('tab', { name: 'User Analytics' })
    ).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Preferences' }))
    expect(
      await screen.findByRole('dialog', { name: 'Model Analytics Defaults' })
    ).toBeVisible()
    await userEvent.click(
      screen.getByRole('combobox', { name: 'Default range' })
    )
    await userEvent.click(await screen.findByRole('option', { name: '7 Days' }))
    await userEvent.click(
      screen.getByRole('button', { name: 'Save Preferences' })
    )
    expect(
      JSON.parse(
        localStorage.getItem(DASHBOARD_CHART_PREFERENCES_STORAGE_KEY) ?? '{}'
      )
    ).toEqual(expect.objectContaining({ defaultTimeRangeDays: 7 }))

    await userEvent.click(screen.getByRole('button', { name: 'Filter' }))
    expect(
      await screen.findByRole('dialog', { name: 'Model Analytics Filters' })
    ).toBeVisible()
    expect(
      screen.queryByRole('textbox', { name: 'Username' })
    ).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '7 Days' }))
    await userEvent.click(screen.getByRole('button', { name: 'Apply Filters' }))
    await waitFor(() =>
      expect(api.get).toHaveBeenCalledWith('/api/data/self', {
        params: expect.objectContaining({ default_time: 'day' }),
      })
    )
  })

  it('keeps admin Models and Users navigation and applies model filters', async () => {
    const router = await renderDashboard(ROLE.ADMIN)
    expect(
      screen.getByRole('tab', { name: 'Model Call Analytics' })
    ).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('tab', { name: 'User Analytics' })).toBeVisible()
    expect(screen.queryByRole('tab', { name: /flow/i })).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Filter' }))
    await userEvent.type(
      await screen.findByRole('textbox', { name: 'Username' }),
      'report-user'
    )
    await userEvent.click(screen.getByRole('button', { name: '7 Days' }))
    await userEvent.click(screen.getByRole('button', { name: 'Apply Filters' }))
    await waitFor(() =>
      expect(api.get).toHaveBeenCalledWith('/api/data', {
        params: expect.objectContaining({
          default_time: 'day',
          username: 'report-user',
        }),
      })
    )

    await userEvent.click(screen.getByRole('tab', { name: 'User Analytics' }))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/dashboard/users')
    )
    expect(
      screen.queryByRole('button', { name: 'Preferences' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Filter' })
    ).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('tab', { name: 'Model Call Analytics' })
    )
    expect(
      await screen.findByRole('button', { name: 'Preferences' })
    ).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Filter' })).toBeEnabled()
  })
})
