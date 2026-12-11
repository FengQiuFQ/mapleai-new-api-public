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
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { useEffect } from 'react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import type { ChannelGroupCatalog } from '../../lib/channel-groups'
import { channelSchema } from '../../types'
import { ChannelCard } from '../channel-card'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider, useChannels } from '../channels-provider'

const channel = channelSchema.parse({
  id: 25,
  key: 'fixture',
  name: 'Internal route name',
  group: 'codex-enterprise-90',
  type: 1,
  status: 1,
  created_time: 0,
  test_time: 0,
  response_time: 0,
  balance_updated_time: 0,
})
const initialCatalog: ChannelGroupCatalog = {
  revision: 'first',
  groups: [
    {
      value: 'codex-enterprise-90',
      label: 'Codex Enterprise 92+',
      platform: 'openai',
      order: 0,
      hidden: false,
      selectable: true,
    },
  ],
}
let client: QueryClient
afterEach(() => {
  cleanup()
  client?.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

function Fixture(props: { card: boolean; masked?: boolean; group?: string }) {
  const { setSensitiveVisible } = useChannels()
  useEffect(
    () => setSensitiveVisible(!props.masked),
    [props.masked, setSensitiveVisible]
  )
  const groupColumns = useChannelsColumns({ enableSelection: false }).filter(
    (column) => 'accessorKey' in column && column.accessorKey === 'group'
  )
  const table = useReactTable({
    data: [{ ...channel, group: props.group || channel.group }],
    columns: [
      ...groupColumns,
      { accessorKey: 'name', cell: () => channel.name },
    ],
    getCoreRowModel: getCoreRowModel(),
  })
  const row = table.getRowModel().rows[0]
  const cell = row.getAllCells()[0]
  if (props.card) return <ChannelCard row={row} isSelected={false} />
  return <>{flexRender(cell.column.columnDef.cell, cell.getContext())}</>
}

function setup(
  card: boolean,
  options: { masked?: boolean; readOnly?: boolean; group?: string } = {}
) {
  useAuthStore.getState().auth.setUser({
    id: 2,
    username: 'administrator',
    role: 10,
    permissions: {
      admin_permissions: { channel: { read: true, write: !options.readOnly } },
    },
  })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(['group-catalog'], {
    success: true,
    data: initialCatalog,
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: initialCatalog },
  })
  return render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <Fixture card={card} masked={options.masked} group={options.group} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

test('the third table group opens a persistent editor without an overflow tooltip', async () => {
  setup(false, { group: 'first,second,third' })
  const catalog = {
    ...initialCatalog,
    groups: ['first', 'second', 'third'].map((value) => ({
      ...initialCatalog.groups[0],
      value,
      label: `Public ${value}`,
    })),
  }
  vi.mocked(api.get).mockResolvedValue({
    data: { success: true, data: catalog },
  })
  act(() =>
    client.setQueryData(['group-catalog'], { success: true, data: catalog })
  )
  const trigger = await screen.findByRole('button', {
    name: 'Edit public group Public third',
  })
  fireEvent.click(trigger)
  const input = await screen.findByLabelText('Display name')
  fireEvent.change(input, { target: { value: 'Updated third' } })
  fireEvent.pointerLeave(trigger)
  expect(screen.getByLabelText('Display name')).toHaveValue('Updated third')
})

test.each([false, true])(
  'channel %s uses the current public group name instead of its routing key',
  async (card) => {
    const view = setup(card)
    expect(await screen.findByText('Codex Enterprise 92+')).toBeVisible()
    expect(view.container).not.toHaveTextContent('codex-enterprise-90')
    if (card) expect(screen.getByText('Internal route name')).toBeVisible()
  }
)

test('a channel group opens the shared editor and saving its public name preserves the routing key', async () => {
  setup(true)
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => ({
    data: { success: true, data },
  }))
  fireEvent.click(
    await screen.findByRole('button', {
      name: 'Edit public group Codex Enterprise 92+',
    })
  )
  fireEvent.change(await screen.findByLabelText('Display name'), {
    target: { value: 'Codex Enterprise Updated' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/channel/group-catalog', {
      ...initialCatalog,
      groups: [
        { ...initialCatalog.groups[0], label: 'Codex Enterprise Updated' },
      ],
    })
  )
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  )
  fireEvent.click(screen.getByRole('button', { name: 'Close' }))
  expect(
    await screen.findByRole('button', {
      name: 'Edit public group Codex Enterprise Updated',
    })
  ).toBeVisible()
})

test.each([false, true])(
  'channel %s respects the sensitive-data mask',
  async (card) => {
    const view = setup(card, { masked: true })
    expect(await screen.findAllByText('••••')).not.toHaveLength(0)
    expect(view.container).not.toHaveTextContent('Codex Enterprise 92+')
    expect(view.container).not.toHaveTextContent('codex-enterprise-90')
    expect(
      screen.queryByRole('button', { name: /Edit public group/ })
    ).not.toBeInTheDocument()
  }
)

test('read-only channel administrators can inspect the group without changing it', async () => {
  setup(true, { readOnly: true })
  fireEvent.click(
    await screen.findByRole('button', {
      name: 'Edit public group Codex Enterprise 92+',
    })
  )
  expect(await screen.findByLabelText('Display name')).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
})

test.each([false, true])(
  'channel %s immediately follows a saved public group rename',
  async (card) => {
    setup(card)
    await screen.findByText('Codex Enterprise 92+')
    act(() =>
      client.setQueryData(['group-catalog'], {
        success: true,
        data: {
          ...initialCatalog,
          revision: 'renamed',
          groups: [
            { ...initialCatalog.groups[0], label: 'Codex Enterprise Updated' },
          ],
        },
      })
    )
    expect(await screen.findByText('Codex Enterprise Updated')).toBeVisible()
    expect(screen.queryByText('Codex Enterprise 92+')).not.toBeInTheDocument()
  }
)
