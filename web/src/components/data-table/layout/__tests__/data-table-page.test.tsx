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
import { getCoreRowModel, useReactTable } from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'

import { PageFooterProvider } from '@/components/layout/components/page-footer'

import { DataTablePage } from '../data-table-page'

const columns = [{ accessorKey: 'name', header: 'Name' }]
const data = [{ name: 'First' }, { name: 'Second' }]

function Fixture() {
  const [footer, setFooter] = useState<HTMLDivElement | null>(null)
  const table = useReactTable({
    columns,
    data,
    getCoreRowModel: getCoreRowModel(),
    initialState: { pagination: { pageIndex: 0, pageSize: 1 } },
    manualPagination: true,
    rowCount: 2,
  })
  return (
    <PageFooterProvider container={footer}>
      <DataTablePage
        table={table}
        columns={columns}
        content={
          <p>
            Grouped rows on page {table.getState().pagination.pageIndex + 1}
          </p>
        }
        toolbar={<button type='button'>Filter groups</button>}
        afterTable={<p>Selection summary</p>}
        bulkActions={<button type='button'>Update selected</button>}
        showMobileBulkActions
        compactPagination
      />
      <div role='contentinfo' aria-label='Page controls' ref={setFooter} />
    </PageFooterProvider>
  )
}

describe('custom table page body', () => {
  it('keeps filtering, summaries, bulk actions and functional footer pagination', async () => {
    const user = userEvent.setup()
    render(<Fixture />)

    expect(screen.getByRole('button', { name: 'Filter groups' })).toBeEnabled()
    expect(screen.getByText('Grouped rows on page 1')).toBeInTheDocument()
    expect(screen.getByText('Selection summary')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Update selected' })
    ).toBeEnabled()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    const next = screen.getByRole('button', { name: 'Go to next page' })
    expect(
      screen.getByRole('contentinfo', { name: 'Page controls' })
    ).toContainElement(next)

    await user.click(next)

    expect(screen.getByText('Grouped rows on page 2')).toBeInTheDocument()
    expect(next).toBeDisabled()
    await user.click(
      screen.getByRole('button', { name: 'Go to previous page' })
    )
    expect(screen.getByText('Grouped rows on page 1')).toBeInTheDocument()
  })
})
