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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { STATUS_QUERY_KEY, type StatusData } from '@/lib/status-query'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { MapleHero } from '../maple/hero'

const ORIGIN = 'https://gateway.example'

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { enabled: false, retry: false } },
  })
})

afterEach(() => {
  client.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
})

it('shows the actual USD equivalent rather than old at-par dollar credits in English', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, englishUsdDisplayEnabled: true },
  })
  await renderHero({ status: { price: 1 } })
  expect(screen.getByText('¥6.8 = $1')).toBeVisible()
  expect(
    screen.queryByText('Top up at par: ¥1 buys $1 of credit.')
  ).not.toBeInTheDocument()
})

async function renderHero(
  options: { isAuthenticated?: boolean; status?: StatusData } = {}
) {
  client.setQueryData(STATUS_QUERY_KEY, options.status ?? {})
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => (
        <MapleHero
          isAuthenticated={options.isAuthenticated ?? false}
          origin={ORIGIN}
        />
      ),
    }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

it('gives OpenAI clients the /v1 address and the others the bare origin', async () => {
  await renderHero()

  expect(screen.getByText(`${ORIGIN}/v1`)).toBeInTheDocument()
  expect(screen.getByText(ORIGIN)).toBeInTheDocument()
})

it('copies the OpenAI-compatible address with its /v1 path', async () => {
  const user = userEvent.setup()
  const writeText = vi.spyOn(navigator.clipboard, 'writeText')
  await renderHero()

  await user.click(
    screen.getByRole('button', { name: 'Copy the OpenAI-compatible address' })
  )

  expect(writeText).toHaveBeenCalledWith(`${ORIGIN}/v1`)
})

// Call-to-action links are rendered through `Button`, which exposes them with
// the button role; the href is what makes them navigate.
it('invites a visitor to sign up', async () => {
  await renderHero()

  expect(
    screen.getByRole('button', { name: 'Sign up and get a key' })
  ).toHaveAttribute('href', '/sign-up')
  expect(
    screen.queryByRole('button', { name: 'Open console' })
  ).not.toBeInTheDocument()
})

it('takes a signed-in user straight to the console', async () => {
  await renderHero({ isAuthenticated: true })

  expect(screen.getByRole('button', { name: 'Open console' })).toHaveAttribute(
    'href',
    '/dashboard'
  )
})

it('mentions top-ups at par only when the site sells credit at par', async () => {
  const atPar = 'Top up at par: ¥1 buys $1 of credit.'
  const first = await renderHero({ status: { price: 1 } })
  expect(screen.getByText(atPar)).toBeInTheDocument()
  first.unmount()

  await renderHero({ status: { price: 7.3 } })
  expect(screen.queryByText(atPar)).not.toBeInTheDocument()
})
