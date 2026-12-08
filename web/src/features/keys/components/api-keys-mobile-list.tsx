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
  flexRender,
  type Row,
  type Table as TanstackTable,
} from '@tanstack/react-table'
import { useTranslation } from 'react-i18next'

import { DISABLED_ROW_MOBILE } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

import { API_KEY_STATUS } from '../constants'
import { getApiKeyDisplayStatus } from '../lib/api-key-status'
import type { ApiKey } from '../types'

const SKELETON_IDS = Array.from(
  { length: 5 },
  (_, index) => `api-key-mobile-skeleton-${index + 1}`
)

type ApiKeysMobileListProps = {
  table: TanstackTable<ApiKey>
  /** Current time in milliseconds, to tell a lapsed key from a live one. */
  now: number
  isLoading: boolean
  emptyTitle: string
  emptyDescription?: string
}

/** Renders one column's cell for a row, so cards and table rows never drift. */
function ColumnCell(props: { row: Row<ApiKey>; columnId: string }) {
  const cell = props.row
    .getAllCells()
    .find((candidate) => candidate.column.id === props.columnId)
  if (!cell) return null
  return flexRender(cell.column.columnDef.cell, cell.getContext())
}

/** Phone layout of the list: the table's cells rearranged into cards. */
export function ApiKeysMobileList(props: ApiKeysMobileListProps) {
  const { t } = useTranslation()
  const rows = props.table.getRowModel().rows

  if (props.isLoading) {
    return (
      <div className='min-w-0 space-y-3'>
        {SKELETON_IDS.map((id) => (
          <div key={id} className='bg-card space-y-2 rounded-xl border p-3.5'>
            <div className='flex items-center justify-between'>
              <Skeleton className='h-4 w-32' />
              <Skeleton className='h-5 w-16 rounded-md' />
            </div>
            <Skeleton className='h-7 w-44' />
            <Skeleton className='h-3 w-28' />
          </div>
        ))}
      </div>
    )
  }

  if (!rows.length) {
    return (
      <EmptyState
        bordered
        title={props.emptyTitle}
        description={props.emptyDescription}
      />
    )
  }

  return (
    <div className='min-w-0 space-y-3'>
      {rows.map((row) => (
        <article
          key={row.id}
          aria-label={row.original.name}
          className={cn(
            'bg-card min-w-0 space-y-2.5 rounded-xl border p-3.5 text-sm',
            getApiKeyDisplayStatus(row.original, props.now) !==
              API_KEY_STATUS.ENABLED && DISABLED_ROW_MOBILE
          )}
        >
          <div className='flex items-start justify-between gap-3'>
            <div className='min-w-0 font-medium break-words'>
              {row.original.name}
            </div>
            <ColumnCell row={row} columnId='status' />
          </div>

          <ColumnCell row={row} columnId='key' />
          <ColumnCell row={row} columnId='group' />
          <ColumnCell row={row} columnId='quota' />
          <ColumnCell row={row} columnId='overview' />

          <dl className='grid grid-cols-2 gap-3 border-t pt-2.5 text-xs'>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>{t('Created')}</dt>
              <dd>
                <ColumnCell row={row} columnId='created_time' />
              </dd>
            </div>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>{t('Expires')}</dt>
              <dd>
                <ColumnCell row={row} columnId='expired_time' />
              </dd>
            </div>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>{t('Last Used')}</dt>
              <dd>
                <ColumnCell row={row} columnId='accessed_time' />
              </dd>
            </div>
          </dl>

          <div className='flex justify-end border-t pt-2'>
            <ColumnCell row={row} columnId='actions' />
          </div>
        </article>
      ))}
    </div>
  )
}
