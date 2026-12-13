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
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Wallet } from 'lucide-react'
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

import { actorScope } from '@/hooks/use-actor-scope'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { DashboardStatGrid } from '../components/home/stat-grid'
import { OverviewDashboard } from '../components/overview/overview-dashboard'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

let client: QueryClient
let keys: { id: number; name: string; key: string; status: number }[]
const getAnimationsDescriptor = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'getAnimations'
)

function account(id = 1, subsiteId = 0, quota = 0, requestCount = 0) {
  useAuthStore.getState().auth.setUser({
    id,
    subsite_id: subsiteId,
    username: `fixture-${id}`,
    role: 1,
    quota,
    used_quota: 1000,
    request_count: requestCount,
  })
}

async function renderOverview() {
  const root = createRootRoute({ component: Outlet })
  const overview = createRoute({
    getParentRoute: () => root,
    path: '/',
    component: OverviewDashboard,
  })
  const destinations = ['/keys', '/wallet', '/connect'].map((path) =>
    createRoute({
      getParentRoute: () => root,
      path,
      component: () => <p>{path}</p>,
    })
  )
  const router = createRouter({
    routeTree: root.addChildren([overview, ...destinations]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const rendered = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await act(() => router.load())
  return { ...rendered, router }
}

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

beforeEach(() => {
  localStorage.clear()
  account()
  keys = []
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (String(url).startsWith('/api/token/?')) {
      return {
        data: { success: true, data: { items: keys, total: keys.length } },
      }
    }
    if (url === '/api/status') {
      return {
        data: {
          success: true,
          data: {
            api_address: 'https://api.gateway.example/v1',
            server_address: 'https://console.example',
            api_info_enabled: false,
            announcements_enabled: false,
            faq_enabled: false,
            uptime_kuma_enabled: false,
          },
        },
      }
    }
    if (url === '/api/service-status') {
      return { data: { success: true, data: { overall: {}, groups: [] } } }
    }
    return { data: { success: true, data: [], vendors: [] } }
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.getState().auth.reset()
  localStorage.clear()
})

describe('dashboard setup guide', () => {
  it('wraps multi-part and long secondary hints, and hides them while loading', () => {
    const stats = [
      {
        id: 'hint',
        icon: Wallet,
        label: 'Tokens',
        value: '24',
        hint: (
          <>
            <span>Input 17</span>
            <span>{'Long hint '.repeat(30)}</span>
          </>
        ),
      },
    ]
    const { rerender } = render(<DashboardStatGrid stats={stats} />)
    const hint = screen.getByText('Input 17').parentElement
    expect(hint).toHaveClass('flex-wrap', 'wrap-anywhere')
    expect(hint).not.toHaveClass('truncate', 'whitespace-nowrap')
    rerender(<DashboardStatGrid stats={[{ ...stats[0], loading: true }]} />)
    expect(screen.queryByText('Input 17')).not.toBeInTheDocument()
  })
  it.each([
    {
      known: 2,
      standard: 2000000,
      input: 17,
      output: 7,
      cost: '$4',
      split: 'Input 17Output 7Cache 3',
    },
    {
      known: 1,
      standard: 2000000,
      input: 17,
      output: 7,
      cost: '≥$4',
      split: 'Input ≥17Output ≥7Cache 3',
    },
    {
      known: 0,
      standard: 0,
      input: 0,
      output: 0,
      cost: '—',
      split: 'Input —Output —Cache 3',
    },
  ])(
    'shows actual spending and available detail totals when $known of two requests have details',
    async (details) => {
      const get = vi.mocked(api.get).getMockImplementation()
      if (!get) {
        throw new Error('Missing API fixture')
      }
      vi.mocked(api.get).mockImplementation(async (...args) => {
        if (args[0] === '/api/data/self') {
          return {
            data: {
              success: true,
              data: [
                {
                  created_at: Math.floor(Date.now() / 1000),
                  quota: 500000,
                  standard_quota: details.standard,
                  standard_count: details.known,
                  token_split_count: details.known,
                  count: 2,
                  token_used: 24,
                  prompt_tokens: details.input,
                  completion_tokens: details.output,
                  cache_read_tokens: 3,
                },
              ],
            },
          }
        }
        return get(...args)
      })
      await renderOverview()
      await waitFor(() =>
        expect(screen.getByText('Balance').closest('div')).toHaveTextContent(
          'Actual $1'
        )
      )
      expect(screen.getAllByText(/Standard/)).toHaveLength(2)
      expect(screen.getByText('Spent today').closest('div')).toHaveTextContent(
        `Standard ${details.cost}`
      )
      expect(screen.getByText('Tokens today').closest('div')).toHaveTextContent(
        details.split
      )
    }
  )
  it('never flashes a guide while the completed account key inventory is loading', async () => {
    account(1, 0, 1000, 7)
    const get = vi.mocked(api.get).getMockImplementation()
    if (!get) {
      throw new Error('Missing API fixture')
    }
    let finish!: () => void
    const pending = new Promise<void>((resolve) => {
      finish = resolve
    })
    vi.mocked(api.get).mockImplementation(async (...args) => {
      if (String(args[0]).startsWith('/api/token/?')) {
        await pending
        return {
          data: {
            success: true,
            data: { items: [{ id: 5, status: 1 }], total: 1 },
          },
        }
      }
      return get(...args)
    })
    await renderOverview()
    expect(
      screen.queryByRole('region', { name: 'Setup guide' })
    ).not.toBeInTheDocument()
    await act(async () => finish())
    expect(
      screen.queryByRole('region', { name: 'Setup guide' })
    ).not.toBeInTheDocument()
  })

  it('does not turn a failed key inventory request into an incomplete setup guide', async () => {
    account(1, 0, 1000, 7)
    const get = vi.mocked(api.get).getMockImplementation()
    if (!get) {
      throw new Error('Missing API fixture')
    }
    vi.mocked(api.get).mockImplementation(async (...args) => {
      if (String(args[0]).startsWith('/api/token/?')) {
        throw new Error('inventory offline')
      }
      return get(...args)
    })
    await renderOverview()
    await waitFor(() =>
      expect(
        client.getQueryState([
          'dashboard',
          'api-keys',
          actorScope(useAuthStore.getState().auth),
        ])?.status
      ).toBe('error')
    )
    expect(
      screen.queryByRole('region', { name: 'Setup guide' })
    ).not.toBeInTheDocument()
  })
  it('restores the three real destinations and ignores the old global collapsed preference', async () => {
    localStorage.setItem('dashboard_overview_setup_guide_expanded', 'collapsed')
    await renderOverview()
    const guide = await screen.findByRole('region', { name: 'Setup guide' })
    expect(
      within(guide).getByRole('button', { name: 'Hide setup guide' })
    ).toHaveAttribute('aria-expanded', 'true')
    for (const [name, destination] of [
      ['Create API Key', '/keys'],
      ['Add credits', '/wallet'],
      ['Send a request', '/connect'],
    ]) {
      expect(
        within(guide).getByRole('link', { name: new RegExp(name) })
      ).toHaveAttribute('href', destination)
    }
    expect(within(guide).getAllByRole('listitem')).toHaveLength(3)
    expect(within(guide).getByText('Setup progress: 0/3')).toBeVisible()
    expect(within(guide).queryByText(/Playground/)).not.toBeInTheDocument()
    expect(within(guide).queryByText('Route active')).not.toBeInTheDocument()
    expect(within(guide).queryByText('Auth configured')).not.toBeInTheDocument()
  })

  it.each([
    { status: 2, quota: 0, requests: 0, completed: [false, false, false] },
    { status: 1, quota: 0, requests: 0, completed: [true, false, false] },
    { status: 2, quota: 1000, requests: 7, completed: [false, true, true] },
  ])(
    'shows actual key/balance/request completion for $completed',
    async ({ status, quota, requests, completed }) => {
      keys = [{ id: 5, name: 'App key', key: 'masked-fixture-value', status }]
      account(1, 0, quota, requests)
      await renderOverview()
      const guide = await screen.findByRole('region', { name: 'Setup guide' })
      await waitFor(() => {
        const steps = within(guide).getAllByRole('listitem')
        for (const [index, complete] of completed.entries()) {
          expect(
            within(steps[index]).getByText(complete ? 'Completed' : 'Pending')
          ).toBeInTheDocument()
        }
      })
    }
  )

  it.each([false, true])(
    'removes the entire guide when all steps complete, collapsed: %s',
    async (collapsed) => {
      const user = userEvent.setup()
      keys = [
        { id: 5, name: 'App key', key: 'masked-fixture-value', status: 1 },
      ]
      account(1, 0, 1000)
      const first = await renderOverview()
      await screen.findByText('Setup progress: 2/3')
      if (collapsed) {
        await user.click(
          screen.getByRole('button', { name: 'Hide setup guide' })
        )
      }

      act(() => account(1, 0, 1000, 7))

      await waitFor(() =>
        expect(
          screen.queryByRole('region', { name: 'Setup guide' })
        ).not.toBeInTheDocument()
      )
      expect(screen.queryByText('Get started')).not.toBeInTheDocument()
      expect(screen.queryByText('First API request')).not.toBeInTheDocument()
      expect(
        screen.queryByRole('button', { name: /setup guide/i })
      ).not.toBeInTheDocument()

      first.unmount()
      await renderOverview()
      expect(
        screen.queryByRole('region', { name: 'Setup guide' })
      ).not.toBeInTheDocument()
    }
  )

  it('opens each setup destination through its own step', async () => {
    const user = userEvent.setup()
    const { router } = await renderOverview()
    for (const [name, destination] of [
      ['Create API Key', '/keys'],
      ['Add credits', '/wallet'],
      ['Send a request', '/connect'],
    ]) {
      const guide = await screen.findByRole('region', { name: 'Setup guide' })
      await user.click(
        within(guide).getByRole('link', { name: new RegExp(name) })
      )
      await waitFor(() =>
        expect(router.state.location.pathname).toBe(destination)
      )
      await act(() => router.navigate({ to: '/' }))
    }
  })

  it('keeps collapse preferences and key completion isolated by account and tenant', async () => {
    const user = userEvent.setup()
    keys = [{ id: 5, name: 'App key', key: 'masked-fixture-value', status: 1 }]
    const first = await renderOverview()
    await screen.findByText('Setup progress: 1/3')
    await user.click(screen.getByRole('button', { name: 'Hide setup guide' }))
    expect(
      screen.getByRole('button', { name: 'Show setup guide' })
    ).toHaveAttribute('aria-expanded', 'false')

    keys = []
    act(() => account(2))
    await screen.findByText('Setup progress: 0/3')
    expect(
      screen.getByRole('button', { name: 'Hide setup guide' })
    ).toHaveAttribute('aria-expanded', 'true')
    await user.click(screen.getByRole('button', { name: 'Hide setup guide' }))
    act(() => account(2, 9))
    expect(
      await screen.findByRole('button', { name: 'Hide setup guide' })
    ).toHaveAttribute('aria-expanded', 'true')

    first.unmount()
    account()
    await renderOverview()
    expect(
      await screen.findByRole('button', { name: 'Show setup guide' })
    ).toHaveAttribute('aria-expanded', 'false')
    screen.getByRole('button', { name: 'Show setup guide' }).focus()
    await user.keyboard('{Enter}')
    expect(
      screen.getByRole('button', { name: 'Hide setup guide' })
    ).toHaveAttribute('aria-expanded', 'true')
  })

  it('copies only a placeholder request using the public inference endpoint', async () => {
    const user = userEvent.setup()
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue()
    keys = [{ id: 5, name: 'App key', key: 'masked-fixture-value', status: 1 }]
    await renderOverview()
    const guide = await screen.findByRole('region', { name: 'Setup guide' })
    await waitFor(() =>
      expect(guide).toHaveTextContent(
        'https://api.gateway.example/v1/chat/completions'
      )
    )
    expect(guide).toHaveTextContent('Bearer sk-...')
    expect(guide).not.toHaveTextContent('masked-fixture-value')
    expect(guide).not.toHaveTextContent('https://console.example')
    await user.click(within(guide).getByRole('button', { name: 'Copy code' }))
    await waitFor(() =>
      expect(writeText).toHaveBeenCalledWith(
        expect.stringContaining('Bearer sk-...')
      )
    )
    expect(writeText.mock.calls[0][0]).not.toContain('masked-fixture-value')
    expect(api.get).not.toHaveBeenCalledWith(
      expect.stringMatching(/\/api\/token\/\d/),
      expect.anything()
    )
  })
})
