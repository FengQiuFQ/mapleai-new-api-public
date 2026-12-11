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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useForm } from 'react-hook-form'
import { afterEach, expect, test, vi } from 'vitest'

import { Form } from '@/components/ui/form'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import {
  CHANNEL_FORM_DEFAULT_VALUES,
  type ChannelFormValues,
} from '../../lib/channel-form'
import { ChannelGroupFields } from '../channel-group-fields'

let client: QueryClient
afterEach(() => {
  client?.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

function Harness() {
  const form = useForm<ChannelFormValues>({
    defaultValues: { ...CHANNEL_FORM_DEFAULT_VALUES, group: ['route-a'] },
  })
  return (
    <Form {...form}>
      <ChannelGroupFields groups={['route-a']} loading={false} open />
    </Form>
  )
}

test('editing the public group from a channel updates its label and description without changing the route', async () => {
  useAuthStore.getState().auth.setUser({
    id: 2,
    username: 'administrator',
    role: 10,
    permissions: {
      admin_permissions: { channel: { read: true, write: true } },
    },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        revision: 'current',
        channels: [
          { id: 1, name: 'Private route A', group: 'route-a' },
          { id: 2, name: 'Private route B', group: 'route-a' },
        ],
        groups: [
          {
            value: 'route-a',
            label: 'GPT Standard',
            description: 'Original public details',
            platform: 'openai',
            order: 0,
            hidden: false,
            selectable: true,
          },
        ],
      },
    },
  })
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => ({
    data: { success: true, data },
  }))
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <Harness />
    </QueryClientProvider>
  )
  const edit = await screen.findByRole('button', {
    name: 'Edit public group GPT Standard',
  })
  expect(screen.getByText('Original public details')).toBeVisible()
  fireEvent.click(edit)
  const name = await screen.findByLabelText('Display name')
  expect(name).toHaveValue('GPT Standard')
  fireEvent.change(name, { target: { value: 'GPT Renamed' } })
  fireEvent.change(screen.getByLabelText('Group description'), {
    target: { value: 'Updated public details' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/channel/group-catalog',
      expect.objectContaining({
        groups: [
          expect.objectContaining({
            value: 'route-a',
            label: 'GPT Renamed',
            description: 'Updated public details',
          }),
        ],
      })
    )
  )
  fireEvent.click(screen.getByRole('button', { name: 'Close' }))
  await waitFor(() =>
    expect(
      screen.getByRole('button', {
        name: 'Edit public group GPT Renamed',
        hidden: true,
      })
    ).toBeInTheDocument()
  )
  expect(screen.queryByText('Routing group: route-a')).not.toBeInTheDocument()
  expect(client.getQueryData(['group-catalog'])).toMatchObject({
    data: {
      channels: [
        { id: 1, name: 'Private route A' },
        { id: 2, name: 'Private route B' },
      ],
    },
  })
})
