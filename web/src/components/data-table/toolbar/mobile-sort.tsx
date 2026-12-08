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
import type { Table } from '@tanstack/react-table'
import { ArrowDownWideNarrow, ArrowUpNarrowWide } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

/** Card lists share the table's sorting state even when their headers are hidden. */
export function DataTableMobileSort<TData>({ table }: { table: Table<TData> }) {
  const { t } = useTranslation()
  const columns = table
    .getVisibleLeafColumns()
    .filter((column) => column.getCanSort())
  if (columns.length === 0) return null

  const current = table.getState().sorting[0]
  const selected = columns.find((column) => column.id === current?.id)
  const descending = current?.desc ?? false
  const items = columns.map((column) => ({
    value: column.id,
    label:
      typeof column.columnDef.header === 'string'
        ? column.columnDef.header
        : (column.columnDef.meta?.label ?? column.id),
  }))

  return (
    <div
      role='group'
      aria-label={t('Sort')}
      className='flex shrink-0 items-center gap-2'
    >
      <Select
        items={items}
        value={selected?.id ?? null}
        onValueChange={(id) => {
          const column = columns.find((item) => item.id === id)
          if (column) column.toggleSorting(column.getFirstSortDir() === 'desc')
        }}
      >
        <SelectTrigger aria-label={t('Sort method')} className='min-w-0 flex-1'>
          <SelectValue placeholder={t('Sort')} />
        </SelectTrigger>
        <SelectContent>
          {items.map((item) => (
            <SelectItem key={item.value} value={item.value}>
              {item.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <Button
        variant='outline'
        size='icon'
        aria-label={descending ? t('Ascending') : t('Descending')}
        disabled={!selected}
        onClick={() => selected?.toggleSorting(!descending)}
      >
        {descending ? <ArrowDownWideNarrow /> : <ArrowUpNarrowWide />}
      </Button>
    </div>
  )
}
