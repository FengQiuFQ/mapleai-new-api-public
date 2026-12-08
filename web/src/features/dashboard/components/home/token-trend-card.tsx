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
import dayjs from 'dayjs'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { UsageTrendPoint } from '../../lib/usage'
import { TokenTrendChart, type TrendSeries } from './token-trend-chart'

type TokenTrendCardProps = {
  points: UsageTrendPoint[]
  stepSeconds: number
  totalTokens: number
  loading: boolean
}

type TrendMode = 'total' | 'breakdown'

/** Token usage over the selected range, as a total or split by cache use. */
export function TokenTrendCard(props: TokenTrendCardProps) {
  const { t, i18n } = useTranslation()
  const [mode, setMode] = useState<TrendMode>('total')
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const labelFormat = props.stepSeconds >= 86_400 ? 'MM-DD' : 'MM-DD HH:mm'

  const series: TrendSeries[] = [
    {
      id: 'tokens',
      label: t('Total tokens'),
      values: props.points.map((point) => point.tokens),
      emphasis: 'primary',
    },
  ]
  if (mode === 'breakdown') {
    series.push(
      {
        id: 'cache-read',
        label: t('Cache read'),
        values: props.points.map((point) => point.cacheRead),
        emphasis: 'secondary',
      },
      {
        id: 'cache-write',
        label: t('Cache write'),
        values: props.points.map((point) => point.cacheWrite),
        emphasis: 'dashed',
      }
    )
  }

  return (
    <section className='bg-card overflow-hidden rounded-xl border'>
      <header className='flex flex-wrap items-start justify-between gap-3 border-b px-4 py-3.5 sm:px-5'>
        <div className='min-w-0'>
          <h3 className='text-muted-foreground text-xs font-medium tracking-wide uppercase'>
            {t('Token usage trend')}
          </h3>
          {props.loading ? (
            <Skeleton className='mt-1.5 h-8 w-28' />
          ) : (
            <p className='mt-0.5 text-2xl leading-8 font-semibold tracking-tight tabular-nums'>
              {formatCompactNumber(props.totalTokens, locale)}
            </p>
          )}
        </div>
        <Tabs
          value={mode}
          onValueChange={(value) => setMode(value as TrendMode)}
        >
          <TabsList aria-label={t('Token usage trend')}>
            <TabsTrigger value='total' className='px-2.5 text-xs'>
              {t('Total')}
            </TabsTrigger>
            <TabsTrigger value='breakdown' className='px-2.5 text-xs'>
              {t('Token breakdown')}
            </TabsTrigger>
          </TabsList>
        </Tabs>
      </header>
      <div className='px-4 py-4 sm:px-5'>
        {props.loading ? (
          <Skeleton className='h-60 w-full' />
        ) : (
          <TokenTrendChart
            aria-label={t('Token usage trend')}
            series={series}
            labels={props.points.map((point) =>
              dayjs.unix(point.start).format(labelFormat)
            )}
            formatValue={(value) => formatCompactNumber(value, locale)}
          />
        )}
        {mode === 'breakdown' && !props.loading && (
          <ul className='text-muted-foreground mt-3 flex flex-wrap gap-x-5 gap-y-1 text-xs'>
            {series.map((item) => (
              <li key={item.id} className='flex items-center gap-1.5'>
                <span
                  aria-hidden='true'
                  className={cn(
                    item.emphasis === 'primary'
                      ? 'bg-primary h-0.5 w-4 rounded-full'
                      : 'border-primary/45 h-0 w-4 border-t-2',
                    item.emphasis === 'dashed' && 'border-dashed'
                  )}
                />
                {item.label}
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  )
}
