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
import {
  getCoreRowModel,
  useReactTable,
  type RowSelectionState,
} from '@tanstack/react-table'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, expect, test, vi } from 'vitest'

import type { KeyProvider } from '@/lib/group-provider'

import type { ChannelGroupDisplay } from '../../lib/channel-groups'
import { channelSchema, type Channel } from '../../types'
import { ChannelGroupedView } from '../channel-grouped-view'

vi.mock('../channel-card', () => ({
  ChannelCard: ({ row }: { row: { original: Channel } }) => (
    <p>{row.original.name}</p>
  ),
}))

afterEach(cleanup)

const catalog: ChannelGroupDisplay[] = [
  {
    value: 'private-gpt-route',
    label: 'GPT',
    platform: 'openai',
    order: 1,
    hidden: false,
    selectable: true,
  },
  {
    value: 'private-gpt-priority-route',
    label: 'GPT Priority',
    platform: 'openai',
    order: 2,
    hidden: false,
    selectable: true,
  },
  {
    value: 'private-claude-route',
    label: 'Claude',
    platform: 'anthropic',
    order: 1,
    hidden: true,
    selectable: false,
  },
]
const channels = [
  ['Alpha', 'private-gpt-route', 1],
  ['Bravo', 'private-gpt-priority-route', 0],
  ['Charlie', 'private-claude-route', 1],
].map(([name, group, status], index) =>
  channelSchema.parse({
    id: index + 1,
    type: 1,
    name,
    group,
    status,
    key: 'secret-fixture-key',
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    base_url: 'https://private-upstream.example',
  })
)

function Fixture() {
  const [selection, setSelection] = useState<RowSelectionState>({})
  const [provider, setProvider] = useState<KeyProvider>('anthropic')
  const table = useReactTable({
    data: channels,
    columns: [{ accessorKey: 'name', header: 'Name' }],
    getRowId: (row) => String(row.id),
    getCoreRowModel: getCoreRowModel(),
    state: { rowSelection: selection, sorting: [] },
    onRowSelectionChange: setSelection,
    enableRowSelection: true,
  })
  return (
    <>
      <output aria-label='Selected channel IDs'>
        {Object.keys(selection)
          .filter((key) => selection[key])
          .join(',')}
      </output>
      <ChannelGroupedView
        table={table}
        catalog={catalog}
        total={24}
        mobile
        mode='card'
        selecting
        busy={false}
        provider={provider}
        counts={{ anthropic: 1, openai: 2 }}
        onProviderChange={setProvider}
      />
    </>
  )
}

test('provider selection shows different routes together as direct cards and keeps connection data private', async () => {
  const user = userEvent.setup()
  const view = render(<Fixture />)
  expect(screen.getAllByRole('radio')).toHaveLength(4)
  expect(screen.getByRole('radio', { name: 'Anthropic' })).toBeChecked()
  expect(screen.getByText('Current page: 1 of 24 channels')).toHaveAttribute(
    'role',
    'status'
  )
  expect(screen.getByText('Charlie')).toBeVisible()
  expect(screen.queryByText('Alpha')).not.toBeInTheDocument()
  await user.click(screen.getByRole('radio', { name: 'OpenAI' }))
  const category = within(screen.getByRole('region', { name: 'OpenAI' }))
  expect(category.getByText('Alpha')).toBeVisible()
  expect(category.getByText('Bravo')).toBeVisible()
  expect(screen.queryByText('Charlie')).not.toBeInTheDocument()
  expect(screen.getByText('1 / 2 enabled')).toBeVisible()
  expect(view.container.querySelector('[data-slot="collapsible"]')).toBeNull()
  expect(view.container).not.toHaveTextContent('private-gpt-route')
  expect(view.container).not.toHaveTextContent('secret-fixture-key')
  expect(view.container).not.toHaveTextContent('private-upstream.example')
  const grid = screen.getByText('Alpha').parentElement?.parentElement
  expect(grid).toHaveClass('grid-cols-1', 'md:grid-cols-2', 'xl:grid-cols-3')
})

test('batch selection affects visible page rows and switching categories preserves selected rows', async () => {
  const user = userEvent.setup()
  render(<Fixture />)
  await user.click(screen.getByRole('radio', { name: 'OpenAI' }))
  await user.click(
    screen.getByRole('checkbox', {
      name: 'Select category channels on this page',
    })
  )
  expect(screen.getByLabelText('Selected channel IDs')).toHaveTextContent('1,2')
  await user.click(screen.getByRole('radio', { name: 'Anthropic' }))
  expect(
    screen.getByRole('checkbox', {
      name: 'Select category channels on this page',
    })
  ).not.toBeChecked()
  await user.click(
    screen.getByRole('checkbox', {
      name: 'Select category channels on this page',
    })
  )
  expect(screen.getByLabelText('Selected channel IDs')).toHaveTextContent(
    '1,2,3'
  )
  await user.click(screen.getByRole('radio', { name: 'OpenAI' }))
  expect(
    screen.getByRole('checkbox', {
      name: 'Select category channels on this page',
    })
  ).toBeChecked()
  await user.click(
    screen.getByRole('checkbox', {
      name: 'Select category channels on this page',
    })
  )
  expect(screen.getByLabelText('Selected channel IDs')).toHaveTextContent('3')
})

test('an empty category explains the active filters and has no batch selector', async () => {
  const user = userEvent.setup()
  render(<Fixture />)
  await user.click(screen.getByRole('radio', { name: 'Other' }))
  expect(
    screen.getByText('No channels match this category and filters')
  ).toBeVisible()
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
  expect(screen.getByText('0 / 0 enabled')).toBeVisible()
})

test('keyboard navigation changes the selected provider and its visible channels', async () => {
  const user = userEvent.setup()
  render(<Fixture />)
  await user.tab()
  expect(screen.getByRole('radio', { name: 'Anthropic' })).toHaveFocus()
  await user.keyboard('{ArrowRight}')
  expect(screen.getByRole('radio', { name: 'OpenAI' })).toBeChecked()
  expect(screen.getByText('Alpha')).toBeVisible()
  expect(screen.queryByText('Charlie')).not.toBeInTheDocument()
})
