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
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { PageFooterProvider } from '@/components/layout/components/page-footer'
import { api } from '@/lib/api'

import { channelSchema, type SearchChannelsParams } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { ChannelsTable } from '../channels-table'

const clients: QueryClient[] = []
const groups = [
  {
    value: 'route-a',
    label: 'A',
    platform: 'anthropic',
    order: 0,
    hidden: true,
    selectable: false,
  },
  {
    value: 'route-b',
    label: 'B',
    platform: 'openai',
    order: 1,
    hidden: false,
    selectable: true,
  },
]
const channels = Array.from({ length: 26 }, (_, index) =>
  channelSchema.parse({
    id: index + 1,
    type: 1,
    name: `Channel ${index + 1}`,
    group: index < 6 ? 'route-a' : 'route-b',
    status: 1,
    key: '',
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
  })
)

beforeEach(() => {
  localStorage.clear()
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
})
afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  localStorage.clear()
  vi.restoreAllMocks()
})

function ChannelsPage() {
  const [footer, setFooter] = useState<HTMLDivElement | null>(null)
  return (
    <PageFooterProvider container={footer}>
      <ChannelsProvider>
        <ChannelsTable />
      </ChannelsProvider>
      <div role='contentinfo' aria-label='Page controls' ref={setFooter} />
    </PageFooterProvider>
  )
}

async function renderPage(initialEntry = '/channels/?page=2&pageSize=2') {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    let data: unknown = []
    if (url === '/api/channel/group-catalog') {
      data = {
        revision: 'fixture',
        groups,
        channels: channels.map(({ id, name, group }) => ({ id, name, group })),
      }
    } else if (url === '/api/channel' || url === '/api/channel/search') {
      const params: SearchChannelsParams = config?.params ?? {}
      let matching = channels
      if (params.category === 'anthropic') matching = channels.slice(0, 6)
      else if (params.category === 'openai') matching = channels.slice(6)
      else if (params.category) matching = []
      if (params.keyword === 'missing') matching = []
      const start = (Number(params.p ?? 1) - 1) * Number(params.page_size ?? 20)
      data = {
        items: matching.slice(start, start + Number(params.page_size ?? 20)),
        total: matching.length,
        type_counts: { 1: matching.length },
      }
    }
    return { data: { success: true, data } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const pageRoute = createRoute({
    getParentRoute: () => auth,
    path: 'channels/',
    component: ChannelsPage,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([pageRoute])]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return get
}

it('paginates within the selected provider and counts categories from the full channel catalog', async () => {
  const get = await renderPage()
  expect(await screen.findByText('Channel 3')).toBeVisible()
  expect(screen.getByText('Channel 4')).toBeVisible()
  expect(
    within(
      screen.getByRole('radiogroup', { name: 'Provider category' })
    ).getByText('6')
  ).toBeVisible()
  expect(screen.getByText('Current page: 2 of 6 channels')).toBeVisible()
  const listCalls = () =>
    get.mock.calls.filter(([url]) => url === '/api/channel')
  expect(listCalls().at(-1)?.[1]?.params).toMatchObject({
    category: 'anthropic',
    p: 2,
    page_size: 2,
  })
  await userEvent.click(screen.getByRole('button', { name: 'Go to next page' }))
  expect(await screen.findByText('Channel 5')).toBeVisible()
  expect(screen.getByText('Channel 6')).toBeVisible()
  await userEvent.click(screen.getByRole('radio', { name: 'OpenAI' }))
  expect(await screen.findByText('Channel 7')).toBeVisible()
  expect(screen.getByText('Current page: 2 of 20 channels')).toBeVisible()
  await waitFor(() =>
    expect(listCalls().at(-1)?.[1]?.params).toMatchObject({
      category: 'openai',
      p: 1,
      page_size: 2,
    })
  )
})

it('keeps category switching available when search has no matches and sends category to search', async () => {
  const get = await renderPage('/channels/?filter=missing')
  expect(
    await screen.findByRole('radiogroup', { name: 'Provider category' })
  ).toBeVisible()
  expect(
    screen.getByText('No channels match this category and filters')
  ).toBeVisible()
  await userEvent.click(screen.getByRole('radio', { name: 'OpenAI' }))
  await waitFor(() => {
    const calls = get.mock.calls.filter(
      ([url]) => url === '/api/channel/search'
    )
    expect(calls.at(-1)?.[1]?.params).toMatchObject({
      category: 'openai',
      keyword: 'missing',
      p: 1,
    })
  })
  expect(screen.getByRole('radio', { name: 'OpenAI' })).toBeChecked()
})
