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
  getSortedRowModel,
  useReactTable,
  type SortingState,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'

import { DataTableMobileSort } from '../mobile-sort'

const rows = [
  { name: 'Zulu', amount: 1 },
  { name: 'Alpha', amount: 2 },
]

function Fixture({
  sortable = true,
  manual = false,
  initialSorting = [],
  onSort = () => {},
}: {
  sortable?: boolean
  manual?: boolean
  initialSorting?: SortingState
  onSort?: (sorting: SortingState) => void
}) {
  const [sorting, setSorting] = useState<SortingState>(initialSorting)
  const table = useReactTable({
    data: rows,
    columns: [
      { accessorKey: 'name', header: 'Name' },
      { accessorKey: 'amount', header: 'Amount' },
    ],
    state: { sorting },
    onSortingChange: (updater) => {
      const next = typeof updater === 'function' ? updater(sorting) : updater
      setSorting(next)
      onSort(next)
    },
    enableSorting: sortable,
    manualSorting: manual,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
  })
  return (
    <>
      <DataTableMobileSort table={table} />
      <output aria-label='Rows'>
        {table
          .getRowModel()
          .rows.map((row) => row.original.name)
          .join(',')}
      </output>
    </>
  )
}

describe('mobile table sorting', () => {
  it('shows the selected column label before its menu has been opened', () => {
    render(<Fixture initialSorting={[{ id: 'name', desc: false }]} />)
    expect(screen.getByRole('combobox', { name: 'Sort method' })).toHaveTextContent(
      /^Name$/
    )
  })

  it('uses the same field and direction state as the desktop table', async () => {
    const user = userEvent.setup()
    render(<Fixture />)
    expect(screen.getByRole('button', { name: 'Descending' })).toBeDisabled()
    await user.click(screen.getByRole('combobox', { name: 'Sort method' }))
    await user.click(await screen.findByRole('option', { name: 'Name' }))
    expect(screen.getByLabelText('Rows')).toHaveTextContent('Alpha,Zulu')
    await user.click(screen.getByRole('button', { name: 'Descending' }))
    expect(screen.getByLabelText('Rows')).toHaveTextContent('Zulu,Alpha')
    expect(screen.getByRole('button', { name: 'Ascending' })).toBeEnabled()
  })

  it('dispatches manual server sorting without reordering the current response', async () => {
    const onSort = vi.fn()
    const user = userEvent.setup()
    render(<Fixture manual onSort={onSort} />)
    await user.click(screen.getByRole('combobox', { name: 'Sort method' }))
    await user.click(await screen.findByRole('option', { name: 'Amount' }))
    expect(onSort).toHaveBeenLastCalledWith([{ id: 'amount', desc: true }])
    expect(screen.getByLabelText('Rows')).toHaveTextContent('Zulu,Alpha')
    await user.click(screen.getByRole('button', { name: 'Ascending' }))
    expect(onSort).toHaveBeenLastCalledWith([{ id: 'amount', desc: false }])
  })

  it('omits sorting controls when no columns support sorting', () => {
    render(<Fixture sortable={false} />)
    expect(
      screen.queryByRole('group', { name: 'Sort' })
    ).not.toBeInTheDocument()
    expect(screen.getByLabelText('Rows')).toHaveTextContent('Zulu,Alpha')
  })
})
