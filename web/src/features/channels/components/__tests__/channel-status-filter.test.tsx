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
  type ColumnFiltersState,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useState } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { expect, test } from 'vitest'

import { DataTableFacetedFilter } from '@/components/data-table/toolbar/faceted-filter'
import zh from '@/i18n/locales/zh.json'

import { CHANNEL_STATUS_OPTIONS } from '../../constants'

const language = createInstance()
await language.use(initReactI18next).init({ lng: 'zh', resources: { zh } })
const longGroup = 'W'.repeat(80)
const rows = [{ status: 'enabled', group: longGroup }]

function Fixture(props: {
  singleSelect?: boolean
  filter?: 'status' | 'group'
  optionsUnavailable?: boolean
}) {
  const filter = props.filter ?? 'status'
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([
    { id: filter, value: [rows[0][filter]] },
  ])
  const table = useReactTable({
    data: rows,
    columns: [{ accessorKey: filter }],
    getCoreRowModel: getCoreRowModel(),
    state: { columnFilters },
    onColumnFiltersChange: setColumnFilters,
  })
  return (
    <I18nextProvider i18n={language}>
      <DataTableFacetedFilter
        column={table.getColumn(filter)}
        title={language.t(filter === 'group' ? 'Group' : 'Status')}
        options={
          props.optionsUnavailable
            ? []
            : filter === 'group'
              ? [{ value: longGroup, label: longGroup }]
              : [...CHANNEL_STATUS_OPTIONS]
        }
        singleSelect={props.singleSelect}
      />
      <output aria-label='Filter value'>
        {JSON.stringify(table.getColumn(filter)?.getFilterValue() ?? [])}
      </output>
    </I18nextProvider>
  )
}

test('a persisted single-select channel status shows the translated label without a mobile selection count', () => {
  render(<Fixture singleSelect />)
  const trigger = screen.getByRole('button', { name: /状态/ })
  expect(trigger).toHaveTextContent(/^状态已启用$/)
  expect(trigger).not.toHaveTextContent('1')
  expect(
    screen.getByText('已启用').closest('[data-slot="badge"]')?.parentElement
  ).not.toHaveClass('hidden')
  expect(screen.getByLabelText('Filter value')).toHaveTextContent('["enabled"]')
})

test('a long selected channel group can shrink to fit the filter area and keeps its full accessible label', () => {
  render(
    <div style={{ width: 390 }}>
      <Fixture singleSelect filter='group' />
    </div>
  )
  const trigger = screen.getByRole('button', { name: new RegExp(longGroup) })
  const label = screen.getByText(longGroup)
  const badge = label.closest('[data-slot="badge"]')

  // jsdom does not lay out flex items; check the width and overflow rules.
  expect(trigger).toHaveClass('min-w-0', 'max-w-full')
  expect(badge?.parentElement).toHaveClass('min-w-0')
  expect(badge).toHaveClass('min-w-0', 'shrink')
  expect(label).toHaveClass('truncate')
  expect(label).toHaveAttribute('title', longGroup)
})

test('changing channel status updates the translated trigger while preserving the server filter value', async () => {
  const user = userEvent.setup()
  render(<Fixture singleSelect />)
  await user.click(screen.getByRole('button', { name: /状态/ }))
  await user.click(await screen.findByRole('option', { name: '已禁用' }))
  const trigger = screen.getByRole('button', { name: /状态/ })
  expect(trigger).toHaveTextContent(/^状态已禁用$/)
  expect(screen.getByLabelText('Filter value')).toHaveTextContent(
    '["disabled"]'
  )
})

test('multi-select filters retain their compact mobile selection count', () => {
  render(<Fixture />)
  const count = screen.getByText('1')
  expect(count).toHaveClass('lg:hidden')
  expect(screen.getByText('已启用').parentElement).toHaveClass(
    'hidden',
    'lg:flex'
  )
})

test('an unmatched selected group keeps a visible count when group options are unavailable', () => {
  render(<Fixture singleSelect filter='group' optionsUnavailable />)
  const trigger = screen.getByRole('button', { name: /分组/ })
  expect(trigger).toHaveTextContent(/^分组1$/)
  const count = screen.getByText('1')
  expect(count).not.toHaveClass('hidden', 'lg:hidden')
  expect(screen.getByLabelText('Filter value')).toHaveTextContent(
    JSON.stringify([longGroup])
  )
})
