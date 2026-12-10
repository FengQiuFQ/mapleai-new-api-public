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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTableView,
  DISABLED_ROW_DESKTOP,
  DISABLED_ROW_MOBILE,
} from '@/components/data-table'
import { DataTableMobileSort } from '@/components/data-table/toolbar/mobile-sort'
import { EmptyState } from '@/components/empty-state'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { KEY_PROVIDER_LABELS, type KeyProvider } from '@/lib/group-provider'
import { cn } from '@/lib/utils'

import { CHANNEL_STATUS } from '../constants'
import {
  groupChannelsForDisplay,
  type ChannelGroupDisplay,
} from '../lib/channel-groups'
import type { Channel } from '../types'
import { ChannelCard } from './channel-card'
import { ChannelCategoryPicker } from './channel-category-picker'

type Props = {
  table: Table<Channel>
  catalog: ChannelGroupDisplay[]
  total: number
  mode: string
  mobile: boolean
  selecting: boolean
  busy: boolean
  provider: KeyProvider
  counts: Partial<Record<KeyProvider, number>>
  onProviderChange: (provider: KeyProvider) => void
}

export function ChannelGroupedView(props: Props) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const rows = props.table.getRowModel().rows
  const groups = useMemo(
    () =>
      groupChannelsForDisplay(
        rows.map((row) => row.original),
        props.catalog
      ),
    [rows, props.catalog]
  )
  const provider = props.provider
  const group = groups.find((item) => item.provider === provider)
  const groupRows = rows.filter((row) =>
    group?.channelIds.includes(row.original.id)
  )
  const selected = groupRows.filter((row) => row.getIsSelected()).length
  const categoryLabel = t(KEY_PROVIDER_LABELS[provider])
  const cards = props.mobile || props.mode === 'card'
  return (
    <div
      className='min-h-0 flex-1 space-y-4 overflow-y-auto overscroll-contain'
      aria-busy={props.busy}
    >
      <ChannelCategoryPicker
        value={provider}
        counts={props.counts}
        onChange={props.onProviderChange}
      />
      <p className='text-muted-foreground text-xs'>
        {t('Category totals include all configured channels.')}
      </p>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <p className='text-muted-foreground text-xs' role='status'>
          {t('Current page: {{shown}} of {{total}} channels', {
            shown: formatNumber(groupRows.length, locale),
            total: formatNumber(props.total, locale),
          })}
        </p>
        <span className='text-muted-foreground text-xs tabular-nums'>
          {t('{{enabled}} / {{total}} enabled', {
            enabled: formatNumber(group?.enabled ?? 0, locale),
            total: formatNumber(groupRows.length, locale),
          })}
        </span>
      </div>
      {cards && <DataTableMobileSort table={props.table} />}
      {props.selecting && groupRows.length > 0 && (
        <Label className='w-fit gap-2 text-xs'>
          <Checkbox
            checked={selected === groupRows.length}
            indeterminate={selected > 0 && selected < groupRows.length}
            onCheckedChange={(checked) =>
              groupRows.forEach((row) => row.toggleSelected(checked))
            }
          />
          {t('Select category channels on this page')}
        </Label>
      )}
      <section aria-label={categoryLabel} className='min-w-0'>
        {groupRows.length === 0 && (
          <EmptyState
            title={t('No channels match this category and filters')}
          />
        )}
        {groupRows.length > 0 && cards && (
          <div className='grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3'>
            {groupRows.map((row) => (
              <div
                key={row.id}
                className={cn(
                  'min-w-0 rounded-xl border bg-card p-4',
                  row.original.status !== CHANNEL_STATUS.ENABLED &&
                    DISABLED_ROW_MOBILE
                )}
              >
                <ChannelCard row={row} isSelected={row.getIsSelected()} />
              </div>
            ))}
          </div>
        )}
        {groupRows.length > 0 && !cards && (
          <DataTableView
            table={props.table}
            rows={groupRows}
            applyHeaderSize
            getRowClassName={(row) =>
              row.original.status !== CHANNEL_STATUS.ENABLED
                ? DISABLED_ROW_DESKTOP
                : undefined
            }
          />
        )}
      </section>
    </div>
  )
}
