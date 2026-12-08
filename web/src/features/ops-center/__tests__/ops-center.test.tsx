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
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  getOpsIncident,
  getOpsSettings,
  listOpsIncidents,
  setOpsIncidentResolution,
  updateOpsSettings,
  type OpsIncident,
} from '../api'
import { IncidentDetailDialog } from '../components/incident-detail-dialog'
import { RetentionSettings } from '../components/retention-settings'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children }: { children: ReactNode }) => (
    <a href='/usage-logs/common'>{children}</a>
  ),
}))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))

const incident: OpsIncident = {
  id: 8,
  request_id: 'request_1',
  upstream_request_id: 'upstream_%_1',
  created_at: 1760000000,
  user_id: 1,
  token_id: 3,
  channel_id: 7,
  model_name: 'model',
  use_group: 'Claude',
  status_code: 502,
  error_code: 'upstream_error',
  category: 'upstream',
  resolved: false,
  resolved_at: 0,
  resolved_by: 0,
  revision: 1,
}

function renderWithClient(child: ReactNode) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  render(<QueryClientProvider client={client}>{child}</QueryClientProvider>)
  return client
}

beforeEach(() => vi.restoreAllMocks())
afterEach(() => vi.restoreAllMocks())

describe('operations API contract', () => {
  it('preserves exact request IDs, explicit unresolved filters, pagination and cancellation', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { items: [], total: 0 } },
    })
    const signal = new AbortController().signal
    await listOpsIncidents(
      {
        hours: 24,
        requestId: 'upstream_%',
        resolved: 'false',
        category: 'rate_limit',
      },
      2,
      25,
      signal
    )
    expect(get).toHaveBeenCalledWith(
      '/api/ops-center/incidents',
      expect.objectContaining({
        signal,
        params: expect.objectContaining({
          request_id: 'upstream_%',
          resolved: 'false',
          category: 'rate_limit',
          page: 2,
          page_size: 25,
        }),
      })
    )
  })

  it('rejects business failures rather than returning empty successful data', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: false, message: 'read failed', data: { items: [] } },
    })
    await expect(getOpsIncident(8)).rejects.toThrow('read failed')
    await expect(getOpsSettings()).rejects.toThrow('read failed')
    vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: false, message: 'write failed' },
    })
    await expect(setOpsIncidentResolution(incident)).rejects.toThrow(
      'write failed'
    )
    await expect(updateOpsSettings(7)).rejects.toThrow('write failed')
  })
})

describe('incident lifecycle UI', () => {
  it('sends the displayed revision and reads back the committed state before another action', async () => {
    const resolved = {
      ...incident,
      resolved: true,
      revision: 2,
      resolved_at: 1760000010,
      resolved_by: 1,
    }
    let committed = false
    const get = vi.spyOn(api, 'get').mockImplementation(() =>
      Promise.resolve({
        data: {
          success: true,
          data: {
            incident: committed ? resolved : incident,
            actions: committed
              ? [
                  {
                    id: 1,
                    actor_id: 1,
                    created_at: 1760000010,
                    revision: 2,
                    resolved: true,
                  },
                ]
              : [],
          },
        },
      })
    )
    const put = vi.spyOn(api, 'put').mockImplementation(() => {
      committed = true
      return Promise.resolve({ data: { success: true, data: resolved } })
    })
    renderWithClient(<IncidentDetailDialog id={8} onClose={vi.fn()} />)
    expect(await screen.findByText('request_1')).toBeVisible()
    expect(screen.getByText('upstream_%_1')).toBeVisible()
    fireEvent.click(
      await screen.findByRole('button', { name: 'Mark as resolved' })
    )
    await waitFor(() =>
      expect(put).toHaveBeenCalledWith(
        '/api/ops-center/incidents/8/resolution',
        { resolved: true, revision: 1 },
        { signal: expect.any(AbortSignal) }
      )
    )
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Reopen event' })).toBeEnabled()
    )
    expect(get).toHaveBeenCalledTimes(2)
    expect(screen.getByText(/Resolved · User ID 1/)).toBeTruthy()
  })

  it('does not replay a write after a lost response and failed readback', async () => {
    let reads = 0
    vi.spyOn(api, 'get').mockImplementation(() =>
      ++reads === 1
        ? Promise.resolve({
            data: { success: true, data: { incident, actions: [] } },
          })
        : Promise.reject(new Error('readback unavailable'))
    )
    const put = vi
      .spyOn(api, 'put')
      .mockRejectedValue(new Error('connection closed'))
    renderWithClient(<IncidentDetailDialog id={8} onClose={vi.fn()} />)
    fireEvent.click(
      await screen.findByRole('button', { name: 'Mark as resolved' })
    )
    await screen.findByText('readback unavailable')
    expect(
      screen.getByRole('button', { name: 'Mark as resolved' })
    ).toBeDisabled()
    expect(put).toHaveBeenCalledTimes(1)
  })
})

describe('operations retention', () => {
  it('requires confirmation before shortening retention and keeps the draft on a failed save', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { retention_days: 7 } },
    })
    const put = vi
      .spyOn(api, 'put')
      .mockRejectedValue(new Error('database unavailable'))
    renderWithClient(<RetentionSettings />)
    const input = await screen.findByRole('spinbutton', {
      name: 'Retention days',
    })
    fireEvent.change(input, { target: { value: '1' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(put).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    await waitFor(() =>
      expect(within(dialog).getByRole('button', { name: 'Save' })).toBeEnabled()
    )
    expect(input).toHaveValue(1)
    expect(screen.getByRole('alertdialog')).toBeTruthy()
  })
})
