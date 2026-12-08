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
import type { ColumnDef } from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { TimestampCell } from '@/components/activity-time-cell'
import { Checkbox } from '@/components/ui/checkbox'
import { toIntlLocale } from '@/i18n/languages'

import { getApiKeyDisplayStatus } from '../lib/api-key-status'
import type { ApiKey } from '../types'
import { ApiKeyGroupCell } from './api-key-group-cell'
import type { ApiKeyGroupOption } from './api-key-group-combobox'
import { ApiKeyOverviewCell } from './api-key-overview-cell'
import { ApiKeyQuotaCell } from './api-key-quota-cell'
import { ApiKeyCell, ApiKeyStatusBadge } from './api-keys-cells'
import { DataTableRowActions } from './data-table-row-actions'

/**
 * Column definitions of the API keys table.
 *
 * @param now Current time in milliseconds, for relative and expiry display.
 * @param todayUsage Quota spent today per key id; `null` while loading and
 *   `undefined` when the site does not provide it.
 * @param groupOptions Groups the user can move a key to from its group cell.
 */
export function useApiKeysColumns(
  now: number,
  todayUsage: Map<number, number> | null | undefined,
  groupOptions: ApiKeyGroupOption[]
): ColumnDef<ApiKey>[] {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  return useMemo<ColumnDef<ApiKey>[]>(
    () => [
      {
        id: 'select',
        header: ({ table }) => (
          <Checkbox
            checked={table.getIsAllPageRowsSelected()}
            indeterminate={table.getIsSomePageRowsSelected()}
            onCheckedChange={(value) =>
              table.toggleAllPageRowsSelected(!!value)
            }
            aria-label={t('Select all')}
            className='translate-y-[2px]'
          />
        ),
        cell: ({ row }) => (
          <Checkbox
            checked={row.getIsSelected()}
            onCheckedChange={(value) => row.toggleSelected(!!value)}
            aria-label={t('Select {{name}}', { name: row.original.name })}
            className='translate-y-[2px]'
          />
        ),
        enableSorting: false,
        enableHiding: false,
        size: 40,
      },
      {
        accessorKey: 'name',
        header: t('Name'),
        // A plain string lets the shared row truncate it and show the full
        // name on hover.
        cell: ({ row }) => row.original.name,
        enableHiding: false,
        size: 160,
      },
      {
        id: 'key',
        accessorKey: 'key',
        header: t('API Key'),
        cell: ({ row }) => <ApiKeyCell apiKey={row.original} />,
        enableSorting: false,
        size: 220,
      },
      {
        accessorKey: 'group',
        header: t('Group'),
        cell: ({ row }) => (
          <ApiKeyGroupCell apiKey={row.original} options={groupOptions} />
        ),
        filterFn: (row, _id, value) => (row.original.group ?? '') === value,
        size: 170,
      },
      {
        id: 'quota',
        accessorKey: 'used_quota',
        header: t('Usage'),
        cell: ({ row }) => (
          <ApiKeyQuotaCell
            apiKey={row.original}
            todayQuota={
              todayUsage ? (todayUsage.get(row.original.id) ?? 0) : todayUsage
            }
          />
        ),
        size: 180,
        minSize: 170,
      },
      {
        id: 'overview',
        accessorKey: 'model_limits',
        header: t('Overview'),
        cell: ({ row }) => <ApiKeyOverviewCell apiKey={row.original} />,
        enableSorting: false,
        size: 170,
      },
      {
        accessorKey: 'expired_time',
        header: t('Expires'),
        cell: ({ row }) => {
          const expiredTime = row.original.expired_time
          if (expiredTime === -1) {
            return <span className='text-muted-foreground'>{t('Never')}</span>
          }
          return (
            <TimestampCell
              timestamp={expiredTime}
              format='absolute'
              justNowLabel={t('Just now')}
              className={
                expiredTime * 1000 < now
                  ? 'text-destructive'
                  : 'text-muted-foreground'
              }
            />
          )
        },
        size: 160,
      },
      {
        id: 'status',
        accessorFn: (apiKey) => getApiKeyDisplayStatus(apiKey, now),
        header: t('Status'),
        cell: ({ row }) => (
          <ApiKeyStatusBadge
            status={getApiKeyDisplayStatus(row.original, now)}
          />
        ),
        filterFn: (row, id, value) => value.includes(String(row.getValue(id))),
        size: 120,
      },
      {
        accessorKey: 'accessed_time',
        header: t('Last Used'),
        cell: ({ row }) => {
          const accessedTime = row.original.accessed_time
          if (accessedTime <= 0) {
            return (
              <span className='text-muted-foreground'>{t('Never used')}</span>
            )
          }
          return (
            <TimestampCell
              timestamp={accessedTime}
              now={now}
              locale={locale}
              justNowLabel={t('Just now')}
              className='text-muted-foreground'
            />
          )
        },
        size: 140,
      },
      {
        accessorKey: 'created_time',
        header: t('Created'),
        cell: ({ row }) => (
          <TimestampCell
            timestamp={row.original.created_time}
            format='absolute'
            justNowLabel={t('Just now')}
            className='text-muted-foreground'
          />
        ),
        size: 160,
      },
      {
        id: 'actions',
        header: () => t('Actions'),
        cell: ({ row }) => <DataTableRowActions row={row} />,
        meta: { pinned: 'right' as const },
      },
    ],
    [t, locale, now, groupOptions, todayUsage]
  )
}
