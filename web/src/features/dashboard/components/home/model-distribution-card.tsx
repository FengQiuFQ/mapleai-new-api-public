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
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'
import { getChartColor } from '@/lib/colors'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatCompactNumber, formatNumber, formatPercent } from '@/lib/format'

import type { UsageShare } from '../../lib/usage'

type ModelDistributionCardProps = {
  models: UsageShare[]
  /** Already translated, e.g. "Last 24 hours" */
  rangeLabel: string
  loading: boolean
}

const SKELETON_ROWS = ['first', 'second', 'third'] as const

/** Which models the tokens of the selected range went to: a ring and a table. */
export function ModelDistributionCard(props: ModelDistributionCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const totalTokens = props.models.reduce((sum, row) => sum + row.tokens, 0)
  // Each ring segment starts where the shares before it end.
  const segments = props.models.map((row, index) => ({
    key: row.label || 'other',
    color: getChartColor(index),
    length: row.share * 100,
    start: props.models
      .slice(0, index)
      .reduce((sum, previous) => sum + previous.share * 100, 0),
  }))

  return (
    <section className='bg-card overflow-hidden rounded-xl border'>
      <header className='flex items-center justify-between gap-3 border-b px-4 py-3.5 sm:px-5'>
        <h3 className='text-muted-foreground text-xs font-medium tracking-wide uppercase'>
          {t('Model distribution')}
        </h3>
        <span className='text-muted-foreground text-xs'>
          {props.rangeLabel}
        </span>
      </header>

      {props.loading && (
        <div className='grid gap-3 px-4 py-4 sm:px-5'>
          {SKELETON_ROWS.map((row) => (
            <Skeleton key={row} className='h-6 w-full' />
          ))}
        </div>
      )}

      {!props.loading && props.models.length === 0 && (
        <p className='text-muted-foreground px-4 py-10 text-center text-sm sm:px-5'>
          {t('No usage in this period yet.')}
        </p>
      )}

      {!props.loading && props.models.length > 0 && (
        <div className='flex flex-col items-center gap-2 px-4 py-4 sm:px-5 lg:flex-row lg:items-start lg:gap-8'>
          <div className='relative size-40 shrink-0'>
            <svg
              viewBox='0 0 42 42'
              className='size-full -rotate-90'
              aria-hidden='true'
            >
              <circle
                cx='21'
                cy='21'
                r='16'
                fill='none'
                strokeWidth='4.5'
                className='stroke-muted'
              />
              {segments.map((segment) => (
                <circle
                  key={segment.key}
                  cx='21'
                  cy='21'
                  r='16'
                  fill='none'
                  strokeWidth='4.5'
                  pathLength={100}
                  stroke={segment.color}
                  strokeDasharray={`${segment.length} 100`}
                  strokeDashoffset={-segment.start}
                />
              ))}
            </svg>
            <div className='absolute inset-0 flex flex-col items-center justify-center'>
              <span className='text-xl font-semibold tracking-tight tabular-nums'>
                {formatCompactNumber(totalTokens, locale)}
              </span>
              <span className='text-muted-foreground text-[11px] tracking-wide uppercase'>
                {t('Tokens')}
              </span>
            </div>
          </div>

          <Table className='min-w-0 flex-1 text-[13px]'>
            <TableHeader>
              <TableRow className='hover:bg-transparent'>
                <TableHead className='text-muted-foreground h-8 text-xs font-medium'>
                  {t('Model')}
                </TableHead>
                <TableHead className='text-muted-foreground hidden h-8 text-end text-xs font-medium sm:table-cell'>
                  {t('Requests')}
                </TableHead>
                <TableHead className='text-muted-foreground h-8 text-end text-xs font-medium'>
                  {t('Tokens')}
                </TableHead>
                <TableHead className='text-muted-foreground h-8 text-end text-xs font-medium'>
                  {t('Cost')}
                </TableHead>
                <TableHead className='text-muted-foreground hidden h-8 text-end text-xs font-medium sm:table-cell'>
                  {t('Share')}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody className='[&>tr]:h-10'>
              {props.models.map((row, index) => (
                <TableRow key={row.label || 'other'}>
                  <TableCell className='max-w-0 min-w-32'>
                    <span className='flex min-w-0 items-center gap-2'>
                      <span
                        aria-hidden='true'
                        className='size-2 shrink-0 rounded-full'
                        style={{ backgroundColor: getChartColor(index) }}
                      />
                      <span
                        className='truncate font-mono font-medium'
                        title={row.label || undefined}
                      >
                        {row.label || t('Other models')}
                      </span>
                    </span>
                  </TableCell>
                  <TableCell className='text-muted-foreground hidden text-end tabular-nums sm:table-cell'>
                    {formatNumber(row.requests, locale)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {formatCompactNumber(row.tokens, locale)}
                  </TableCell>
                  <TableCell className='text-end font-medium tabular-nums'>
                    {formatQuotaWithCurrency(row.quota)}
                  </TableCell>
                  <TableCell className='text-muted-foreground hidden text-end tabular-nums sm:table-cell'>
                    {formatPercent(row.share * 100)}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </section>
  )
}
