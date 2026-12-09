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
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { STATUS_QUERY_KEY, type StatusData } from '@/lib/status-query'

import { ApiEndpointChips } from '../api-endpoint-chips'

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { enabled: false, retry: false } },
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

function renderChips(status: StatusData) {
  client.setQueryData(STATUS_QUERY_KEY, status)
  return render(
    <QueryClientProvider client={client}>
      <ApiEndpointChips />
    </QueryClientProvider>
  )
}

it('copies the dedicated API endpoint while retaining the console origin', async () => {
  const user = userEvent.setup()
  const writeText = vi.spyOn(navigator.clipboard, 'writeText')
  renderChips({
    server_address: 'https://console.example',
    api_address: 'https://api.example',
  })
  expect(screen.getByText('https://api.example/v1')).toBeVisible()
  await user.click(
    screen.getByRole('button', { name: 'Copy API URL: https://api.example/v1' })
  )
  expect(writeText).toHaveBeenCalledWith('https://api.example/v1')
  expect(
    screen.queryByText('https://console.example/v1')
  ).not.toBeInTheDocument()
})

it('copies the site endpoint shown in the chip', async () => {
  const user = userEvent.setup()
  const writeText = vi.spyOn(navigator.clipboard, 'writeText')
  renderChips({ server_address: 'https://gateway.example.com/' })

  expect(screen.getByText('https://gateway.example.com/v1')).toBeVisible()
  await user.click(
    screen.getByRole('button', {
      name: 'Copy API URL: https://gateway.example.com/v1',
    })
  )

  expect(writeText).toHaveBeenCalledWith('https://gateway.example.com/v1')
})

it('points at the address in use while the server address is still the loopback default', () => {
  renderChips({ server_address: 'http://127.0.0.1:8080' })

  expect(screen.getByText(`${window.location.origin}/v1`)).toBeVisible()
  expect(screen.queryByText('http://127.0.0.1:8080/v1')).not.toBeInTheDocument()
})

it('keeps extra published addresses behind a count and copies the chosen one', async () => {
  const user = userEvent.setup()
  const writeText = vi.spyOn(navigator.clipboard, 'writeText')
  renderChips({
    server_address: 'https://gateway.example.com',
    api_info: [
      {
        route: 'Global',
        description: 'Worldwide access',
        url: 'https://api.example.com/v1',
        color: 'blue',
      },
      {
        route: 'Asia',
        description: 'Regional access',
        url: 'https://asia.example.com/v1',
        color: 'green',
      },
    ],
  })
  expect(screen.queryByText('https://asia.example.com/v1')).toBeNull()

  const more = screen.getByRole('button', { name: 'More API addresses' })
  expect(more).toHaveTextContent('+2')
  await user.click(more)
  const items = within(await screen.findByRole('dialog')).getAllByRole(
    'listitem'
  )
  expect(items).toHaveLength(2)
  expect(items[1]).toHaveTextContent('Asia')
  expect(items[1]).toHaveTextContent('Regional access')
  await user.click(
    within(items[1]).getByRole('button', {
      name: 'Copy API URL: https://asia.example.com/v1',
    })
  )

  expect(writeText).toHaveBeenCalledWith('https://asia.example.com/v1')
})

it('shows only the site endpoint when the operator has switched extra addresses off', () => {
  renderChips({
    server_address: 'https://gateway.example.com',
    api_info_enabled: false,
    api_info: [
      {
        route: 'Hidden',
        description: 'Disabled address',
        url: 'https://hidden.example.com/v1',
        color: 'blue',
      },
    ],
  })

  expect(screen.getByText('https://gateway.example.com/v1')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'More API addresses' })
  ).not.toBeInTheDocument()
})
