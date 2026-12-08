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

import { VendorStatus } from '../components/vendor-status'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn() } }))
let client: QueryClient
beforeEach(() => {
  vi.mocked(api.get).mockReset()
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})
afterEach(() => client.clear())

const snapshot = {
  success: true,
  data: {
    updated_at: 100,
    refreshing: false,
    vendors: [
      {
        id: 'primary',
        name: 'Public Vendor',
        category: 'official',
        url: 'https://status.example.com/',
        status: 'degraded',
        description: '<img src=x onerror=alert(1)>',
        checked_at: 99,
        stale: true,
        link_only: false,
      },
      {
        id: 'link-only',
        name: 'Link Only Vendor',
        category: 'official',
        url: 'javascript:alert(1)',
        status: 'unknown',
        stale: false,
        link_only: true,
      },
    ],
  },
}

function mount() {
  render(
    <QueryClientProvider client={client}>
      <VendorStatus />
    </QueryClientProvider>
  )
}

describe('Official vendor status', () => {
  it('fetches only when opened and keeps independent unknown and stale facts', async () => {
    vi.mocked(api.get).mockResolvedValue({ data: snapshot })
    const user = userEvent.setup()
    mount()
    expect(api.get).not.toHaveBeenCalled()
    const toggle = screen.getByRole('button', {
      name: 'Official vendor status',
    })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await user.click(toggle)
    expect(await screen.findByText('Public Vendor')).toBeVisible()
    expect(api.get).toHaveBeenCalledWith('/api/vendor-status', {
      signal: expect.any(AbortSignal),
    })
    expect(screen.getByText('Degraded · Stale')).toBeVisible()
    expect(screen.getByText('Status unavailable')).toBeVisible()
    expect(
      screen.getByText(snapshot.data.vendors[0]?.description ?? '')
    ).toBeVisible()
    expect(document.querySelector('img')).toBeNull()
    const link = screen.getByRole('link', {
      name: 'View official status: Public Vendor',
    })
    expect(link).toHaveAttribute('href', 'https://status.example.com/')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(
      screen.queryByRole('link', {
        name: 'View official status: Link Only Vendor',
      })
    ).toBeNull()
    await user.click(toggle)
    expect(screen.queryByText('Public Vendor')).toBeNull()
  })

  it('offers an explicit retry after an initial feed error', async () => {
    vi.mocked(api.get)
      .mockRejectedValueOnce(new Error('fixture feed failed'))
      .mockResolvedValueOnce({ data: snapshot })
    const user = userEvent.setup()
    mount()
    await user.click(
      screen.getByRole('button', { name: 'Official vendor status' })
    )
    await user.click(await screen.findByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.getByText('Public Vendor')).toBeVisible())
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
  })
})
